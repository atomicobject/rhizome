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
	particleLimit, particleRateLimit      int64
	rateWindowSeconds                     int64
}

type Broker struct {
	settings
	db        brokerStore
	secrets   secrets
	transport http.RoundTripper
	now       func() time.Time
	wait      time.Duration
	pollMin   time.Duration
	pollMax   time.Duration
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
	if raw := env("PARTICLE_LIMIT_MICRO_USD"); raw != "" {
		s.particleLimit, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || s.particleLimit <= 0 || s.particleLimit > s.globalLimit {
			return s, denied
		}
	}
	if raw := env("PARTICLE_RATE_LIMIT"); raw != "" {
		s.particleRateLimit, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || s.particleRateLimit <= 0 {
			return s, denied
		}
	}
	if raw := env("RATE_WINDOW_SECONDS"); raw != "" {
		s.rateWindowSeconds, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || s.rateWindowSeconds <= 0 {
			return s, denied
		}
	}
	if s.particleRateLimit > 0 && s.rateWindowSeconds <= 0 {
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
	return &Broker{
		settings: s,
		db:       dynamodb.NewFromConfig(cfg),
		secrets:  secretsmanager.NewFromConfig(cfg),
		transport: &http.Transport{
			TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second,
		},
		now:     time.Now,
		wait:    brokerWaitTimeout,
		pollMin: pollInitialBackoff,
		pollMax: pollMaxBackoff,
	}, nil
}

func (b *Broker) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *Broker) waitTimeout() time.Duration {
	if b.wait > 0 {
		return b.wait
	}
	return brokerWaitTimeout
}

func (b *Broker) pollBounds() (time.Duration, time.Duration) {
	minD, maxD := b.pollMin, b.pollMax
	if minD <= 0 {
		minD = pollInitialBackoff
	}
	if maxD < minD {
		maxD = max(minD, pollMaxBackoff)
	}
	return minD, maxD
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
	if !ok || lc == nil || lc.InvokedFunctionArn != b.alias || len(raw) > maxEnvelope || !canonical(raw, &e) || !e.Grant.valid(b.clock(), b.alias) {
		return "", denied
	}
	g := e.Grant
	body := payload(g.Turn)
	digest := g.digest(body)
	if !e.verify(b.issuer, digest) {
		return "", denied
	}
	cost := reserveCost(len(body))
	if cost > b.subjectLimit || cost > b.globalLimit || (b.particleLimit > 0 && cost > b.particleLimit) {
		return "", denied
	}
	challengeHex, err := b.issueChallenge(ctx, g, digest)
	if err != nil {
		return "", denied
	}
	approvedUntil, err := b.waitApproval(ctx, g, digest, challengeHex)
	if err != nil {
		return "", denied
	}
	key, err := b.credential(ctx)
	if err != nil || !g.valid(b.clock(), b.alias) {
		return "", denied
	}
	// The reservation condition uses the time before the DynamoDB round trip.
	// Keep the charge on an ambiguous delay, but withhold the provider request.
	if b.reserve(ctx, g, digest, challengeHex, cost) != nil || b.clock().UnixMilli() >= approvedUntil || !g.valid(b.clock(), b.alias) || ctx.Err() != nil {
		return "", denied
	}
	return respond(ctx, b.transport, key, body)
}
