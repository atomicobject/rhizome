package modelbroker

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	runtime "github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-lambda-go/lambdacontext"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

const (
	alias             = "arn:aws:lambda:us-east-1:000000000000:function:rzm-test-model:live"
	syntheticResponse = `{"status":"completed","model":"gpt-6.2-sol","usage":{"input_tokens":37,"output_tokens":4,"total_tokens":41},"output":[{"type":"reasoning"},{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"A & B"}]}]}`
)

func environment(pub ed25519.PublicKey) map[string]string {
	return map[string]string{
		"BROKER_ALIAS_ARN": alias,
		"KMS_ALIAS":        "alias/rzm-test-model-openai",
		"KMS_KEY_ARN":      "arn:aws:kms:us-east-1:000000000000:key/00000000-0000-0000-0000-000000000000",
		"SECRET_ARN":       "arn:aws:secretsmanager:us-east-1:000000000000:secret:fixture-abcdef",
		"AUTHORITY_TABLE":  "authority", "LEDGER_TABLE": "ledger",
		"ISSUER_PUBLIC_KEY":       base64.StdEncoding.EncodeToString(pub),
		"SUBJECT_LIMIT_MICRO_USD": "1000000", "GLOBAL_LIMIT_MICRO_USD": "2000000",
	}
}

type zeroSigner struct{}

func (zeroSigner) Public() crypto.PublicKey {
	return ed25519.PublicKey(make([]byte, ed25519.PublicKeySize))
}
func (zeroSigner) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return nil, errors.New("unused")
}

func TestConfiguration(t *testing.T) {
	t.Parallel()
	pub, issuer, _ := ed25519.GenerateKey(rand.Reader)
	for name := range environment(pub) {
		for _, val := range []string{"", "invalid"} {
			if strings.HasSuffix(name, "TABLE") && val != "" {
				val = "!"
			}
			env := environment(pub)
			env[name] = val
			if _, err := parseSettings(func(k string) string { return env[k] }); err == nil {
				t.Errorf("accepted %s=%q", name, val)
			}
		}
	}
	for name, value := range map[string]string{"SUBJECT_LIMIT_MICRO_USD": "0", "GLOBAL_LIMIT_MICRO_USD": "1", "KMS_ALIAS": "alias/other", "LEDGER_TABLE": "authority", "ISSUER_PUBLIC_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32))} {
		env := environment(pub)
		env[name] = value
		if _, err := parseSettings(func(k string) string { return env[k] }); err == nil {
			t.Errorf("accepted %s=%q", name, value)
		}
	}

	realDB := dynamodb.New(dynamodb.Options{Region: "us-east-1"})
	inv := &fixture{t: t}
	if _, err := NewClient(alias, issuer, inv, "authority", realDB); err != nil {
		t.Fatalf("expected valid NewClient, got %v", err)
	}
	for name, err := range map[string]error{
		"bad alias":  func() error { _, e := NewClient("invalid", issuer, inv, "authority", realDB); return e }(),
		"nil signer": func() error { _, e := NewClient(alias, nil, inv, "authority", realDB); return e }(),
		"short key": func() error {
			_, e := NewClient(alias, ed25519.PrivateKey("short"), inv, "authority", realDB)
			return e
		}(),
		"zero pubkey":   func() error { _, e := NewClient(alias, zeroSigner{}, inv, "authority", realDB); return e }(),
		"nil invoker":   func() error { _, e := NewClient(alias, issuer, nil, "authority", realDB); return e }(),
		"empty table":   func() error { _, e := NewClient(alias, issuer, inv, "", realDB); return e }(),
		"invalid table": func() error { _, e := NewClient(alias, issuer, inv, "bad/table", realDB); return e }(),
		"nil db":        func() error { _, e := NewClient(alias, issuer, inv, "authority", nil); return e }(),
	} {
		if err != denied {
			t.Errorf("%s: expected denied, got %v", name, err)
		}
	}
}

type fakeSecrets struct{ arn, key string }

func (s fakeSecrets) DescribeSecret(context.Context, *secretsmanager.DescribeSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error) {
	return &secretsmanager.DescribeSecretOutput{ARN: &s.arn, KmsKeyId: &s.key}, nil
}
func (s fakeSecrets) GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	return &secretsmanager.GetSecretValueOutput{ARN: &s.arn, SecretString: aws.String("sk-" + strings.Repeat("x", 25))}, nil
}

