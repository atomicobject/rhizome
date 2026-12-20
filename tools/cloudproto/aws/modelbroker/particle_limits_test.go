package modelbroker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	runtime "github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

// particleLedgerStore faithfully simulates DynamoDB Authority + Ledger tables
// with atomic all-or-nothing TransactWriteItems semantics for budget counters
// (global, user/*, particle/*) and fixed-window rate counters (rate/*/*).
type particleLedgerStore struct {
	mu             sync.Mutex
	authority      map[string]attributes
	seen           map[string]bool
	spent          map[string]int64
	rateCalls      map[string]int64
	ratePurgeAt    map[string]int64
	putHook        func(pk string, item attributes)
	beforeTransact func()
	leaked         bool
}

func newParticleLedgerStore() *particleLedgerStore {
	return &particleLedgerStore{
		authority:   map[string]attributes{},
		seen:        map[string]bool{},
		spent:       map[string]int64{},
		rateCalls:   map[string]int64{},
		ratePurgeAt: map[string]int64{},
	}
}

func (db *particleLedgerStore) checkClean(item attributes) {
	for k, v := range item {
		if s, ok := v.(*types.AttributeValueMemberS); ok {
			for _, forbidden := range []string{"Which?", "private evidence", "sk-", "ao-subject", "session-id", "particle-a", "particle-b", "test-vault"} {
				if strings.Contains(s.Value, forbidden) || strings.Contains(k, forbidden) {
					db.leaked = true
				}
			}
		}
	}
}

func (db *particleLedgerStore) PutItem(ctx context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if aws.ToString(in.TableName) != "authority" || aws.ToString(in.ConditionExpression) != "attribute_not_exists(pk)" {
		return nil, denied
	}
	for k := range in.Item {
		switch k {
		case "pk", "grantDigest", "challenge", "purgeAt":
		default:
			return nil, denied
		}
	}
	db.checkClean(in.Item)
	pk, ok := stringAttr(in.Item, "pk")
	if !ok || !strings.HasPrefix(pk, "challenge/") {
		return nil, denied
	}
	if _, exists := db.authority[pk]; exists {
		return nil, denied
	}
	stored := cloneAttrs(in.Item)
	db.authority[pk] = stored
	if db.putHook != nil {
		db.putHook(pk, stored)
	}
	return &dynamodb.PutItemOutput{}, nil
}

func (db *particleLedgerStore) GetItem(ctx context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if aws.ToString(in.TableName) != "authority" || !aws.ToBool(in.ConsistentRead) {
		return nil, denied
	}
	pk, ok := stringAttr(in.Key, "pk")
	if !ok {
		return nil, denied
	}
	item, exists := db.authority[pk]
	if !exists {
		return &dynamodb.GetItemOutput{}, nil
	}
	return &dynamodb.GetItemOutput{Item: cloneAttrs(item)}, nil
}

func (db *particleLedgerStore) UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if aws.ToString(in.TableName) != "authority" ||
		aws.ToString(in.UpdateExpression) != "SET approved = :yes, approvedUntilMs = :until" ||
		aws.ToString(in.ConditionExpression) != "attribute_exists(pk) AND grantDigest = :digest AND challenge = :challenge AND attribute_not_exists(approved) AND attribute_not_exists(approvedUntilMs)" {
		return nil, denied
	}
	pk, ok := stringAttr(in.Key, "pk")
	if !ok {
		return nil, denied
	}
	item, exists := db.authority[pk]
	if !exists {
		return nil, denied
	}
	wantDigest, ok1 := stringAttr(in.ExpressionAttributeValues, ":digest")
	wantChallenge, ok2 := stringAttr(in.ExpressionAttributeValues, ":challenge")
	yes, ok3 := boolAttr(in.ExpressionAttributeValues, ":yes")
	until, ok4 := int64Attr(in.ExpressionAttributeValues, ":until")
	gotDigest, ok5 := stringAttr(item, "grantDigest")
	gotChallenge, ok6 := stringAttr(item, "challenge")
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return nil, denied
	}
	if _, hasApproved := item["approved"]; hasApproved {
		return nil, denied
	}
	if _, hasUntil := item["approvedUntilMs"]; hasUntil {
		return nil, denied
	}
	if gotDigest != wantDigest || gotChallenge != wantChallenge {
		return nil, denied
	}
	item["approved"] = &types.AttributeValueMemberBOOL{Value: yes}
	item["approvedUntilMs"] = number(until)
	db.checkClean(item)
	return &dynamodb.UpdateItemOutput{}, nil
}

