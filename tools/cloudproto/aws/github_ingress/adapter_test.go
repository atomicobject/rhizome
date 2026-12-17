package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

const (
	testQueueURL  = "https://sqs.us-east-1.amazonaws.com/000000000000/rzm-0123456789ab-github-webhook.fifo"
	testSecretARN = "arn:aws:secretsmanager:us-east-1:000000000000:secret:test-webhook"
)

var testWebhookSecret = []byte("lambda-webhook-secret-canary-424242")

type fakeAWSSQS struct {
	mu         sync.Mutex
	queueURL   string
	failSend   bool
	corruptMD5 bool
	messages   []storedAWSMessage
	dedupIDs   map[string]string
	seq        int
}

type storedAWSMessage struct {
	id      string
	receipt string
	body    string
	groupID string
	dedupID string
}

func newFakeAWSSQS(queueURL string) *fakeAWSSQS {
	return &fakeAWSSQS{
		queueURL: queueURL,
		dedupIDs: make(map[string]string),
	}
}

func (f *fakeAWSSQS) SendMessage(_ context.Context, in *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if aws.ToString(in.QueueUrl) != f.queueURL {
		return nil, fmt.Errorf("unexpected queue url %q", aws.ToString(in.QueueUrl))
	}
	if f.failSend {
		return nil, errors.New("simulated SQS outage")
	}
	body := aws.ToString(in.MessageBody)
	sum := md5.Sum([]byte(body))
	md5Hex := hex.EncodeToString(sum[:])
	if f.corruptMD5 {
		md5Hex = strings.Repeat("0", 32)
	}
	dedupID := aws.ToString(in.MessageDeduplicationId)
	if existing, ok := f.dedupIDs[dedupID]; ok {
		return &sqs.SendMessageOutput{
			MessageId:        aws.String(existing),
			MD5OfMessageBody: aws.String(md5Hex),
		}, nil
	}
	f.seq++
	id := fmt.Sprintf("msg-%d", f.seq)
	f.dedupIDs[dedupID] = id
	f.messages = append(f.messages, storedAWSMessage{
		id:      id,
		receipt: fmt.Sprintf("rcpt-%d", f.seq),
		body:    body,
		groupID: aws.ToString(in.MessageGroupId),
		dedupID: dedupID,
	})
	return &sqs.SendMessageOutput{
		MessageId:        aws.String(id),
		MD5OfMessageBody: aws.String(md5Hex),
	}, nil
}

func (f *fakeAWSSQS) ReceiveMessage(_ context.Context, in *sqs.ReceiveMessageInput, _ ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if aws.ToString(in.QueueUrl) != f.queueURL {
		return nil, fmt.Errorf("unexpected queue url %q", aws.ToString(in.QueueUrl))
	}
	n := int(in.MaxNumberOfMessages)
	if n > len(f.messages) {
		n = len(f.messages)
	}
	out := make([]sqstypes.Message, 0, n)
	for _, m := range f.messages[:n] {
		out = append(out, sqstypes.Message{
			MessageId:     aws.String(m.id),
			ReceiptHandle: aws.String(m.receipt),
			Body:          aws.String(m.body),
		})
	}
	return &sqs.ReceiveMessageOutput{Messages: out}, nil
}

func (f *fakeAWSSQS) DeleteMessage(_ context.Context, in *sqs.DeleteMessageInput, _ ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if aws.ToString(in.QueueUrl) != f.queueURL {
		return nil, fmt.Errorf("unexpected queue url %q", aws.ToString(in.QueueUrl))
	}
	rcpt := aws.ToString(in.ReceiptHandle)
	kept := f.messages[:0]
	for _, m := range f.messages {
		if m.receipt != rcpt {
			kept = append(kept, m)
		}
	}
	f.messages = kept
	return &sqs.DeleteMessageOutput{}, nil
}

type fakeAWSSecrets struct {
	mu        sync.Mutex
	secretARN string
	value     []byte
	binary    bool
	failErr   error
	calls     int
}