type ledgerFixture struct {
	mu             sync.Mutex
	authority      map[string]attributes
	seen           map[string]bool
	spent          map[string]int64
	putHook        func(pk string, item attributes)
	updateHook     func(pk string, item attributes)
	beforeTransact func()
	leaked         bool
}

func attr(a types.AttributeValue) string { return a.(*types.AttributeValueMemberS).Value }
func num(a types.AttributeValue) int64 {
	v, _ := strconv.ParseInt(a.(*types.AttributeValueMemberN).Value, 10, 64)
	return v
}

func cloneAttrs(in attributes) attributes {
	out := make(attributes, len(in))
	maps.Copy(out, in)
	return out
}

func (db *ledgerFixture) checkClean(item attributes) {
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

func (db *ledgerFixture) PutItem(ctx context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if aws.ToString(in.TableName) != "authority" || aws.ToString(in.ConditionExpression) != "attribute_not_exists(pk)" {
		return nil, denied
	}
	// Mirror IAM: broker PutItem may only write pk, grantDigest, challenge, purgeAt.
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

func (db *ledgerFixture) GetItem(ctx context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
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

func (db *ledgerFixture) UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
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
	if db.updateHook != nil {
		db.updateHook(pk, item)
	}
	return &dynamodb.UpdateItemOutput{}, nil
}

func (db *ledgerFixture) TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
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
			pk := attr(u.Key["pk"])
			if aws.ToString(u.TableName) != "ledger" || aws.ToString(u.UpdateExpression) != "ADD spentMicros :cost" ||
				!strings.Contains(aws.ToString(u.ConditionExpression), "spentMicros <= :remaining") ||
				db.spent[pk] > num(u.ExpressionAttributeValues[":remaining"]) {
				return nil, denied
			}
			charges[pk] = num(u.ExpressionAttributeValues[":cost"])
		default:
			return nil, denied
		}
	}
	if deletedPK == "" || len(charges) != 2 || charges["global"] <= 0 || !strings.HasPrefix(nonce, "nonce/") {
		return nil, denied
	}
	delete(db.authority, deletedPK)
	db.seen[nonce] = true
	for pk, cost := range charges {
		db.spent[pk] += cost
	}
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

type fixture struct {
	t              *testing.T
	b              *Broker
	client         *client
	db             *ledgerFixture
	turn           modelcall.Turn
	guest, issuer  ed25519.PrivateKey
	calls          atomic.Int32
	reply          string
	status         int
	rawMu          sync.Mutex
	raw            []byte
	capture        bool
	invokeOverride func(context.Context, *lambda.InvokeInput) (*lambda.InvokeOutput, error)
}