func (db *particleLedgerStore) TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if db.beforeTransact != nil {
		db.beforeTransact()
	}
	db.mu.Lock()
	defer db.mu.Unlock()

	var nonce, deletedPK string
	charges := map[string]int64{}
	rateUpdates := map[string]struct {
		inc     int64
		purgeAt int64
	}{}

	// Phase 1: Validate every condition before mutating any state.
	for _, item := range in.TransactItems {
		switch {
		case item.Delete != nil:
			d := item.Delete
			pk, ok := stringAttr(d.Key, "pk")
			if !ok || aws.ToString(d.TableName) != "authority" ||
				aws.ToString(d.ConditionExpression) != "attribute_exists(pk) AND grantDigest = :digest AND challenge = :challenge AND approved = :yes AND approvedUntilMs > :now AND approvedUntilMs <= :maxUntil" {
				return nil, denied
			}
			row, exists := db.authority[pk]
			if !exists {
				return nil, denied
			}
			a := d.ExpressionAttributeValues
			gotDigest, ok1 := stringAttr(row, "grantDigest")
			gotChallenge, ok2 := stringAttr(row, "challenge")
			gotApproved, ok3 := boolAttr(row, "approved")
			gotUntil, ok4 := int64Attr(row, "approvedUntilMs")
			wantDigest, ok5 := stringAttr(a, ":digest")
			wantChallenge, ok6 := stringAttr(a, ":challenge")
			wantYes, ok7 := boolAttr(a, ":yes")
			nowMs, ok8 := int64Attr(a, ":now")
			maxUntil, ok9 := int64Attr(a, ":maxUntil")
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 || !ok8 || !ok9 ||
				gotDigest != wantDigest || gotChallenge != wantChallenge || gotApproved != wantYes ||
				gotUntil <= nowMs || gotUntil > maxUntil {
				return nil, denied
			}
			deletedPK = pk

		case item.Put != nil:
			p := item.Put
			db.checkClean(p.Item)
			nonce = attr(p.Item["pk"])
			if aws.ToString(p.TableName) != "ledger" || aws.ToString(p.ConditionExpression) != "attribute_not_exists(pk)" || db.seen[nonce] {
				return nil, denied
			}

		case item.Update != nil:
			u := item.Update
			db.checkClean(u.Key)
			pk := attr(u.Key["pk"])
			if aws.ToString(u.TableName) != "ledger" {
				return nil, denied
			}
			switch aws.ToString(u.UpdateExpression) {
			case "ADD spentMicros :cost":
				if aws.ToString(u.ConditionExpression) != "attribute_not_exists(pk) OR (spentMicros >= :zero AND spentMicros <= :remaining)" {
					return nil, denied
				}
				cost, okCost := int64Attr(u.ExpressionAttributeValues, ":cost")
				rem, okRem := int64Attr(u.ExpressionAttributeValues, ":remaining")
				zero, okZero := int64Attr(u.ExpressionAttributeValues, ":zero")
				if !okCost || !okRem || !okZero || cost <= 0 || zero != 0 {
					return nil, denied
				}
				if cur, exists := db.spent[pk]; exists && (cur < zero || cur > rem) {
					return nil, denied
				}
				charges[pk] = cost

			case "ADD callCount :one SET purgeAt = :purgeAt":
				if aws.ToString(u.ConditionExpression) != "attribute_not_exists(pk) OR (callCount >= :zero AND callCount <= :maxBefore)" {
					return nil, denied
				}
				one, okOne := int64Attr(u.ExpressionAttributeValues, ":one")
				maxBefore, okMax := int64Attr(u.ExpressionAttributeValues, ":maxBefore")
				zero, okZero := int64Attr(u.ExpressionAttributeValues, ":zero")
				purgeAt, okPurge := int64Attr(u.ExpressionAttributeValues, ":purgeAt")
				if !okOne || !okMax || !okZero || !okPurge || one != 1 || zero != 0 || maxBefore < 0 || purgeAt <= 0 {
					return nil, denied
				}
				if cur, exists := db.rateCalls[pk]; exists && (cur < zero || cur > maxBefore) {
					return nil, denied
				}
				rateUpdates[pk] = struct {
					inc     int64
					purgeAt int64
				}{inc: one, purgeAt: purgeAt}

			default:
				return nil, denied
			}

		default:
			return nil, denied
		}
	}

	if deletedPK == "" || charges["global"] <= 0 || !strings.HasPrefix(nonce, "nonce/") {
		return nil, denied
	}

	// Phase 2: Commit atomically.
	delete(db.authority, deletedPK)
	db.seen[nonce] = true
	for pk, cost := range charges {
		db.spent[pk] += cost
	}
	for pk, ru := range rateUpdates {
		db.rateCalls[pk] += ru.inc
		db.ratePurgeAt[pk] = ru.purgeAt
	}
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