func (f *fakeAWSSecrets) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failErr != nil {
		return nil, f.failErr
	}
	if aws.ToString(in.SecretId) != f.secretARN {
		return nil, errors.New("wrong secret ARN")
	}
	if f.binary {
		return &secretsmanager.GetSecretValueOutput{SecretBinary: append([]byte(nil), f.value...)}, nil
	}
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String(string(f.value))}, nil
}

func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func signWebhookBody(event, deliveryID string, payload any, secret []byte) (map[string]string, []byte) {
	raw, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	return map[string]string{
		"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil)),
		"X-GitHub-Event":      event,
		"X-GitHub-Delivery":   deliveryID,
		"Content-Type":        "application/json",
	}, raw
}

func makeV2Event(t *testing.T, headers map[string]string, body []byte, method, path string, asBase64 bool) []byte {
	t.Helper()
	encoded := string(body)
	if asBase64 {
		encoded = base64.StdEncoding.EncodeToString(body)
	}
	raw, err := json.Marshal(map[string]any{
		"version":         "2.0",
		"rawPath":         path,
		"headers":         headers,
		"requestContext":  map[string]any{"http": map[string]any{"method": method, "path": path}},
		"isBase64Encoded": asBase64,
		"body":            encoded,
	})
	if err != nil {
		t.Fatalf("marshal v2 event: %v", err)
	}
	return raw
}

func TestLoadBindingAndFetchSecretValidation(t *testing.T) {
	goodEnv := map[string]string{
		"GITHUB_INSTALLATION_ID": "101",
		"GITHUB_OWNER_ID":        "202",
		"GITHUB_REPO_ID":         "303",
		"GITHUB_BRANCH":          "release/v1.0",
	}
	b, err := LoadBindingFromEnv(mapLookup(goodEnv))
	if err != nil {
		t.Fatalf("LoadBindingFromEnv: %v", err)
	}
	if b != (hosted.Binding{InstallationID: 101, OwnerID: 202, RepoID: 303, Branch: "release/v1.0"}) {
		t.Fatalf("unexpected binding %+v", b)
	}

	for _, bad := range []map[string]string{
		{"GITHUB_INSTALLATION_ID": "0", "GITHUB_OWNER_ID": "202", "GITHUB_REPO_ID": "303", "GITHUB_BRANCH": "main"},
		{"GITHUB_INSTALLATION_ID": "abc", "GITHUB_OWNER_ID": "202", "GITHUB_REPO_ID": "303", "GITHUB_BRANCH": "main"},
		{"GITHUB_INSTALLATION_ID": "101", "GITHUB_OWNER_ID": "202", "GITHUB_REPO_ID": "303", "GITHUB_BRANCH": "refs/heads/main"},
		{"GITHUB_OWNER_ID": "202", "GITHUB_REPO_ID": "303", "GITHUB_BRANCH": "main"},
	} {
		if _, err := LoadBindingFromEnv(mapLookup(bad)); err == nil {
			t.Fatalf("expected binding error for %+v", bad)
		}
	}

	smBin := &fakeAWSSecrets{secretARN: testSecretARN, value: testWebhookSecret, binary: true}
	got, err := FetchWebhookSecret(context.Background(), smBin, testSecretARN)
	if err != nil || !bytes.Equal(got, testWebhookSecret) {
		t.Fatalf("binary secret fetch failed: err=%v", err)
	}

	smStr := &fakeAWSSecrets{secretARN: testSecretARN, value: testWebhookSecret, binary: false}
	got, err = FetchWebhookSecret(context.Background(), smStr, testSecretARN)
	if err != nil || !bytes.Equal(got, testWebhookSecret) {
		t.Fatalf("string secret fetch failed: err=%v", err)
	}

	if _, err := FetchWebhookSecret(context.Background(), smStr, "not-an-arn"); err == nil {
		t.Fatal("expected error for non-SecretsManager ARN")
	}
	smEmpty := &fakeAWSSecrets{secretARN: testSecretARN, value: nil, binary: false}
	if _, err := FetchWebhookSecret(context.Background(), smEmpty, testSecretARN); err == nil {
		t.Fatal("expected error for empty secret")
	}
	smFail := &fakeAWSSecrets{secretARN: testSecretARN, failErr: fmt.Errorf("denied %s", string(testWebhookSecret))}
	_, err = FetchWebhookSecret(context.Background(), smFail, testSecretARN)
	if err == nil || strings.Contains(err.Error(), string(testWebhookSecret)) {
		t.Fatalf("secret fetch error must fail and never leak secret: %v", err)
	}
}

