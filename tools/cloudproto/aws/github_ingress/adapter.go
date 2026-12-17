package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type SQSAPI interface {
	SendMessage(ctx context.Context, params *sqs.SendMessageInput, optFns ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

type SQSConsumerAPI interface {
	ReceiveMessage(ctx context.Context, params *sqs.ReceiveMessageInput, optFns ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error)
	DeleteMessage(ctx context.Context, params *sqs.DeleteMessageInput, optFns ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error)
}

type SecretsManagerAPI interface {
	GetSecretValue(ctx context.Context, params *secretsmanager.GetSecretValueInput, optFns ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

func LoadBindingFromEnv(lookup func(string) (string, bool)) (hosted.Binding, error) {
	if lookup == nil {
		return hosted.Binding{}, errors.New("missing environment lookup")
	}
	instID, err := parseStrictEnvInt64(lookup, "GITHUB_INSTALLATION_ID")
	if err != nil {
		return hosted.Binding{}, errors.New("missing or invalid GitHub binding environment configuration")
	}
	ownerID, err := parseStrictEnvInt64(lookup, "GITHUB_OWNER_ID")
	if err != nil {
		return hosted.Binding{}, errors.New("missing or invalid GitHub binding environment configuration")
	}
	repoID, err := parseStrictEnvInt64(lookup, "GITHUB_REPO_ID")
	if err != nil {
		return hosted.Binding{}, errors.New("missing or invalid GitHub binding environment configuration")
	}
	branch, ok := lookup("GITHUB_BRANCH")
	if !ok {
		return hosted.Binding{}, errors.New("missing or invalid GitHub binding environment configuration")
	}
	b := hosted.Binding{
		InstallationID: instID,
		OwnerID:        ownerID,
		RepoID:         repoID,
		Branch:         branch,
	}
	if err := ingress.ValidateBinding(b); err != nil {
		return hosted.Binding{}, errors.New("missing or invalid GitHub binding environment configuration")
	}
	return b, nil
}

func parseStrictEnvInt64(lookup func(string) (string, bool), key string) (int64, error) {
	raw, ok := lookup(key)
	if !ok || raw == "" {
		return 0, errors.New("missing integer env")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, errors.New("invalid integer env")
		}
	}
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || val <= 0 {
		return 0, errors.New("non-positive integer env")
	}
	return val, nil
}

func FetchWebhookSecret(ctx context.Context, client SecretsManagerAPI, secretARN string) ([]byte, error) {
	if client == nil {
		return nil, errors.New("secrets manager client is required")
	}
	if !strings.HasPrefix(secretARN, "arn:aws:secretsmanager:") || strings.ContainsAny(secretARN, " \t\r\n\x00") {
		return nil, errors.New("WEBHOOK_SECRET_ARN must be an AWS Secrets Manager ARN")
	}
	out, err := client.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{
		SecretId: aws.String(secretARN),
	})
	if err != nil || out == nil {
		return nil, errors.New("failed to load webhook secret")
	}
	if len(out.SecretBinary) > 0 {
		secret := make([]byte, len(out.SecretBinary))
		copy(secret, out.SecretBinary)
		return secret, nil
	}
	if out.SecretString != nil && len(*out.SecretString) > 0 {
		return []byte(*out.SecretString), nil
	}
	return nil, errors.New("webhook secret value is empty")
}

func BuildAdapter(
	ctx context.Context,
	lookup func(string) (string, bool),
	sqsClient SQSAPI,
	secretsClient SecretsManagerAPI,
	clock func() time.Time,
) (*ingress.LambdaAdapter, error) {
	binding, err := LoadBindingFromEnv(lookup)
	if err != nil {
		return nil, err
	}
	queueURL, _ := lookup("WEBHOOK_QUEUE_URL")
	secretARN, _ := lookup("WEBHOOK_SECRET_ARN")
	expectedPath, okPath := lookup("WEBHOOK_PATH")
	if !okPath || expectedPath == "" {
		expectedPath = ingress.DefaultWebhookPath
	}

	maxBodyBytes := ingress.DefaultMaxBodyBytes
	if rawMax, okMax := lookup("WEBHOOK_MAX_BODY_BYTES"); okMax {
		parsed, err := parseStrictEnvInt64(func(string) (string, bool) { return rawMax, true }, "WEBHOOK_MAX_BODY_BYTES")
		if err != nil || parsed < 1 || parsed > ingress.DefaultMaxBodyBytes {
			return nil, errors.New("WEBHOOK_MAX_BODY_BYTES out of permitted range")
		}
		maxBodyBytes = int(parsed)
	}

	if sqsClient == nil {
		return nil, errors.New("sqs client is required")
	}
	secret, err := FetchWebhookSecret(ctx, secretsClient, secretARN)
	if err != nil {
		return nil, err
	}
	defer clear(secret)

	enqueuer, err := ingress.NewSQSEnqueuer(&awsSQSSender{client: sqsClient}, queueURL, binding, clock)
	if err != nil {
		return nil, err
	}
	handler, err := ingress.NewWithConfig(ingress.Config{
		Binding:      binding,
		Secret:       secret,
		Enqueue:      enqueuer.Enqueue,
		MaxBodyBytes: maxBodyBytes,
		Path:         expectedPath,
	})
	if err != nil {
		return nil, err
	}
	return ingress.NewLambdaAdapter(handler, expectedPath)
}

func NewAWSSQSConsumer(
	client SQSConsumerAPI,
	queueURL string,
	binding hosted.Binding,
	onDelivery func(context.Context, hosted.Delivery) error,
	maxMessages int,
	waitTimeSeconds int,
) (*ingress.SQSConsumer, error) {
	if client == nil {
		return nil, errors.New("sqs consumer client is required")
	}
	return ingress.NewSQSConsumer(ingress.ConsumerConfig{
		Receiver:        &awsSQSReceiver{client: client},
		QueueURL:        queueURL,
		Binding:         binding,
		OnDelivery:      onDelivery,
		MaxMessages:     maxMessages,
		WaitTimeSeconds: waitTimeSeconds,
	})
}

type awsSQSSender struct {
	client SQSAPI
}

func (s *awsSQSSender) SendMessage(ctx context.Context, in ingress.SendInput) (ingress.SendOutput, error) {
	out, err := s.client.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl:               aws.String(in.QueueURL),
		MessageBody:            aws.String(in.Body),
		MessageGroupId:         aws.String(in.MessageGroupID),
		MessageDeduplicationId: aws.String(in.MessageDeduplicationID),
	})
	if err != nil || out == nil {
		return ingress.SendOutput{}, errors.New("sqs send failed")
	}
	return ingress.SendOutput{
		MessageID:        aws.ToString(out.MessageId),
		MD5OfMessageBody: aws.ToString(out.MD5OfMessageBody),
	}, nil
}