type particleFixture struct {
	t         *testing.T
	b         *Broker
	client    *client
	db        *particleLedgerStore
	turnA     modelcall.Turn
	turnB     modelcall.Turn
	guest     ed25519.PrivateKey
	issuer    ed25519.PrivateKey
	calls     atomic.Int32
	roundTrip func(*http.Request) (*http.Response, error)
}

func setupParticleFixture(t *testing.T, extraEnv map[string]string) *particleFixture {
	t.Helper()
	pub, issuer, _ := ed25519.GenerateKey(rand.Reader)
	gp, guest, _ := ed25519.GenerateKey(rand.Reader)
	env := environment(pub)
	for k, v := range extraEnv {
		env[k] = v
	}
	b, err := NewBroker(aws.Config{Region: "us-east-1"}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("NewBroker: %v", err)
	}
	db := newParticleLedgerStore()
	turnA := modelcall.Turn{
		Subject: "ao-subject-a", Session: "session-a", Vault: "particle-a",
		Revision: "rev-1", Lease: "lease-a", Question: "Which?",
		Context: "private evidence", RepoID: 19, Generation: 3, Epoch: 0, GuestKey: gp,
	}
	turnB := modelcall.Turn{
		Subject: "ao-subject-b", Session: "session-b", Vault: "particle-b",
		Revision: "rev-1", Lease: "lease-b", Question: "Which?",
		Context: "private evidence", RepoID: 20, Generation: 1, Epoch: 0, GuestKey: gp,
	}
	f := &particleFixture{
		t: t, b: b, db: db, turnA: turnA, turnB: turnB, guest: guest, issuer: issuer,
	}
	b.db, b.secrets, b.transport = db, fakeSecrets{b.secret, b.key}, f
	b.wait, b.pollMin, b.pollMax = 500*time.Millisecond, 5*time.Millisecond, 25*time.Millisecond
	c, err := newClient(alias, issuer, f, b.authority, db)
	if err != nil {
		t.Fatalf("newClient: %v", err)
	}
	c.wait, c.pollMin, c.pollMax = 750*time.Millisecond, 5*time.Millisecond, 25*time.Millisecond
	f.client = c
	return f
}

func (f *particleFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls.Add(1)
	if f.roundTrip != nil {
		return f.roundTrip(r)
	}
	return &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(strings.NewReader(syntheticResponse)),
	}, nil
}

func (f *particleFixture) Invoke(ctx context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	data, err := runtime.NewHandlerWithOptions(f.b.Handle, runtime.WithSetEscapeHTML(true)).Invoke(lambdaContext(ctx), in.Payload)
	return &lambda.InvokeOutput{Payload: data, StatusCode: 200}, err
}

func (f *particleFixture) sign(_ context.Context, d [32]byte) ([]byte, error) {
	return ed25519.Sign(f.guest, append([]byte(guestDomain), d[:]...)), nil
}