func TestLambdaBuildAdapterRuntimeAndConsumerEndToEnd(t *testing.T) {
	sqsMock := newFakeAWSSQS(testQueueURL)
	smMock := &fakeAWSSecrets{secretARN: testSecretARN, value: testWebhookSecret, binary: true}
	env := map[string]string{
		"GITHUB_INSTALLATION_ID": "101",
		"GITHUB_OWNER_ID":        "202",
		"GITHUB_REPO_ID":         "303",
		"GITHUB_BRANCH":          "main",
		"WEBHOOK_QUEUE_URL":      testQueueURL,
		"WEBHOOK_SECRET_ARN":     testSecretARN,
		"WEBHOOK_MAX_BODY_BYTES": "4096",
	}

	fixedClock := func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }
	adapter, err := BuildAdapter(context.Background(), mapLookup(env), sqsMock, smMock, fixedClock)
	if err != nil {
		t.Fatalf("BuildAdapter: %v", err)
	}
	if smMock.calls != 1 {
		t.Fatalf("expected 1 Secrets Manager call, got %d", smMock.calls)
	}

	pushPayload := map[string]any{
		"ref":          "refs/heads/main",
		"before":       strings.Repeat("1", 40),
		"after":        strings.Repeat("2", 40),
		"forced":       false,
		"deleted":      false,
		"installation": map[string]any{"id": 101},
		"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
	}
	hdr, body := signWebhookBody("push", "lam-1", pushPayload, testWebhookSecret)
	resp := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr, body, "POST", "/webhook", false))
	if resp.StatusCode != http.StatusAccepted || resp.Headers["cache-control"] != "no-store" {
		t.Fatalf("plain event failed: %+v", resp)
	}

	hdr2, body2 := signWebhookBody("member", "lam-2", map[string]any{
		"action":       "removed",
		"installation": map[string]any{"id": 101},
		"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
		"member":       map[string]any{"id": 778899},
	}, testWebhookSecret)
	resp2 := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr2, body2, "POST", "/webhook", true))
	if resp2.StatusCode != http.StatusAccepted || len(sqsMock.messages) != 2 {
		t.Fatalf("base64 member removal failed: resp=%+v msgs=%d", resp2, len(sqsMock.messages))
	}
	if strings.Contains(sqsMock.messages[1].body, "778899") {
		t.Fatalf("queued envelope leaked user ID: %s", sqsMock.messages[1].body)
	}

	if r := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr, bytes.Repeat([]byte("a"), 5000), "POST", "/webhook", true)); r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized b64=%d, want 413", r.StatusCode)
	}
	badB64Ev, _ := json.Marshal(map[string]any{
		"version":         "2.0",
		"rawPath":         "/webhook",
		"headers":         hdr,
		"requestContext":  map[string]any{"http": map[string]any{"method": "POST", "path": "/webhook"}},
		"isBase64Encoded": true,
		"body":            "!!!not-base64!!!",
	})
	if r := adapter.HandleEvent(context.Background(), badB64Ev); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid b64=%d, want 400", r.StatusCode)
	}
	dupMVEv, _ := json.Marshal(map[string]any{
		"httpMethod": "POST",
		"path":       "/webhook",
		"multiValueHeaders": map[string][]string{
			"X-Hub-Signature-256": {hdr["X-Hub-Signature-256"], hdr["X-Hub-Signature-256"]},
			"X-GitHub-Event":      {"push"},
			"X-GitHub-Delivery":   {"mv-dup"},
		},
		"isBase64Encoded": false,
		"body":            string(body),
	})
	if r := adapter.HandleEvent(context.Background(), dupMVEv); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("duplicate multiValueHeaders=%d, want 400", r.StatusCode)
	}
	badSigHdr, _ := signWebhookBody("push", "lam-bad", pushPayload, []byte("wrong-secret"))
	if r := adapter.HandleEvent(context.Background(), makeV2Event(t, badSigHdr, body, "POST", "/webhook", false)); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong secret=%d, want 401", r.StatusCode)
	}
	if r := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr, body, "GET", "/webhook", false)); r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET=%d, want 405", r.StatusCode)
	}
	if r := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr, body, "POST", "/admin", false)); r.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong path=%d, want 404", r.StatusCode)
	}

	sqsMock.failSend = true
	if r := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr, body, "POST", "/webhook", false)); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("outage=%d, want 503", r.StatusCode)
	}
	sqsMock.failSend = false
	sqsMock.corruptMD5 = true
	if r := adapter.HandleEvent(context.Background(), makeV2Event(t, hdr, body, "POST", "/webhook", false)); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("corrupt md5=%d, want 503", r.StatusCode)
	}
	sqsMock.corruptMD5 = false

	var delivered []hosted.Delivery
	binding := hosted.Binding{InstallationID: 101, OwnerID: 202, RepoID: 303, Branch: "main"}
	consumer, err := NewAWSSQSConsumer(sqsMock, testQueueURL, binding, func(_ context.Context, d hosted.Delivery) error {
		delivered = append(delivered, d)
		return nil
	}, 10, 0)
	if err != nil {
		t.Fatalf("NewAWSSQSConsumer: %v", err)
	}
	processed, err := consumer.PollOnce(context.Background())
	if err != nil || processed != 2 || len(sqsMock.messages) != 0 {
		t.Fatalf("PollOnce processed=%d remaining=%d err=%v", processed, len(sqsMock.messages), err)
	}
	if delivered[0] != (hosted.Delivery{ID: "lam-1", Kind: ingress.KindPush, UserID: 0, Scope: hosted.SyncOnly}) {
		t.Fatalf("unexpected delivery[0]: %+v", delivered[0])
	}
	if delivered[1] != (hosted.Delivery{ID: "lam-2", Kind: ingress.KindMemberRemoved, UserID: 0, Scope: hosted.InvalidateUsers}) {
		t.Fatalf("unexpected delivery[1]: %+v", delivered[1])
	}

	initCalls := 0
	failInit := true
	rt := newRuntimeHandler(func(ctx context.Context) (*ingress.LambdaAdapter, error) {
		initCalls++
		if failInit {
			return nil, errors.New("missing env")
		}
		return BuildAdapter(ctx, mapLookup(env), sqsMock, smMock, fixedClock)
	})
	rawEv := makeV2Event(t, hdr, body, "POST", "/webhook", false)
	if r, err := rt.Handle(context.Background(), rawEv); err != nil || r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("failed init resp=%+v err=%v, want 503", r, err)
	}
	failInit = false
	for range 2 {
		if r, err := rt.Handle(context.Background(), rawEv); err != nil || r.StatusCode != http.StatusAccepted {
			t.Fatalf("recovered resp=%+v err=%v, want 202", r, err)
		}
	}
	if initCalls != 2 {
		t.Fatalf("expected cached adapter after recovery (2 init calls), got %d", initCalls)
	}

	badMaxEnv := map[string]string{
		"GITHUB_INSTALLATION_ID": "101",
		"GITHUB_OWNER_ID":        "202",
		"GITHUB_REPO_ID":         "303",
		"GITHUB_BRANCH":          "main",
		"WEBHOOK_QUEUE_URL":      testQueueURL,
		"WEBHOOK_SECRET_ARN":     testSecretARN,
		"WEBHOOK_MAX_BODY_BYTES": "2097152",
	}
	if _, err := BuildAdapter(context.Background(), mapLookup(badMaxEnv), sqsMock, smMock, fixedClock); err == nil {
		t.Fatal("expected error for WEBHOOK_MAX_BODY_BYTES > 1 MiB")
	}
}
