package ingress

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	EnvelopeVersion  = 1
	MaxEnvelopeBytes = 4096
	MaxEnvelopeDepth = 4
)

type Envelope struct {
	BindingKey string `json:"binding_key"`
	DeliveryID string `json:"delivery_id"`
	Fence      bool   `json:"fence"`
	Kind       string `json:"kind"`
	ReceivedAt int64  `json:"received_at"`
	Version    int    `json:"v"`
}

func NewEnvelope(binding hosted.Binding, d hosted.Delivery, now time.Time) (Envelope, error) {
	key, err := OpaqueKey(binding)
	if err != nil {
		return Envelope{}, err
	}
	env := Envelope{
		BindingKey: key,
		DeliveryID: d.ID,
		Fence:      d.Scope != hosted.SyncOnly || IsFenceKind(d.Kind),
		Kind:       d.Kind,
		ReceivedAt: now.UTC().Unix(),
		Version:    EnvelopeVersion,
	}
	if err := env.Validate(); err != nil {
		return Envelope{}, err
	}
	return env, nil
}

func (e Envelope) Validate() error {
	if e.Version != EnvelopeVersion {
		return errors.New("unsupported envelope version")
	}
	if !validDeliveryID(e.DeliveryID) {
		return errors.New("invalid delivery_id")
	}
	if _, ok := ScopeForKind(e.Kind); !ok {
		return errors.New("unsupported envelope kind")
	}
	if !isHexLen(e.BindingKey, 32) {
		return errors.New("invalid binding_key")
	}
	if e.ReceivedAt < 0 {
		return errors.New("received_at must be a non-negative integer")
	}
	return nil
}

func (e Envelope) Marshal() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(e)
}

func ParseEnvelope(raw []byte, expectedBindingKey string) (Envelope, error) {
	if !isHexLen(expectedBindingKey, 32) {
		return Envelope{}, errors.New("invalid expected binding_key")
	}
	if len(raw) == 0 || len(raw) > MaxEnvelopeBytes {
		return Envelope{}, errors.New("queue envelope exceeds size limit")
	}
	data, err := parseStrictJSONObject(raw, MaxEnvelopeDepth)
	if err != nil {
		return Envelope{}, err
	}
	if len(data) != 6 {
		return Envelope{}, errors.New("queue envelope schema mismatch")
	}
	version, okVer := asPositiveInt(data["v"])
	deliveryID, okDel := data["delivery_id"].(string)
	kind, okKind := data["kind"].(string)
	bindingKey, okKey := data["binding_key"].(string)
	fence, okFence := data["fence"].(bool)
	receivedAt, okRecv := asNonNegativeInt(data["received_at"])
	if !okVer || !okDel || !okKind || !okKey || !okFence || !okRecv {
		return Envelope{}, errors.New("queue envelope schema mismatch")
	}
	env := Envelope{
		BindingKey: bindingKey,
		DeliveryID: deliveryID,
		Fence:      fence,
		Kind:       kind,
		ReceivedAt: receivedAt,
		Version:    int(version),
	}
	if err := env.Validate(); err != nil {
		return Envelope{}, err
	}
	if subtle.ConstantTimeCompare([]byte(env.BindingKey), []byte(expectedBindingKey)) != 1 {
		return Envelope{}, errors.New("queue envelope binding_key mismatch")
	}
	return env, nil
}

func (e Envelope) Delivery() hosted.Delivery {
	scope, ok := ScopeForKind(e.Kind)
	if !ok {
		scope = hosted.InvalidateBinding
	}
	if scope == hosted.SyncOnly && e.Fence {
		scope = hosted.InvalidateBinding
	}
	// User identities never enter the queue, so user signals leave UserID zero
	// and instruct the consumer to invalidate all users on this binding.
	return hosted.Delivery{
		ID:     e.DeliveryID,
		Kind:   e.Kind,
		UserID: 0,
		Scope:  scope,
	}
}

type SendInput struct {
	QueueURL               string
	Body                   string
	MessageGroupID         string
	MessageDeduplicationID string
}

type SendOutput struct {
	MessageID        string
	MD5OfMessageBody string
}

type QueueSender interface {
	SendMessage(ctx context.Context, in SendInput) (SendOutput, error)
}

type ReceiveInput struct {
	QueueURL        string
	MaxMessages     int
	WaitTimeSeconds int
}

type QueueMessage struct {
	MessageID     string
	ReceiptHandle string
	Body          string
}

type QueueReceiver interface {
	ReceiveMessages(ctx context.Context, in ReceiveInput) ([]QueueMessage, error)
	DeleteMessage(ctx context.Context, queueURL, receiptHandle string) error
}

func validateFIFOQueueURL(raw string) error {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n\x00") {
		return errors.New("queue_url must target an SQS FIFO queue (.fifo)")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("queue_url must be an https SQS FIFO queue URL")
	}
	if !strings.HasSuffix(u.Path, ".fifo") {
		return errors.New("queue_url must target an SQS FIFO queue (.fifo)")
	}
	return nil
}