func TestParticleSettingsValidation(t *testing.T) {
	t.Parallel()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)

	// Unset optional vars leave particle budget and rate limits disabled.
	baseEnv := environment(pub)
	s, err := parseSettings(func(k string) string { return baseEnv[k] })
	if err != nil {
		t.Fatalf("base parseSettings failed: %v", err)
	}
	if s.particleLimit != 0 || s.particleRateLimit != 0 || s.rateWindowSeconds != 0 {
		t.Fatalf("expected disabled particle limits by default, got %+v", s)
	}

	// Valid optional vars parse cleanly.
	validEnv := environment(pub)
	validEnv["PARTICLE_LIMIT_MICRO_USD"] = "1500000"
	validEnv["PARTICLE_RATE_LIMIT"] = "20"
	validEnv["RATE_WINDOW_SECONDS"] = "60"
	s, err = parseSettings(func(k string) string { return validEnv[k] })
	if err != nil {
		t.Fatalf("valid optional parseSettings failed: %v", err)
	}
	if s.particleLimit != 1500000 || s.particleRateLimit != 20 || s.rateWindowSeconds != 60 {
		t.Fatalf("unexpected parsed settings: %+v", s)
	}

	// Invalid combinations must be rejected.
	invalidCases := []struct {
		name string
		set  map[string]string
	}{
		{"zero particle limit", map[string]string{"PARTICLE_LIMIT_MICRO_USD": "0"}},
		{"negative particle limit", map[string]string{"PARTICLE_LIMIT_MICRO_USD": "-10"}},
		{"non-numeric particle limit", map[string]string{"PARTICLE_LIMIT_MICRO_USD": "abc"}},
		{"particle limit exceeds global", map[string]string{"PARTICLE_LIMIT_MICRO_USD": "2000001"}},
		{"zero rate limit", map[string]string{"PARTICLE_RATE_LIMIT": "0", "RATE_WINDOW_SECONDS": "60"}},
		{"negative rate limit", map[string]string{"PARTICLE_RATE_LIMIT": "-1", "RATE_WINDOW_SECONDS": "60"}},
		{"rate limit missing window", map[string]string{"PARTICLE_RATE_LIMIT": "5"}},
		{"zero rate window", map[string]string{"PARTICLE_RATE_LIMIT": "5", "RATE_WINDOW_SECONDS": "0"}},
		{"negative rate window", map[string]string{"RATE_WINDOW_SECONDS": "-60"}},
		{"non-numeric rate window", map[string]string{"RATE_WINDOW_SECONDS": "1m"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			env := environment(pub)
			for k, v := range tc.set {
				env[k] = v
			}
			if _, err := parseSettings(func(k string) string { return env[k] }); err != denied {
				t.Fatalf("%s: expected denied, got %v", tc.name, err)
			}
		})
	}
}

func TestConcurrentParticleBudgetRaceAndIsolation(t *testing.T) {
	t.Parallel()
	// Two concurrent requests for Particle A compete for the last dollar (1.5x single-call cost).
	// Exactly one succeeds before contacting provider; Particle B's budget is untouched.
	sample := modelcall.Turn{Question: "Which?", Context: "private evidence"}
	cost := reserveCost(len(payload(sample)))
	particleLimit := cost + cost/2 // enough for 1 call, NOT 2!

	f := setupParticleFixture(t, map[string]string{
		"SUBJECT_LIMIT_MICRO_USD":  strconv.FormatInt(10*cost, 10),
		"GLOBAL_LIMIT_MICRO_USD":   strconv.FormatInt(10*cost, 10),
		"PARTICLE_LIMIT_MICRO_USD": strconv.FormatInt(particleLimit, 10),
	})

	// Barrier ensures both Particle A requests enter TransactWriteItems together.
	var arrived atomic.Int32
	gate := make(chan struct{})
	f.db.beforeTransact = func() {
		if arrived.Add(1) == 2 {
			close(gate)
		}
		<-gate
	}

	turnA1 := f.turnA
	turnA2 := f.turnA
	turnA2.Subject = "ao-subject-a2" // different viewer, SAME Particle A
	turnA2.Session = "session-a2"

	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		failed    atomic.Int32
	)
	for _, turn := range []modelcall.Turn{turnA1, turnA2} {
		wg.Go(func() {
			ans, err := f.client.Ask(t.Context(), turn, f.sign, allow)
			if err == nil && ans == "A & B" {
				succeeded.Add(1)
			} else if err == denied {
				failed.Add(1)
			} else {
				t.Errorf("unexpected outcome: ans=%q err=%v", ans, err)
			}
		})
	}
	wg.Wait()

	if succeeded.Load() != 1 || failed.Load() != 1 {
		t.Fatalf("expected 1 success and 1 denial, got succeeded=%d failed=%d", succeeded.Load(), failed.Load())
	}
	if f.calls.Load() != 1 {
		t.Fatalf("expected exactly 1 provider call, got %d", f.calls.Load())
	}
	partAKey := "particle/" + fingerprint(f.turnA.Vault)
	if f.db.spent[partAKey] != cost {
		t.Fatalf("particle A spent=%d, want %d", f.db.spent[partAKey], cost)
	}
	if len(f.db.seen) != 1 {
		t.Fatalf("expected 1 consumed nonce, got %d", len(f.db.seen))
	}

	// Remove barrier and verify Particle B is completely unaffected by Particle A's exhausted budget.
	f.db.beforeTransact = nil
	ansB, err := f.client.Ask(t.Context(), f.turnB, f.sign, allow)
	if err != nil || ansB != "A & B" {
		t.Fatalf("Particle B should succeed unimpeded, got ans=%q err=%v", ansB, err)
	}
	partBKey := "particle/" + fingerprint(f.turnB.Vault)
	if f.db.spent[partBKey] != cost || f.db.spent["global"] != 2*cost {
		t.Fatalf("unexpected ledger balances: partB=%d global=%d", f.db.spent[partBKey], f.db.spent["global"])
	}
	if f.db.leaked {
		t.Fatal("sensitive particle or prompt data leaked to DynamoDB")
	}
}