func setup(t *testing.T) *fixture {
	pub, issuer, _ := ed25519.GenerateKey(rand.Reader)
	gp, guest, _ := ed25519.GenerateKey(rand.Reader)
	turn := modelcall.Turn{Subject: "ao-subject", Session: "session-id", Vault: "test-vault", Revision: "test-revision", Lease: "test-lease", Question: "Which?", Context: "private evidence", RepoID: 19, Generation: 3, Epoch: 0, GuestKey: gp}
	env := environment(pub)
	b, err := NewBroker(aws.Config{Region: "us-east-1"}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	db := &ledgerFixture{authority: map[string]attributes{}, seen: map[string]bool{}, spent: map[string]int64{}}
	f := &fixture{t: t, b: b, db: db, turn: turn, guest: guest, issuer: issuer, reply: syntheticResponse, status: 200}
	b.db, b.secrets, b.transport = db, fakeSecrets{b.secret, b.key}, f
	b.wait, b.pollMin, b.pollMax = 250*time.Millisecond, 5*time.Millisecond, 25*time.Millisecond
	c, err := newClient(alias, issuer, f, b.authority, db)
	if err != nil {
		t.Fatal(err)
	}
	c.wait, c.pollMin, c.pollMax = 350*time.Millisecond, 5*time.Millisecond, 25*time.Millisecond
	f.client = c
	return f
}

func (f *fixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls.Add(1)
	body, _ := io.ReadAll(r.Body)
	var p map[string]any
	if r.Method != "POST" || r.URL.String() != "https://api.openai.com/v1/responses" || r.Header.Get("Authorization") != "Bearer sk-"+strings.Repeat("x", 25) ||
		json.Unmarshal(body, &p) != nil || p["model"] != "gpt-6.2-sol" || p["service_tier"] != "default" || p["store"] != false || p["tool_choice"] != "none" ||
		len(p["tools"].([]any)) != 0 || p["reasoning"].(map[string]any)["effort"] != "medium" ||
		p["max_output_tokens"] != float64(4096) || !strings.Contains(string(body), "private evidence") || strings.Contains(string(body), "ao-subject") {
		f.t.Error("unexpected provider request")
	}
	return &http.Response{StatusCode: f.status, Header: http.Header{"Location": {"https://invalid.example/"}}, Body: io.NopCloser(strings.NewReader(f.reply))}, nil
}

func (f *fixture) Invoke(ctx context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	if *in.FunctionName != alias || in.InvocationType != "RequestResponse" {
		f.t.Fatal("wrong invocation target")
	}
	f.rawMu.Lock()
	f.raw = in.Payload
	f.rawMu.Unlock()
	if f.invokeOverride != nil {
		return f.invokeOverride(ctx, in)
	}
	if f.capture {
		return nil, denied
	}
	data, err := runtime.NewHandlerWithOptions(f.b.Handle, runtime.WithSetEscapeHTML(true)).Invoke(lambdaContext(ctx), in.Payload)
	return &lambda.InvokeOutput{Payload: data, StatusCode: 200}, err
}

func lambdaContext(ctx context.Context) context.Context {
	return lambdacontext.NewContext(ctx, &lambdacontext.LambdaContext{InvokedFunctionArn: alias})
}

func (f *fixture) sign(_ context.Context, d [32]byte) ([]byte, error) {
	return ed25519.Sign(f.guest, append([]byte("rhizome-model-turn-v1\x00"), d[:]...)), nil
}
func allow(context.Context) error { return nil }
func (f *fixture) captureGrant() envelope {
	f.capture = true
	defer func() { f.capture = false }()
	_, _ = f.client.Ask(f.t.Context(), f.turn, f.sign, allow)
	var e envelope
	if !canonical(f.raw, &e) {
		f.t.Fatal("expected signed invocation")
	}
	return e
}

// approveOnPut automatically approves a challenge row as soon as Lambda writes it.
func (f *fixture) approveOnPut(now time.Time, grantExpires int64) {
	f.db.putHook = func(pk string, item attributes) {
		until := approvalUntilMs(now, grantExpires)
		item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
		item["approvedUntilMs"] = number(until)
	}
}

func TestAsk(t *testing.T) {
	t.Parallel()
	f := setup(t)
	answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
	if err != nil || answer != "A & B" || f.calls.Load() != 1 {
		t.Fatal(answer, err)
	}
	cost := int64((len(payload(f.turn))+4096)*2 + 4096*10)
	if f.db.spent["global"] != cost || f.db.spent["user/"+fingerprint(f.turn.Subject)] != cost {
		t.Fatal("wrong reservation")
	}
	if len(f.db.authority) != 0 {
		t.Fatalf("expected challenge to be consumed, found %d rows", len(f.db.authority))
	}
	if len(f.db.seen) != 1 {
		t.Fatalf("expected 1 ledger nonce, got %d", len(f.db.seen))
	}
	if f.db.leaked {
		t.Fatal("sensitive chat input or secret written to DynamoDB")
	}
}

func TestAuthorizationFences(t *testing.T) {
	t.Parallel()
	for _, failAt := range []int{1, 2, 3, 4} {
		f := setup(t)
		var n atomic.Int32
		answer, err := f.client.Ask(t.Context(), f.turn, f.sign, func(context.Context) error {
			if int(n.Add(1)) == failAt {
				return errors.New("private detail")
			}
			return nil
		})
		wantCall := failAt == 4
		if err != denied || answer != "" || int(n.Load()) != failAt || (f.calls.Load() == 1) != wantCall {
			t.Fatalf("failAt=%d: err=%v answer=%q calls=%d authCalls=%d", failAt, err, answer, f.calls.Load(), n.Load())
		}
		if !wantCall && len(f.db.seen) != 0 {
			t.Fatalf("failAt=%d: consumed ledger nonce without approval", failAt)
		}
	}
}

func TestApprovalNeverExtendsBeyondSignedExpiry(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := time.Now().Truncate(time.Second)
	var stage atomic.Int32
	// Grant issued at base, expires at base+30. During challenge approval, clock is at base+29.5s (0.5s left).
	f.client.now = func() time.Time {
		if stage.Load() > 0 {
			return base.Add(29*time.Second + 500*time.Millisecond)
		}
		return base
	}
	f.b.now = func() time.Time {
		return base.Add(29*time.Second + 500*time.Millisecond)
	}
	var observedUntil int64
	f.db.putHook = func(_ string, _ attributes) {
		stage.Store(1)
	}
	f.db.updateHook = func(_ string, item attributes) {
		observedUntil, _ = int64Attr(item, "approvedUntilMs")
	}
	answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
	if err != nil || answer != "A & B" {
		t.Fatalf("expected success near expiry, got answer=%q err=%v", answer, err)
	}
	wantExpiryMs := (base.Unix() + lifetime) * 1000
	if observedUntil != wantExpiryMs {
		t.Fatalf("approvedUntilMs=%d, want capped at grant expiry %d", observedUntil, wantExpiryMs)
	}
}

func TestChallengeAttributesAndTTL(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var seenPK, seenDigest, seenChallenge string
	var seenPurge int64
	f.db.putHook = func(pk string, item attributes) {
		seenPK = pk
		seenDigest, _ = stringAttr(item, "grantDigest")
		seenChallenge, _ = stringAttr(item, "challenge")
		seenPurge, _ = int64Attr(item, "purgeAt")
	}
	answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
	if err != nil || answer != "A & B" {
		t.Fatal(answer, err)
	}
	var e envelope
	if !canonical(f.raw, &e) {
		t.Fatal("expected canonical grant")
	}
	d := e.Grant.digest(payload(e.Grant.Turn))
	wantDigest := hex.EncodeToString(d[:])
	if seenPK != challengeKey(e.Grant.Nonce) || seenDigest != wantDigest || !validHex32(seenChallenge) {
		t.Fatalf("unexpected challenge attributes: pk=%q digest=%q challenge=%q", seenPK, seenDigest, seenChallenge)
	}
	if seenPurge != e.Grant.Expires+challengeTTLBuffer {
		t.Fatalf("purgeAt=%d, want %d", seenPurge, e.Grant.Expires+challengeTTLBuffer)
	}
}

type trackingAuthority struct {
	authorityStore
	active atomic.Int32
}

func (a *trackingAuthority) GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	a.active.Add(1)
	defer a.active.Add(-1)
	return a.authorityStore.GetItem(ctx, in, opts...)
}