type SQSEnqueuer struct {
	sender     QueueSender
	queueURL   string
	binding    hosted.Binding
	bindingKey string
	clock      func() time.Time
}

func NewSQSEnqueuer(sender QueueSender, queueURL string, binding hosted.Binding, clock func() time.Time) (*SQSEnqueuer, error) {
	if sender == nil {
		return nil, errors.New("sqs sender is required")
	}
	if err := validateFIFOQueueURL(queueURL); err != nil {
		return nil, err
	}
	bindingKey, err := OpaqueKey(binding)
	if err != nil {
		return nil, err
	}
	if clock == nil {
		clock = time.Now
	}
	return &SQSEnqueuer{
		sender:     sender,
		queueURL:   queueURL,
		binding:    binding,
		bindingKey: bindingKey,
		clock:      clock,
	}, nil
}

func (e *SQSEnqueuer) Enqueue(ctx context.Context, d hosted.Delivery) error {
	env, err := NewEnvelope(e.binding, d, e.clock())
	if err != nil {
		return err
	}
	body, err := env.Marshal()
	if err != nil {
		return err
	}
	out, err := e.sender.SendMessage(ctx, SendInput{
		QueueURL:               e.queueURL,
		Body:                   string(body),
		MessageGroupID:         e.bindingKey,
		MessageDeduplicationID: DeduplicationID(e.bindingKey, env.DeliveryID),
	})
	if err != nil {
		return errors.New("sqs send_message failed")
	}
	if out.MessageID == "" {
		return errors.New("sqs send_message did not return MessageId")
	}
	if out.MD5OfMessageBody != "" {
		sum := md5.Sum(body)
		expectedMD5 := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(out.MD5OfMessageBody), []byte(expectedMD5)) != 1 {
			return errors.New("sqs MD5OfMessageBody mismatch")
		}
	}
	return nil
}

type ConsumerConfig struct {
	Receiver        QueueReceiver
	QueueURL        string
	Binding         hosted.Binding
	OnDelivery      func(context.Context, hosted.Delivery) error
	MaxMessages     int
	WaitTimeSeconds int
}

type SQSConsumer struct {
	receiver         QueueReceiver
	queueURL         string
	binding          hosted.Binding
	bindingKey       string
	onDelivery       func(context.Context, hosted.Delivery) error
	maxMessages      int
	waitTimeSeconds  int
	failedDeliveries atomic.Int64
}

func NewSQSConsumer(cfg ConsumerConfig) (*SQSConsumer, error) {
	if cfg.Receiver == nil {
		return nil, errors.New("sqs receiver is required")
	}
	if err := validateFIFOQueueURL(cfg.QueueURL); err != nil {
		return nil, err
	}
	bindingKey, err := OpaqueKey(cfg.Binding)
	if err != nil {
		return nil, err
	}
	if cfg.OnDelivery == nil {
		return nil, errors.New("on_delivery callback is required")
	}
	maxMessages := cfg.MaxMessages
	if maxMessages == 0 {
		maxMessages = 10
	}
	if maxMessages < 1 || maxMessages > 10 {
		return nil, errors.New("max_messages must be between 1 and 10")
	}
	if cfg.WaitTimeSeconds < 0 || cfg.WaitTimeSeconds > 20 {
		return nil, errors.New("wait_time_seconds must be between 0 and 20")
	}
	return &SQSConsumer{
		receiver:        cfg.Receiver,
		queueURL:        cfg.QueueURL,
		binding:         cfg.Binding,
		bindingKey:      bindingKey,
		onDelivery:      cfg.OnDelivery,
		maxMessages:     maxMessages,
		waitTimeSeconds: cfg.WaitTimeSeconds,
	}, nil
}

func (c *SQSConsumer) FailedDeliveries() int64 {
	return c.failedDeliveries.Load()
}

func (c *SQSConsumer) ProcessMessage(ctx context.Context, msg QueueMessage) (Envelope, error) {
	if msg.Body == "" || msg.ReceiptHandle == "" {
		return Envelope{}, errors.New("malformed SQS message")
	}
	env, err := ParseEnvelope([]byte(msg.Body), c.bindingKey)
	if err != nil {
		return Envelope{}, err
	}
	if err := c.onDelivery(ctx, env.Delivery()); err != nil {
		return Envelope{}, err
	}
	if err := c.receiver.DeleteMessage(ctx, c.queueURL, msg.ReceiptHandle); err != nil {
		return Envelope{}, err
	}
	return env, nil
}

func (c *SQSConsumer) PollOnce(ctx context.Context) (int, error) {
	msgs, err := c.receiver.ReceiveMessages(ctx, ReceiveInput{
		QueueURL:        c.queueURL,
		MaxMessages:     c.maxMessages,
		WaitTimeSeconds: c.waitTimeSeconds,
	})
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, msg := range msgs {
		if _, err := c.ProcessMessage(ctx, msg); err != nil {
			// Leave failed messages undeleted for retry and continue so a poison message cannot block a later revocation.
			c.failedDeliveries.Add(1)
			continue
		}
		processed++
	}
	return processed, nil
}