func TestConcurrentGlobalBudgetRaceAcrossParticles(t *testing.T) {
	t.Parallel()
	sample := modelcall.Turn{Question: "Which?", Context: "private evidence"}
	cost := reserveCost(len(payload(sample)))
	globalLimit := cost + cost/2 // only 1 call can succeed globally

	f := setupParticleFixture(t, map[string]string{
		"SUBJECT_LIMIT_MICRO_USD":  strconv.FormatInt(globalLimit, 10),
		"GLOBAL_LIMIT_MICRO_USD":   strconv.FormatInt(globalLimit, 10),
		"PARTICLE_LIMIT_MICRO_USD": strconv.FormatInt(globalLimit, 10),
	})

	var arrived atomic.Int32
	gate := make(chan struct{})
	f.db.beforeTransact = func() {
		if arrived.Add(1) == 2 {
			close(gate)
		}
		<-gate
	}

	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		failed    atomic.Int32
	)
	for _, turn := range []modelcall.Turn{f.turnA, f.turnB} {
		wg.Go(func() {
			ans, err := f.client.Ask(t.Context(), turn, f.sign, allow)
			if err == nil && ans == "A & B" {
				succeeded.Add(1)
			} else if err == denied {
				failed.Add(1)
			} else {
				t.Errorf("unexpected outcome: ans=%q err=%v", ans, err)
			}
		})
	}
	wg.Wait()

	if succeeded.Load() != 1 || failed.Load() != 1 || f.calls.Load() != 1 {
		t.Fatalf("expected exactly 1 winner across global race, got succeeded=%d failed=%d calls=%d", succeeded.Load(), failed.Load(), f.calls.Load())
	}
	if f.db.spent["global"] != cost {
		t.Fatalf("global spent=%d, want %d", f.db.spent["global"], cost)
	}
	// Losing particle must have 0 spend (atomic rollback).
	spentA := f.db.spent["particle/"+fingerprint(f.turnA.Vault)]
	spentB := f.db.spent["particle/"+fingerprint(f.turnB.Vault)]
	if (spentA == cost && spentB == 0) || (spentA == 0 && spentB == cost) {
		return
	}
	t.Fatalf("expected exactly one particle charged %d and the other 0, got A=%d B=%d", cost, spentA, spentB)
}

