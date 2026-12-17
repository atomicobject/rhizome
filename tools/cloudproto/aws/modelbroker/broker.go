package modelbroker

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambdacontext"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

type secrets interface {
	DescribeSecret(context.Context, *secretsmanager.DescribeSecretInput, ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error)
	GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

type settings struct {
	alias, secret, key, authority, ledger string
	issuer                                ed25519.PublicKey
	subjectLimit, globalLimit             int64
}

type Broker struct {
	settings
	db        transactions
	secrets   secrets
	transport http.RoundTripper
}

var (
	tableName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,255}$`)
	keyID     = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	secretID  = regexp.MustCompile(`^[a-zA-Z0-9/_+=.@-]{1,512}-[a-zA-Z0-9]{6}$`)
	apiKey    = regexp.MustCompile(`^sk-[a-zA-Z0-9_-]{20,512}$`)
)

func parseSettings(env func(string) string) (settings, error) {
	var s settings
	s.alias = env("BROKER_ALIAS_ARN")
	parts := aliasPattern.FindStringSubmatch(s.alias)
	if parts == nil || env("KMS_ALIAS") != "alias/"+parts[3]+"-openai" {
		return s, denied
	}
	scope := parts[1] + ":" + parts[2] + ":"
	s.secret = env("SECRET_ARN")
	s.key = env("KMS_KEY_ARN")
	secret, ok := strings.CutPrefix(s.secret, "arn:aws:secretsmanager:"+scope+"secret:")
	key, valid := strings.CutPrefix(s.key, "arn:aws:kms:"+scope+"key/")
	if !ok || !secretID.MatchString(secret) || !valid || !keyID.MatchString(key) {
		return s, denied
	}
	s.authority = env("AUTHORITY_TABLE")
	s.ledger = env("LEDGER_TABLE")
	if !tableName.MatchString(s.authority) || !tableName.MatchString(s.ledger) || s.authority == s.ledger {
		return s, denied
	}
	issuer, err := base64.StdEncoding.Strict().DecodeString(env("ISSUER_PUBLIC_KEY"))
	if err != nil || !validKey(issuer) {
		return s, denied
	}
	s.issuer = issuer
	s.subjectLimit, err = strconv.ParseInt(env("SUBJECT_LIMIT_MICRO_USD"), 10, 64)
	if err != nil || s.subjectLimit <= 0 {
		return s, denied
	}
	s.globalLimit, err = strconv.ParseInt(env("GLOBAL_LIMIT_MICRO_USD"), 10, 64)
	if err != nil || s.globalLimit < s.subjectLimit {
		return s, denied
	}
	return s, nil
}

func NewBroker(cfg aws.Config, env func(string) string) (*Broker, error) {
	if env == nil {
		return nil, denied
	}
	s, err := parseSettings(env)
	if err != nil || cfg.Region != aliasPattern.FindStringSubmatch(s.alias)[1] {
		return nil, denied
	}
	return &Broker{s, dynamodb.NewFromConfig(cfg), secretsmanager.NewFromConfig(cfg), &http.Transport{
		TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second,
	}}, nil
}

func (b *Broker) credential(ctx context.Context) (string, error) {
	meta, err := b.secrets.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: &b.secret})
	if err != nil || meta == nil || aws.ToString(meta.ARN) != b.secret || aws.ToString(meta.KmsKeyId) != b.key || meta.DeletedDate != nil {
		return "", denied
	}
	v, err := b.secrets.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: &b.secret, VersionStage: aws.String("AWSCURRENT")})
	if err != nil || v == nil || aws.ToString(v.ARN) != b.secret || !apiKey.MatchString(aws.ToString(v.SecretString)) {
		return "", denied
	}
	return *v.SecretString, nil
}

func (b *Broker) Handle(ctx context.Context, raw json.RawMessage) (string, error) {
	lc, ok := lambdacontext.FromContext(ctx)
	var e envelope
	if !ok || lc == nil || lc.InvokedFunctionArn != b.alias || len(raw) > maxEnvelope || !canonical(raw, &e) || !e.Grant.valid(time.Now(), b.alias) {
		return "", denied
	}
	g := e.Grant
	body := payload(g.Turn)
	if !e.verify(b.issuer, g.digest(body)) {
		return "", denied
	}
	key, err := b.credential(ctx)
	if err != nil || !g.valid(time.Now(), b.alias) {
		return "", denied
	}
	if b.reserve(ctx, g, reserveCost(len(body))) != nil || !g.valid(time.Now(), b.alias) || ctx.Err() != nil {
		return "", denied
	}
	return respond(ctx, b.transport, key, body)
}
