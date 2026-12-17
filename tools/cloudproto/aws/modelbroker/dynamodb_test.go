package modelbroker

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestDynamoDBLocal(t *testing.T) {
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
	}
	write := func(allowed bool, expiry int64) {
		for pk, binding := range AuthorityBindings(f.turn) {
			_, err := db.PutItem(ctx, &dynamodb.PutItemInput{TableName: &f.b.authority, Item: attributes{
				"pk": str(pk), "bindingHash": str(binding), "allowed": &types.AttributeValueMemberBOOL{Value: allowed || !strings.HasPrefix(pk, "session/")}, "validUntil": number(expiry),
			}})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	expiry := time.Now().Unix() + 120
	f.captureGrant()
	checkDenied := func() {
		if _, err := f.b.Handle(ctx, f.raw); err == nil || f.calls.Load() != 0 {
			t.Fatal("unauthorized provider call")
		}
	}
	checkDenied()
	write(false, expiry)
	checkDenied()
	write(true, expiry-120)
	checkDenied()
	f.turn.Lease = "new-lease"
	write(true, expiry)
	checkDenied()
	f.turn.Lease = "test-lease"
	write(true, expiry)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { _, _ = f.b.Handle(ctx, f.raw) })
	}
	wg.Wait()
	if f.calls.Load() != 1 {
		t.Fatalf("expected one request after replay race, got %d", f.calls.Load())
	}
	cost := reserveCost(len(payload(f.turn)))
	f.captureGrant()
	f.b.subjectLimit = cost
	if _, err := f.b.Handle(ctx, f.raw); err == nil {
		t.Fatal("subject budget exceeded")
	}
	f.b.subjectLimit = 2 * cost
	f.b.globalLimit = 2 * cost
	if _, err := f.b.Handle(ctx, f.raw); err != nil {
		t.Fatal("failed reservation consumed nonce or spend")
	}
	f.turn.Subject = "second-user"
	f.turn.Session = "session2"
	write(true, expiry)
	f.captureGrant()
	if _, err := f.b.Handle(ctx, f.raw); err == nil || f.calls.Load() != 2 {
		t.Fatal("global budget exceeded")
	}
}