func TestParticleRateLimitAtomicWindowAndIsolation(t *testing.T) {
	t.Parallel()
	sample := modelcall.Turn{Question: "Which?", Context: "private evidence"}
	cost := reserveCost(len(payload(sample)))

	f := setupParticleFixture(t, map[string]string{
		"SUBJECT_LIMIT_MICRO_USD":  strconv.FormatInt(20*cost, 10),
		"GLOBAL_LIMIT_MICRO_USD":   strconv.FormatInt(20*cost, 10),
		"PARTICLE_LIMIT_MICRO_USD": strconv.FormatInt(20*cost, 10),
		"PARTICLE_RATE_LIMIT":      "2",
		"RATE_WINDOW_SECONDS":      "60",
	})

	var clockUnix atomic.Int64
	clockUnix.Store(600) // window bucket 10
	nowFn := func() time.Time { return time.Unix(clockUnix.Load(), 0) }
	f.b.now = nowFn
	f.client.now = nowFn

	// Fire 3 concurrent requests for Particle A in bucket 10; limit is 2.
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		failed    atomic.Int32
	)
	for i := range 3 {
		turn := f.turnA
		turn.Session = "session-" + strconv.Itoa(i)
		wg.Go(func() {
			ans, err := f.client.Ask(t.Context(), turn, f.sign, allow)
			if err == nil && ans == "A & B" {
				succeeded.Add(1)
			} else if err == denied {
				failed.Add(1)
			} else {
				t.Errorf("unexpected outcome: ans=%q err=%v", ans, err)
			}
		})
	}
	wg.Wait()

	if succeeded.Load() != 2 || failed.Load() != 1 || f.calls.Load() != 2 {
		t.Fatalf("expected 2 allowed and 1 rate-limited, got succeeded=%d failed=%d calls=%d", succeeded.Load(), failed.Load(), f.calls.Load())
	}
	rateKeyA10 := "rate/" + fingerprint(f.turnA.Vault) + "/10"
	if f.db.rateCalls[rateKeyA10] != 2 {
		t.Fatalf("rateCalls[%s]=%d, want 2", rateKeyA10, f.db.rateCalls[rateKeyA10])
	}
	if f.db.ratePurgeAt[rateKeyA10] != (10+2)*60 {
		t.Fatalf("ratePurgeAt[%s]=%d, want %d", rateKeyA10, f.db.ratePurgeAt[rateKeyA10], (10+2)*60)
	}
	// Rejected 3rd request must NOT have charged spend or recorded a nonce.
	if f.db.spent["particle/"+fingerprint(f.turnA.Vault)] != 2*cost || len(f.db.seen) != 2 {
		t.Fatalf("rate-limited request leaked spend or nonce: spent=%d seen=%d", f.db.spent["particle/"+fingerprint(f.turnA.Vault)], len(f.db.seen))
	}

	// Particle B in the exact same window (bucket 10) must NOT be blocked.
	if ans, err := f.client.Ask(t.Context(), f.turnB, f.sign, allow); err != nil || ans != "A & B" {
		t.Fatalf("Particle B blocked by Particle A rate limit: ans=%q err=%v", ans, err)
	}
	rateKeyB10 := "rate/" + fingerprint(f.turnB.Vault) + "/10"
	if f.db.rateCalls[rateKeyB10] != 1 {
		t.Fatalf("rateCalls[%s]=%d, want 1", rateKeyB10, f.db.rateCalls[rateKeyB10])
	}

	// Advance clock into next window bucket (bucket 11 = 660s); Particle A resets cleanly.
	clockUnix.Store(660)
	if ans, err := f.client.Ask(t.Context(), f.turnA, f.sign, allow); err != nil || ans != "A & B" {
		t.Fatalf("Particle A should succeed in new rate window: ans=%q err=%v", ans, err)
	}
	rateKeyA11 := "rate/" + fingerprint(f.turnA.Vault) + "/11"
	if f.db.rateCalls[rateKeyA11] != 1 || f.db.ratePurgeAt[rateKeyA11] != (11+2)*60 {
		t.Fatalf("unexpected bucket 11 state: calls=%d purgeAt=%d", f.db.rateCalls[rateKeyA11], f.db.ratePurgeAt[rateKeyA11])
	}
}

