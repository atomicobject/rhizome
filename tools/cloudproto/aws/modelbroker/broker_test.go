package modelbroker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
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

func TestConfiguration(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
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
}

type fakeSecrets struct{ arn, key string }

func (s fakeSecrets) DescribeSecret(context.Context, *secretsmanager.DescribeSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error) {
	return &secretsmanager.DescribeSecretOutput{ARN: &s.arn, KmsKeyId: &s.key}, nil
}
func (s fakeSecrets) GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	return &secretsmanager.GetSecretValueOutput{ARN: &s.arn, SecretString: aws.String("sk-" + strings.Repeat("x", 25))}, nil
}

type ledgerFixture struct {
	mu       sync.Mutex
	bindings map[string]string
	seen     map[string]bool
	spent    map[string]int64
}

func attr(a types.AttributeValue) string { return a.(*types.AttributeValueMemberS).Value }
func num(a types.AttributeValue) int64 {
	v, _ := strconv.ParseInt(a.(*types.AttributeValueMemberN).Value, 10, 64)
	return v
}

func (db *ledgerFixture) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	var nonce string
	checks := map[string]bool{}
	charges := map[string]int64{}
	for _, item := range in.TransactItems {
		switch {
		case item.ConditionCheck != nil:
			c := item.ConditionCheck
			pk := attr(c.Key["pk"])
			a := c.ExpressionAttributeValues
			if *c.TableName != "authority" || db.bindings[pk] != attr(a[":hash"]) ||
				!a[":yes"].(*types.AttributeValueMemberBOOL).Value || num(a[":expiry"]) <= time.Now().Unix() ||
				*c.ConditionExpression != "bindingHash = :hash AND allowed = :yes AND validUntil >= :expiry" {
				return nil, denied
			}
			checks[pk] = true
		case item.Put != nil:
			p := item.Put
			nonce = attr(p.Item["pk"])
			if *p.TableName != "ledger" || *p.ConditionExpression != "attribute_not_exists(pk)" || db.seen[nonce] {
				return nil, denied
			}
		case item.Update != nil:
			u := item.Update
			pk := attr(u.Key["pk"])
			if *u.TableName != "ledger" || *u.UpdateExpression != "ADD spentMicros :cost" ||
				!strings.Contains(*u.ConditionExpression, "spentMicros <= :remaining") ||
				db.spent[pk] > num(u.ExpressionAttributeValues[":remaining"]) {
				return nil, denied
			}
			charges[pk] = num(u.ExpressionAttributeValues[":cost"])
		}
	}
	if len(checks) != 3 || len(charges) != 2 || charges["global"] <= 0 || !strings.HasPrefix(nonce, "nonce/") {
		return nil, denied
	}
	db.seen[nonce] = true
	for pk, cost := range charges {
		db.spent[pk] += cost
	}
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

type fixture struct {
	t             *testing.T
	b             *Broker
	client        modelcall.Client
	db            *ledgerFixture
	turn          modelcall.Turn
	guest, issuer ed25519.PrivateKey
	calls         atomic.Int32
	reply         string
	status        int
	raw           []byte
	capture       bool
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
	db := &ledgerFixture{bindings: AuthorityBindings(turn), seen: map[string]bool{}, spent: map[string]int64{}}
	f := &fixture{t: t, b: b, db: db, turn: turn, guest: guest, issuer: issuer, reply: syntheticResponse, status: 200}
	b.db, b.secrets, b.transport = db, fakeSecrets{b.secret, b.key}, f
	f.client, err = NewClient(alias, issuer, f)
	if err != nil {
		t.Fatal(err)
	}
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
	f.raw = in.Payload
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
	_, _ = f.client.Ask(f.t.Context(), f.turn, f.sign, allow)
	var e envelope
	if !canonical(f.raw, &e) {
		f.t.Fatal("expected signed invocation")
	}
	return e
}

func TestAsk(t *testing.T) {
	f := setup(t)
	answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
	if err != nil || answer != "A & B" || f.calls.Load() != 1 {
		t.Fatal(answer, err)
	}
	cost := int64((len(payload(f.turn))+4096)*2 + 4096*10)
	if f.db.spent["global"] != cost || f.db.spent["user/"+fingerprint(f.turn.Subject)] != cost {
		t.Fatal("wrong reservation")
	}
}

func TestAuthorizationFences(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		f := setup(t)
		n := 0
		answer, err := f.client.Ask(t.Context(), f.turn, f.sign, func(context.Context) error {
			n++
			if n == failAt {
				return errors.New("private detail")
			}
			return nil
		})
		if err != denied || answer != "" || n != failAt || (f.calls.Load() != 0) != (failAt == 3) {
			t.Fatal(failAt, err)
		}
	}
}
