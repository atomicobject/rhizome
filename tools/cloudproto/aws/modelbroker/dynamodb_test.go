package modelbroker

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestDynamoDBLocal(t *testing.T) {
	t.Parallel()
	endpoint := os.Getenv("MODELBROKER_DYNAMODB_ENDPOINT")
	if endpoint == "" {
		t.Skip("run test-local.sh for DynamoDB Local")
	}
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(endpoint) {
		t.Fatal("loopback only")
	}
	db := dynamodb.New(dynamodb.Options{
		Region: "us-east-1", BaseEndpoint: &endpoint, RetryMaxAttempts: 1,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "local", SecretAccessKey: "synthetic"}, nil
		}),
		HTTPClient: &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	f := setup(t)
	f.b.db = db
	f.b.wait, f.b.pollMin, f.b.pollMax = 400*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond
	realClient, err := NewClient(alias, f.issuer, f, f.b.authority, db)
	if err != nil {
		t.Fatal(err)
	}
	// Tighten polling bounds for fast deterministic local testing while exercising exported NewClient.
	realClient.(*client).wait = 600 * time.Millisecond
	realClient.(*client).pollMin = 10 * time.Millisecond
	realClient.(*client).pollMax = 50 * time.Millisecond

	ctx := lambdaContext(t.Context())
	for _, table := range []string{f.b.authority, f.b.ledger} {
		_, err := db.CreateTable(ctx, &dynamodb.CreateTableInput{
			TableName: &table, BillingMode: types.BillingModePayPerRequest,
			KeySchema:            []types.KeySchemaElement{{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash}},
			AttributeDefinitions: []types.AttributeDefinition{{AttributeName: aws.String("pk"), AttributeType: types.ScalarAttributeTypeS}},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.UpdateTimeToLive(ctx, &dynamodb.UpdateTimeToLiveInput{
			TableName: &table,
			TimeToLiveSpecification: &types.TimeToLiveSpecification{
				AttributeName: aws.String("purgeAt"),
				Enabled:       aws.Bool(true),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Direct invocation with absent controller approval must be denied, leaving a TTL'd challenge with no chat input or secrets.
	absentEnv := f.captureGrant()
	if _, err := f.b.Handle(ctx, f.raw); err != denied || f.calls.Load() != 0 {
		t.Fatal("accepted invocation without live controller approval")
	}
	absentRow, err := db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: &f.b.authority, Key: attributes{"pk": str(challengeKey(absentEnv.Grant.Nonce))}, ConsistentRead: aws.Bool(true),
	})
	if err != nil || len(absentRow.Item) == 0 {
		t.Fatalf("expected unconsumed challenge row in authority table: err=%v", err)
	}
	purgeAt, okPurge := int64Attr(absentRow.Item, "purgeAt")
	if !okPurge || purgeAt <= absentEnv.Grant.Expires {
		t.Fatalf("invalid challenge TTL purgeAt=%d", purgeAt)
	}
	for _, v := range absentRow.Item {
		if s, ok := v.(*types.AttributeValueMemberS); ok {
			for _, secret := range []string{f.turn.Question, f.turn.Context, f.turn.Subject, "sk-"} {
				if strings.Contains(s.Value, secret) {
					t.Fatalf("sensitive value %q leaked into authority table", secret)
				}
			}
		}
	}

	// 2. Denied authorize(ctx) at challenge approval step must reject without calling provider.
	var authCalls atomic.Int32
	if answer, err := realClient.Ask(t.Context(), f.turn, f.sign, func(context.Context) error {
		if authCalls.Add(1) == 3 {
			return errors.New("revoked consent")
		}
		return nil
	}); err != denied || answer != "" || f.calls.Load() != 0 {
		t.Fatalf("expected challenge-time denial, got answer=%q err=%v calls=%d", answer, err, f.calls.Load())
	}

	// 3. Tampered / stale approvals in DynamoDB must be rejected atomically by TransactWriteItems.
	for _, tc := range []struct {
		name  string
		until func(e envelope) int64
	}{
		{"stale approval", func(_ envelope) int64 { return time.Now().Add(-50 * time.Millisecond).UnixMilli() }},
		{"approval exceeds 3s", func(_ envelope) int64 { return time.Now().Add(5 * time.Second).UnixMilli() }},
		{"approval exceeds grant expiry", func(e envelope) int64 { return e.Grant.Expires*1000 + 100 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := f.captureGrant()
			pk := challengeKey(e.Grant.Nonce)
			done := make(chan struct{})
			go func() {
				defer close(done)
				deadline := time.Now().Add(300 * time.Millisecond)
				for time.Now().Before(deadline) {
					out, err := db.GetItem(ctx, &dynamodb.GetItemInput{
						TableName: &f.b.authority, Key: attributes{"pk": str(pk)}, ConsistentRead: aws.Bool(true),
					})
					if err == nil && len(out.Item) > 0 {
						_, _ = db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
							TableName:        &f.b.authority,
							Key:              attributes{"pk": str(pk)},
							UpdateExpression: aws.String("SET approved = :yes, approvedUntilMs = :until"),
							ExpressionAttributeValues: attributes{
								":yes":   &types.AttributeValueMemberBOOL{Value: true},
								":until": number(tc.until(e)),
							},
						})
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			_, handleErr := f.b.Handle(ctx, f.raw)
			<-done
			if handleErr != denied || f.calls.Load() != 0 {
				t.Fatalf("%s: expected denial, got err=%v calls=%d", tc.name, handleErr, f.calls.Load())
			}
		})
	}

	// 4. Full happy path via exported NewClient + real DynamoDB Local.
	answer, err := realClient.Ask(t.Context(), f.turn, f.sign, allow)
	if err != nil || answer != "A & B" || f.calls.Load() != 1 {
		t.Fatalf("expected success, got answer=%q err=%v calls=%d", answer, err, f.calls.Load())
	}
	var okEnv envelope
	if !canonical(f.raw, &okEnv) {
		t.Fatal("expected canonical grant")
	}
	afterRow, err := db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: &f.b.authority, Key: attributes{"pk": str(challengeKey(okEnv.Grant.Nonce))}, ConsistentRead: aws.Bool(true),
	})
	if err != nil || len(afterRow.Item) != 0 {
		t.Fatalf("expected challenge row to be atomically deleted after reserve, got err=%v len=%d", err, len(afterRow.Item))
	}
	nonceRow, err := db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: &f.b.ledger, Key: attributes{"pk": str("nonce/" + hex.EncodeToString(okEnv.Grant.Nonce))}, ConsistentRead: aws.Bool(true),
	})
	if err != nil || len(nonceRow.Item) == 0 {
		t.Fatalf("expected nonce row in ledger: err=%v", err)
	}

	// 5. Concurrent replay race + delayed post-success replay must only allow one provider call.
	raceEnv := f.captureGrant()
	raceRaw := f.raw
	approveCtx, cancelApprove := context.WithCancel(t.Context())
	approveDone := make(chan struct{})
	go func() {
		defer close(approveDone)
		_ = realClient.(*client).approveChallenge(approveCtx, approveCtx, raceEnv.Grant, raceEnv.Grant.digest(payload(raceEnv.Grant.Turn)), allow)
	}()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { _, _ = f.b.Handle(ctx, raceRaw) })
	}
	wg.Wait()
	cancelApprove()
	<-approveDone
	if f.calls.Load() != 2 {
		t.Fatalf("expected one additional request after replay race, got %d total calls", f.calls.Load())
	}
	// Delayed replay of raceRaw even if an attacker tries to approve again must still fail on Ledger nonce guard.
	delayDone := make(chan struct{})
	delayCtx, cancelDelay := context.WithCancel(t.Context())
	go func() {
		defer close(delayDone)
		_ = realClient.(*client).approveChallenge(delayCtx, delayCtx, raceEnv.Grant, raceEnv.Grant.digest(payload(raceEnv.Grant.Turn)), allow)
	}()
	_, replayErr := f.b.Handle(ctx, raceRaw)
	cancelDelay()
	<-delayDone
	if replayErr != denied || f.calls.Load() != 2 {
		t.Fatalf("accepted delayed replay on DynamoDB Local: err=%v calls=%d", replayErr, f.calls.Load())
	}

	// 6. Budget enforcement and atomic rollback verification on real DynamoDB Local.
	cost := reserveCost(len(payload(f.turn)))
	f.b.subjectLimit = 2 * cost // already spent 2*cost from calls #1 and #2
	if _, err := realClient.Ask(t.Context(), f.turn, f.sign, allow); err != denied || f.calls.Load() != 2 {
		t.Fatal("subject budget exceeded should deny")
	}
	var failedEnv envelope
	if !canonical(f.raw, &failedEnv) {
		t.Fatal("expected canonical grant")
	}
	// Verify failed TransactWriteItems did NOT consume ledger nonce or charge spend.
	failedNonce, err := db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: &f.b.ledger, Key: attributes{"pk": str("nonce/" + hex.EncodeToString(failedEnv.Grant.Nonce))}, ConsistentRead: aws.Bool(true),
	})
	if err != nil || len(failedNonce.Item) != 0 {
		t.Fatal("failed reservation wrote ledger nonce")
	}
	f.b.subjectLimit = 3 * cost
	f.b.globalLimit = 3 * cost
	if answer, err := realClient.Ask(t.Context(), f.turn, f.sign, allow); err != nil || answer != "A & B" || f.calls.Load() != 3 {
		t.Fatalf("failed reservation consumed spend: answer=%q err=%v calls=%d", answer, err, f.calls.Load())
	}
	secondTurn := modelcall.Turn{
		Subject: "second-user", Session: "session2", Vault: f.turn.Vault, Revision: f.turn.Revision,
		Lease: f.turn.Lease, Question: f.turn.Question, Context: f.turn.Context,
		RepoID: f.turn.RepoID, Generation: f.turn.Generation, Epoch: f.turn.Epoch, GuestKey: f.turn.GuestKey,
	}
	if _, err := realClient.Ask(t.Context(), secondTurn, f.sign, allow); err != denied || f.calls.Load() != 3 {
		t.Fatal("global budget exceeded should deny")
	}
}