func (a *trackingAuthority) UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	a.active.Add(1)
	defer a.active.Add(-1)
	return a.authorityStore.UpdateItem(ctx, in, opts...)
}

func TestClientGoroutinesFinish(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		run  func(*fixture, context.Context) error
		want error
	}{
		{"success", func(f *fixture, ctx context.Context) error {
			_, err := f.client.Ask(ctx, f.turn, f.sign, allow)
			return err
		}, nil},
		{"invoke error", func(f *fixture, ctx context.Context) error {
			f.invokeOverride = func(context.Context, *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
				return nil, errors.New("invoke boom")
			}
			_, err := f.client.Ask(ctx, f.turn, f.sign, allow)
			return err
		}, denied},
		{"spoofed 200", func(f *fixture, ctx context.Context) error {
			f.invokeOverride = func(context.Context, *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
				return &lambda.InvokeOutput{StatusCode: 200, Payload: []byte(`"A & B"`)}, nil
			}
			_, err := f.client.Ask(ctx, f.turn, f.sign, allow)
			return err
		}, denied},
		{"context cancel", func(f *fixture, ctx context.Context) error {
			cctx, cancel := context.WithCancel(ctx)
			f.invokeOverride = func(ictx context.Context, _ *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
				cancel()
				<-ictx.Done()
				return nil, ictx.Err()
			}
			_, err := f.client.Ask(cctx, f.turn, f.sign, allow)
			return err
		}, denied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			tracker := &trackingAuthority{authorityStore: f.db}
			f.client.db = tracker
			if err := tc.run(f, t.Context()); err != tc.want {
				t.Fatalf("err=%v, want %v", err, tc.want)
			}
			if got := tracker.active.Load(); got != 0 {
				t.Fatalf("approver still active after Ask returned: %d", got)
			}
		})
	}
}

// A slow DynamoDB commit may succeed using the time supplied before the RPC.
// A consumed request must still fail closed if its short approval has expired.
func TestApprovalExpiresDuringReservation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := time.Now()
	now := base
	f.client.now = func() time.Time { return base }
	f.b.now = func() time.Time { return now }
	f.db.beforeTransact = func() { now = base.Add(4 * time.Second) }
	answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
	if err != denied || answer != "" || f.calls.Load() != 0 || len(f.db.seen) != 1 {
		t.Fatal("late reservation reached provider or lost ledger entry", err, f.calls.Load())
	}
}