func TestTimeoutRetryBlockedByOneUseNonceDespiteRemainingQuota(t *testing.T) {
	t.Parallel()
	sample := modelcall.Turn{Question: "Which?", Context: "private evidence"}
	cost := reserveCost(len(payload(sample)))

	f := setupParticleFixture(t, map[string]string{
		"SUBJECT_LIMIT_MICRO_USD":  strconv.FormatInt(10*cost, 10),
		"GLOBAL_LIMIT_MICRO_USD":   strconv.FormatInt(10*cost, 10),
		"PARTICLE_LIMIT_MICRO_USD": strconv.FormatInt(10*cost, 10),
		"PARTICLE_RATE_LIMIT":      "10",
		"RATE_WINDOW_SECONDS":      "60",
	})

	now := time.Now().Truncate(time.Second)
	f.b.now = func() time.Time { return now }

	// Construct a valid signed envelope directly so we can replay the exact same nonce.
	g := grant{
		Audience: alias,
		Issued:   now.Unix(),
		Expires:  now.Unix() + lifetime,
		Nonce:    make([]byte, 32),
		Turn:     f.turnA,
	}
	if _, err := rand.Read(g.Nonce); err != nil {
		t.Fatal(err)
	}
	digest := g.digest(payload(g.Turn))
	guestSig, err := f.sign(t.Context(), digest)
	if err != nil {
		t.Fatal(err)
	}
	issuerSig := ed25519.Sign(f.issuer, append([]byte(issuerDomain), digest[:]...))
	raw, err := json.Marshal(envelope{Grant: g, Issuer: issuerSig, Guest: guestSig})
	if err != nil {
		t.Fatal(err)
	}

	// Auto-approve every challenge row written by the broker.
	f.db.putHook = func(_ string, item attributes) {
		item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
		item["approvedUntilMs"] = number(approvalUntilMs(now, g.Expires))
	}

	// First attempt: reservation succeeds, provider times out.
	f.roundTrip = func(*http.Request) (*http.Response, error) {
		return nil, errors.Join(context.DeadlineExceeded, errors.New("provider timeout"))
	}
	if ans, err := f.b.Handle(lambdaContext(t.Context()), raw); err != denied || ans != "" {
		t.Fatalf("expected denied on provider timeout, got ans=%q err=%v", ans, err)
	}
	if f.calls.Load() != 1 || len(f.db.seen) != 1 {
		t.Fatalf("expected 1 provider call and 1 recorded nonce, got calls=%d seen=%d", f.calls.Load(), len(f.db.seen))
	}
	partAKey := "particle/" + fingerprint(f.turnA.Vault)
	rateKey := "rate/" + fingerprint(f.turnA.Vault) + "/" + strconv.FormatInt(now.Unix()/60, 10)
	if f.db.spent[partAKey] != cost || f.db.rateCalls[rateKey] != 1 {
		t.Fatalf("reservation should remain after timeout: spent=%d rate=%d", f.db.spent[partAKey], f.db.rateCalls[rateKey])
	}

	// Second attempt: provider is healthy again, plenty of budget & rate quota remain,
	// and a fresh challenge is approved—yet retrying the same nonce MUST fail before contacting provider.
	f.roundTrip = nil
	if ans, err := f.b.Handle(lambdaContext(t.Context()), raw); err != denied || ans != "" {
		t.Fatalf("expected retry with same nonce to be denied, got ans=%q err=%v", ans, err)
	}
	if f.calls.Load() != 1 {
		t.Fatalf("retry after timeout triggered duplicate provider call: calls=%d", f.calls.Load())
	}
	if f.db.spent[partAKey] != cost || f.db.rateCalls[rateKey] != 1 {
		t.Fatalf("blocked retry modified spend or rate counters: spent=%d rate=%d", f.db.spent[partAKey], f.db.rateCalls[rateKey])
	}
}