type awsSQSReceiver struct {
	client SQSConsumerAPI
}

func (r *awsSQSReceiver) ReceiveMessages(ctx context.Context, in ingress.ReceiveInput) ([]ingress.QueueMessage, error) {
	out, err := r.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
		QueueUrl:            aws.String(in.QueueURL),
		MaxNumberOfMessages: int32(in.MaxMessages),
		WaitTimeSeconds:     int32(in.WaitTimeSeconds),
	})
	if err != nil || out == nil {
		return nil, errors.New("sqs receive failed")
	}
	msgs := make([]ingress.QueueMessage, 0, len(out.Messages))
	for _, m := range out.Messages {
		msgs = append(msgs, ingress.QueueMessage{
			MessageID:     aws.ToString(m.MessageId),
			ReceiptHandle: aws.ToString(m.ReceiptHandle),
			Body:          aws.ToString(m.Body),
		})
	}
	return msgs, nil
}

func (r *awsSQSReceiver) DeleteMessage(ctx context.Context, queueURL, receiptHandle string) error {
	_, err := r.client.DeleteMessage(ctx, &sqs.DeleteMessageInput{
		QueueUrl:      aws.String(queueURL),
		ReceiptHandle: aws.String(receiptHandle),
	})
	if err != nil {
		return errors.New("sqs delete failed")
	}
	return nil
}
