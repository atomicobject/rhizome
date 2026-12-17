package ingress_test

import (
	"bytes"
	"context"
	"crypto/md5"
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
)

const testFIFOQueueURL = "https://sqs.us-east-1.amazonaws.com/000000000000/rzm-0123456789ab-github-webhook.fifo"

type fakeSQSFIFO struct {
	mu           sync.Mutex
	queueURL     string
	failSend     bool
	corruptMD5   bool
	omitMsgID    bool
	messages     []storedSQSMessage
	sentDedupIDs map[string]string
	seq          int
}

type storedSQSMessage struct {
	MessageID              string
	ReceiptHandle          string
	Body                   string
	MessageGroupID         string
	MessageDeduplicationID string
}

func newFakeSQSFIFO(queueURL string) *fakeSQSFIFO {
	return &fakeSQSFIFO{
		queueURL:     queueURL,
		sentDedupIDs: make(map[string]string),
	}
}

func (f *fakeSQSFIFO) SendMessage(_ context.Context, in ingress.SendInput) (ingress.SendOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.QueueURL != f.queueURL {
		return ingress.SendOutput{}, fmt.Errorf("wrong queue url %q", in.QueueURL)
	}
	if f.failSend {
		return ingress.SendOutput{}, errors.New("simulated SQS outage")
	}
	sum := md5.Sum([]byte(in.Body))
	md5Hex := hex.EncodeToString(sum[:])
	if f.corruptMD5 {
		md5Hex = strings.Repeat("0", 32)
	}
	if f.omitMsgID {
		return ingress.SendOutput{MD5OfMessageBody: md5Hex}, nil
	}
	if existing, ok := f.sentDedupIDs[in.MessageDeduplicationID]; ok {
		return ingress.SendOutput{MessageID: existing, MD5OfMessageBody: md5Hex}, nil
	}
	f.seq++
	msgID := fmt.Sprintf("msg-%d", f.seq)
	f.sentDedupIDs[in.MessageDeduplicationID] = msgID
	f.messages = append(f.messages, storedSQSMessage{
		MessageID:              msgID,
		ReceiptHandle:          fmt.Sprintf("rcpt-%d", f.seq),
		Body:                   in.Body,
		MessageGroupID:         in.MessageGroupID,
		MessageDeduplicationID: in.MessageDeduplicationID,
	})
	return ingress.SendOutput{MessageID: msgID, MD5OfMessageBody: md5Hex}, nil
}

func (f *fakeSQSFIFO) ReceiveMessages(_ context.Context, in ingress.ReceiveInput) ([]ingress.QueueMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.QueueURL != f.queueURL {
		return nil, fmt.Errorf("wrong queue url %q", in.QueueURL)
	}
	n := in.MaxMessages
	if n > len(f.messages) {
		n = len(f.messages)
	}
	out := make([]ingress.QueueMessage, 0, n)
	for _, m := range f.messages[:n] {
		out = append(out, ingress.QueueMessage{
			MessageID:     m.MessageID,
			ReceiptHandle: m.ReceiptHandle,
			Body:          m.Body,
		})
	}
	return out, nil
}

func (f *fakeSQSFIFO) DeleteMessage(_ context.Context, queueURL, receiptHandle string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if queueURL != f.queueURL {
		return fmt.Errorf("wrong queue url %q", queueURL)
	}
	kept := f.messages[:0]
	for _, m := range f.messages {
		if m.ReceiptHandle != receiptHandle {
			kept = append(kept, m)
		}
	}
	f.messages = kept
	return nil
}