func TestStackYAMLParametersEnvAndIAMSeparation(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("stack.yaml")
	if err != nil {
		t.Fatalf("read stack.yaml: %v", err)
	}
	text := string(data)

	// Parse top-level and 2-space-indented subsections cleanly without external YAML deps.
	extractBlock := func(src, header string, indent int) string {
		prefix := strings.Repeat(" ", indent)
		lines := strings.Split(src, "\n")
		start := -1
		for i, line := range lines {
			if line == prefix+header+":" {
				start = i + 1
				break
			}
		}
		if start < 0 {
			t.Fatalf("section %q (indent %d) not found in stack.yaml", header, indent)
		}
		var out []string
		for i := start; i < len(lines); i++ {
			line := lines[i]
			if strings.TrimSpace(line) == "" {
				out = append(out, line)
				continue
			}
			leading := len(line) - len(strings.TrimLeft(line, " "))
			if leading <= indent {
				break
			}
			out = append(out, line)
		}
		return strings.Join(out, "\n")
	}

	paramsSection := extractBlock(text, "Parameters", 0)
	resourcesSection := extractBlock(text, "Resources", 0)

	// 1. Verify new parameters exist with strict AllowedPattern.
	for _, param := range []string{"ParticleLimitMicroUSD", "ParticleRateLimit", "RateWindowSeconds"} {
		block := extractBlock(paramsSection, param, 2)
		if !strings.Contains(block, "Type: String") {
			t.Fatalf("parameter %s missing Type: String", param)
		}
		m := regexp.MustCompile(`AllowedPattern:\s*'([^']+)'`).FindStringSubmatch(block)
		if len(m) != 2 {
			t.Fatalf("parameter %s missing single-quoted AllowedPattern", param)
		}
		re, err := regexp.Compile(m[1])
		if err != nil {
			t.Fatalf("parameter %s invalid AllowedPattern %q: %v", param, m[1], err)
		}
		for _, okVal := range []string{"", "1", "60", "1000000"} {
			if !re.MatchString(okVal) {
				t.Errorf("parameter %s AllowedPattern %q rejected valid value %q", param, m[1], okVal)
			}
		}
		for _, badVal := range []string{"0", "-1", "01", "abc", "1000000000000000000"} {
			if re.MatchString(badVal) {
				t.Errorf("parameter %s AllowedPattern %q accepted invalid value %q", param, m[1], badVal)
			}
		}
	}

	// 2. Verify Broker Lambda environment wires the three new parameters.
	brokerBlock := extractBlock(resourcesSection, "Broker", 2)
	for _, want := range []string{
		"PARTICLE_LIMIT_MICRO_USD: !Ref ParticleLimitMicroUSD",
		"PARTICLE_RATE_LIMIT: !Ref ParticleRateLimit",
		"RATE_WINDOW_SECONDS: !Ref RateWindowSeconds",
	} {
		if !strings.Contains(brokerBlock, want) {
			t.Fatalf("Broker Lambda environment missing %q", want)
		}
	}

	// 3. Verify IAM separation:
	// - ExecutionRole cannot write approved/approvedUntilMs or UpdateItem on Authority,
	//   and Ledger writes require TransactWriteItems.
	execRoleBlock := extractBlock(resourcesSection, "ExecutionRole", 2)
	if !strings.Contains(execRoleBlock, "dynamodb:Attributes: [pk, grantDigest, challenge, purgeAt]") {
		t.Fatal("ExecutionRole Authority PutItem must restrict attributes to [pk, grantDigest, challenge, purgeAt]")
	}
	if strings.Contains(execRoleBlock, "approved") || strings.Contains(execRoleBlock, "approvedUntilMs") {
		t.Fatal("ExecutionRole must never be able to set approved or approvedUntilMs")
	}
	if !strings.Contains(execRoleBlock, "dynamodb:EnclosingOperation: [TransactWriteItems]") {
		t.Fatal("ExecutionRole Ledger/DeleteItem must require EnclosingOperation TransactWriteItems")
	}

	// - InvokeOnly (IssuerRoleName) has NO Ledger, SecretsManager, or KMS access.
	invokeOnlyBlock := extractBlock(resourcesSection, "InvokeOnly", 2)
	for _, forbidden := range []string{"Ledger", "secretsmanager:", "kms:", "DeleteItem", "PutItem"} {
		if strings.Contains(invokeOnlyBlock, forbidden) {
			t.Fatalf("InvokeOnly policy must not grant %q access", forbidden)
		}
	}
	if !strings.Contains(invokeOnlyBlock, "dynamodb:Attributes: [pk, grantDigest, challenge, approved, approvedUntilMs]") {
		t.Fatal("InvokeOnly policy must allow approving Authority challenges")
	}
}