func TestSQSEnqueueOpaqueMetadataDedupeAndConsumerRetry(t *testing.T) {
	b := testBinding("main")
	sqs := newFakeSQSFIFO(testFIFOQueueURL)

	if _, err := ingress.NewSQSEnqueuer(sqs, "https://sqs.us-east-1.amazonaws.com/000000000000/not-fifo", b, nil); err == nil {
		t.Fatal("expected error for non-FIFO queue URL")
	}

	fixedClock := func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }
	enqueuer, err := ingress.NewSQSEnqueuer(sqs, testFIFOQueueURL, b, fixedClock)
	if err != nil {
		t.Fatalf("NewSQSEnqueuer: %v", err)
	}
	wh, err := ingress.New(b, testSecret, enqueuer.Enqueue)
	if err != nil {
		t.Fatalf("ingress.New: %v", err)
	}

	hdr, body := signJSON(t, "push", "del-1", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	if rec := postWebhook(t, wh, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("first push status=%d, want 202", rec.Code)
	}
	if rec := postWebhook(t, wh, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("redelivered push status=%d, want 202", rec.Code)
	}
	if len(sqs.messages) != 1 {
		t.Fatalf("expected 1 deduplicated SQS message, got %d", len(sqs.messages))
	}

	expectedKey, _ := ingress.OpaqueKey(b)
	queuedBody := sqs.messages[0].Body
	if sqs.messages[0].MessageGroupID != expectedKey {
		t.Fatalf("MessageGroupID=%q, want %q", sqs.messages[0].MessageGroupID, expectedKey)
	}
	for _, forbidden := range []string{"main", strings.Repeat("2", 40), strings.Repeat("1", 40), string(testSecret), "user_id"} {
		if strings.Contains(queuedBody, forbidden) {
			t.Fatalf("queued envelope leaked %q: %s", forbidden, queuedBody)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(queuedBody), &parsed); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if len(parsed) != 6 || parsed["fence"] != false || parsed["kind"] != ingress.KindPush {
		t.Fatalf("unexpected envelope fields: %+v", parsed)
	}
	wantExactJSON := fmt.Sprintf(`{"binding_key":%q,"delivery_id":"del-1","fence":false,"kind":"push","received_at":1700000000,"v":1}`, expectedKey)
	if queuedBody != wantExactJSON {
		t.Fatalf("envelope wire JSON mismatch:\ngot:  %s\nwant: %s", queuedBody, wantExactJSON)
	}

	hdrRm, bodyRm := signJSON(t, "member", "del-rm", map[string]any{
		"action":       "removed",
		"installation": map[string]any{"id": 101},
		"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
		"member":       map[string]any{"id": 987654},
	}, testSecret)
	if rec := postWebhook(t, wh, http.MethodPost, "/webhook", hdrRm, bodyRm); rec.Code != http.StatusAccepted {
		t.Fatalf("member removed status=%d, want 202", rec.Code)
	}
	if len(sqs.messages) != 2 {
		t.Fatalf("expected 2 SQS messages, got %d", len(sqs.messages))
	}
	if strings.Contains(sqs.messages[1].Body, "987654") {
		t.Fatalf("queued envelope leaked user ID: %s", sqs.messages[1].Body)
	}
	if err := json.Unmarshal([]byte(sqs.messages[1].Body), &parsed); err != nil || parsed["fence"] != true {
		t.Fatalf("member removed envelope should mark fence=true: %s", sqs.messages[1].Body)
	}

	var handled []hosted.Delivery
	failFirst := true
	consumer, err := ingress.NewSQSConsumer(ingress.ConsumerConfig{
		Receiver: sqs,
		QueueURL: testFIFOQueueURL,
		Binding:  b,
		OnDelivery: func(_ context.Context, d hosted.Delivery) error {
			if failFirst {
				failFirst = false
				return errors.New("simulated worker crash")
			}
			handled = append(handled, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewSQSConsumer: %v", err)
	}

	processed, err := consumer.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce 1: %v", err)
	}
	if processed != 1 || consumer.FailedDeliveries() != 1 {
		t.Fatalf("processed=%d failed=%d, want 1 and 1", processed, consumer.FailedDeliveries())
	}
	if len(handled) != 1 || handled[0] != (hosted.Delivery{ID: "del-rm", Kind: ingress.KindMemberRemoved, UserID: 0, Scope: hosted.InvalidateUsers}) {
		t.Fatalf("unexpected handled after poll 1: %+v", handled)
	}
	if len(sqs.messages) != 1 {
		t.Fatalf("failed message should remain queued, got %d", len(sqs.messages))
	}

	processed, err = consumer.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce 2: %v", err)
	}
	if processed != 1 || len(sqs.messages) != 0 {
		t.Fatalf("processed=%d remaining=%d, want 1 and 0", processed, len(sqs.messages))
	}
	if len(handled) != 2 || handled[1] != (hosted.Delivery{ID: "del-1", Kind: ingress.KindPush, UserID: 0, Scope: hosted.SyncOnly}) {
		t.Fatalf("unexpected handled after poll 2: %+v", handled)
	}
}

func TestSQSEnqueueFailureAndConsumerRejectsTamperedEnvelopes(t *testing.T) {
	b := testBinding("main")
	other := hosted.Binding{InstallationID: 101, OwnerID: 202, RepoID: 999, Branch: "main"}
	sqs := newFakeSQSFIFO(testFIFOQueueURL)
	enqueuer, err := ingress.NewSQSEnqueuer(sqs, testFIFOQueueURL, b, nil)
	if err != nil {
		t.Fatalf("NewSQSEnqueuer: %v", err)
	}
	wh, err := ingress.New(b, testSecret, enqueuer.Enqueue)
	if err != nil {
		t.Fatalf("ingress.New: %v", err)
	}

	hdr, body := signJSON(t, "push", "del-outage", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	sqs.failSend = true
	if rec := postWebhook(t, wh, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("outage status=%d, want 503", rec.Code)
	}
	sqs.failSend = false

	sqs.corruptMD5 = true
	if rec := postWebhook(t, wh, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("corrupt md5 status=%d, want 503", rec.Code)
	}
	sqs.corruptMD5 = false

	sqs.omitMsgID = true
	if rec := postWebhook(t, wh, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing message id status=%d, want 503", rec.Code)
	}
	sqs.omitMsgID = false
	sqs.messages = nil

	otherEnv, err := ingress.NewEnvelope(other, hosted.Delivery{ID: "del-other", Kind: ingress.KindPush, Scope: hosted.SyncOnly}, time.Unix(100, 0))
	if err != nil {
		t.Fatalf("NewEnvelope: %v", err)
	}
	otherRaw, _ := otherEnv.Marshal()
	bKey, _ := ingress.OpaqueKey(b)
	tamperedExtra := fmt.Sprintf(`{"v":1,"delivery_id":"del-x","kind":"push","binding_key":%q,"fence":false,"received_at":100,"upstream_url":"https://evil.invalid/repo.git"}`, bKey)
	dupKey := fmt.Sprintf(`{"v":1,"delivery_id":"del-d","kind":"push","kind":"push","binding_key":%q,"fence":false,"received_at":100}`, bKey)
	oversized := strings.Repeat(" ", ingress.MaxEnvelopeBytes+1)

	sqs.messages = append(sqs.messages,
		storedSQSMessage{ReceiptHandle: "r-cross", Body: string(otherRaw)},
		storedSQSMessage{ReceiptHandle: "r-extra", Body: tamperedExtra},
		storedSQSMessage{ReceiptHandle: "r-dup", Body: dupKey},
		storedSQSMessage{ReceiptHandle: "r-big", Body: oversized},
	)

	var handled []hosted.Delivery
	consumer, err := ingress.NewSQSConsumer(ingress.ConsumerConfig{
		Receiver: sqs,
		QueueURL: testFIFOQueueURL,
		Binding:  b,
		OnDelivery: func(_ context.Context, d hosted.Delivery) error {
			handled = append(handled, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewSQSConsumer: %v", err)
	}
	processed, err := consumer.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
	if processed != 0 || len(handled) != 0 || len(sqs.messages) != 4 || consumer.FailedDeliveries() != 4 {
		t.Fatalf("poison messages not rejected cleanly: processed=%d handled=%d remaining=%d failed=%d",
			processed, len(handled), len(sqs.messages), consumer.FailedDeliveries())
	}

	forcedPushEnv := fmt.Sprintf(`{"binding_key":%q,"delivery_id":"del-f","fence":true,"kind":"push","received_at":100,"v":1}`, bKey)
	parsedForced, err := ingress.ParseEnvelope([]byte(forcedPushEnv), bKey)
	if err != nil {
		t.Fatalf("ParseEnvelope forced push: %v", err)
	}
	if d := parsedForced.Delivery(); d.Scope != hosted.InvalidateBinding || d.UserID != 0 {
		t.Fatalf("expected fence=true push to fail closed to InvalidateBinding, got %+v", d)
	}
	revokedEnv := fmt.Sprintf(`{"binding_key":%q,"delivery_id":"del-rev","fence":true,"kind":"github_app_authorization.revoked","received_at":100,"v":1}`, bKey)
	parsedRevoked, err := ingress.ParseEnvelope([]byte(revokedEnv), bKey)
	if err != nil {
		t.Fatalf("ParseEnvelope revoked: %v", err)
	}
	if d := parsedRevoked.Delivery(); d.Scope != hosted.InvalidateUsers || d.UserID != 0 {
		t.Fatalf("expected queued user revocation to invalidate all users (UserID=0), got %+v", d)
	}
}

func makeAPIGWv2Event(t *testing.T, hdr http.Header, body []byte, method, path string, asBase64 bool) []byte {
	t.Helper()
	flat := make(map[string]string, len(hdr))
	for k, vals := range hdr {
		if len(vals) > 0 {
			flat[k] = vals[0]
		}
	}
	encodedBody := string(body)
	if asBase64 {
		encodedBody = base64.StdEncoding.EncodeToString(body)
	}
	raw, err := json.Marshal(map[string]any{
		"version": "2.0",
		"rawPath": path,
		"headers": flat,
		"requestContext": map[string]any{
			"http": map[string]any{"method": method, "path": path},
		},
		"isBase64Encoded": asBase64,
		"body":            encodedBody,
	})
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	return raw
}

func TestLambdaAdapterPlainBase64ValidationAndOutage(t *testing.T) {
	b := testBinding("main")
	sqs := newFakeSQSFIFO(testFIFOQueueURL)
	enqueuer, err := ingress.NewSQSEnqueuer(sqs, testFIFOQueueURL, b, nil)
	if err != nil {
		t.Fatalf("NewSQSEnqueuer: %v", err)
	}
	wh, err := ingress.NewWithConfig(ingress.Config{
		Binding:      b,
		Secret:       testSecret,
		Enqueue:      enqueuer.Enqueue,
		MaxBodyBytes: 4096,
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	adapter, err := ingress.NewLambdaAdapter(wh, "/webhook")
	if err != nil {
		t.Fatalf("NewLambdaAdapter: %v", err)
	}

	hdr, body := signJSON(t, "push", "lam-1", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	resp := adapter.HandleEvent(context.Background(), makeAPIGWv2Event(t, hdr, body, "POST", "/webhook", false))
	if resp.StatusCode != http.StatusAccepted || resp.Headers["cache-control"] != "no-store" {
		t.Fatalf("plain event resp=%+v", resp)
	}

	hdr2, body2 := signJSON(t, "push", "lam-2", makePushPayload(b, strings.Repeat("2", 40), strings.Repeat("3", 40), false, false), testSecret)
	resp2 := adapter.HandleEvent(context.Background(), makeAPIGWv2Event(t, hdr2, body2, "POST", "/webhook", true))
	if resp2.StatusCode != http.StatusAccepted || len(sqs.messages) != 2 {
		t.Fatalf("base64 event resp=%+v msgs=%d", resp2, len(sqs.messages))
	}

	bigEv := makeAPIGWv2Event(t, hdr, bytes.Repeat([]byte("a"), 5000), "POST", "/webhook", true)
	if r := adapter.HandleEvent(context.Background(), bigEv); r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized b64 status=%d, want 413", r.StatusCode)
	}

	badB64, _ := json.Marshal(map[string]any{
		"version":         "2.0",
		"rawPath":         "/webhook",
		"headers":         map[string]string{"x-hub-signature-256": hdr.Get("X-Hub-Signature-256")},
		"requestContext":  map[string]any{"http": map[string]any{"method": "POST", "path": "/webhook"}},
		"isBase64Encoded": true,
		"body":            "!!!not-base64!!!",
	})
	if r := adapter.HandleEvent(context.Background(), badB64); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid b64 status=%d, want 400", r.StatusCode)
	}

	if r := adapter.HandleEvent(context.Background(), makeAPIGWv2Event(t, hdr, body, "GET", "/webhook", false)); r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d, want 405", r.StatusCode)
	}
	if r := adapter.HandleEvent(context.Background(), makeAPIGWv2Event(t, hdr, body, "POST", "/admin", false)); r.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong path status=%d, want 404", r.StatusCode)
	}

	mvEv, _ := json.Marshal(map[string]any{
		"httpMethod": "POST",
		"path":       "/webhook",
		"multiValueHeaders": map[string][]string{
			"X-Hub-Signature-256": {hdr.Get("X-Hub-Signature-256"), hdr.Get("X-Hub-Signature-256")},
			"X-GitHub-Event":      {"push"},
			"X-GitHub-Delivery":   {"mv-1"},
		},
		"isBase64Encoded": false,
		"body":            string(body),
	})
	if r := adapter.HandleEvent(context.Background(), mvEv); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("duplicate multiValueHeaders status=%d, want 400", r.StatusCode)
	}

	dupCaseEv, _ := json.Marshal(map[string]any{
		"version": "2.0",
		"rawPath": "/webhook",
		"headers": map[string]string{
			"X-Hub-Signature-256": hdr.Get("X-Hub-Signature-256"),
			"x-hub-signature-256": hdr.Get("X-Hub-Signature-256"),
			"X-GitHub-Event":      "push",
			"X-GitHub-Delivery":   "dup-case-1",
		},
		"requestContext":  map[string]any{"http": map[string]any{"method": "POST", "path": "/webhook"}},
		"isBase64Encoded": false,
		"body":            string(body),
	})
	if r := adapter.HandleEvent(context.Background(), dupCaseEv); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("case-colliding headers status=%d, want 400", r.StatusCode)
	}

	sqs.failSend = true
	if r := adapter.HandleEvent(context.Background(), makeAPIGWv2Event(t, hdr, body, "POST", "/webhook", false)); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("outage status=%d, want 503", r.StatusCode)
	}
}
