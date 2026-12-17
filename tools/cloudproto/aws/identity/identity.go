package identity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
)

type Identity struct {
	run               string
	account           string
	bucket            string
	awsDir            string
	region            string
	stackName         string
	normalZipKey      string
	alwaysAllowZipKey string
	architecture      string

	lambdaTimeout         time.Duration
	waiterDelay           time.Duration
	waiterMaxWait         time.Duration
	revocationMaxAttempts int
	revocationDelay       time.Duration
	revocationTimeout     time.Duration
	zipBuilder            ZipBuilderFunc
	wallNow               func() time.Time
	monotonicNow          func() time.Time
	sleep                 func(context.Context, time.Duration) error
	clients               serviceClients

	mu              sync.Mutex
	state           Lifecycle
	outputs         *StackOutputs
	vaults          []string
	subjects        map[string]*subjectBinding
	lastProbeReport *ProbeReport
}

func New(cfg aws.Config, run, account, bucket, awsDir string) (*Identity, error) {
	return NewWithOptions(cfg, run, account, bucket, awsDir)
}

func NewWithOptions(cfg aws.Config, run, account, bucket, awsDir string, opts ...Option) (*Identity, error) {
	if err := ValidateRunID(run); err != nil {
		return nil, err
	}
	if err := ValidateAccountID(account); err != nil {
		return nil, err
	}
	if err := ValidateBucket(bucket, run); err != nil {
		return nil, err
	}
	if strings.TrimSpace(awsDir) == "" || strings.ContainsRune(awsDir, 0) {
		return nil, invalidArg("awsDir must be a valid non-empty path")
	}

	o := defaultOptions()
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	if _, err := ValidateArchitecture(o.architecture); err != nil {
		return nil, err
	}
	if o.lambdaTimeout <= 0 {
		return nil, invalidArg("lambda timeout must be positive")
	}
	if o.waiterDelay < 0 || o.waiterMaxWait <= 0 {
		return nil, invalidArg("waiter delay must be non-negative and max wait positive")
	}
	if o.revocationMaxAttempts < 1 {
		return nil, invalidArg("revocation verify max attempts must be at least 1")
	}
	if o.revocationDelay < 0 {
		return nil, invalidArg("revocation verify delay must be non-negative")
	}
	if o.revocationTimeout <= 0 {
		return nil, invalidArg("revocation verify timeout must be positive")
	}

	var clients serviceClients
	if o.clients != nil {
		clients = *o.clients
	} else {
		clients = newSDKClients(cfg)
	}

	return &Identity{
		run:                   run,
		account:               account,
		bucket:                bucket,
		awsDir:                awsDir,
		region:                cfg.Region,
		stackName:             run + "-identity",
		normalZipKey:          run + "/identity/authorizer-normal.zip",
		alwaysAllowZipKey:     run + "/identity/authorizer-always-allow.zip",
		architecture:          o.architecture,
		lambdaTimeout:         o.lambdaTimeout,
		waiterDelay:           o.waiterDelay,
		waiterMaxWait:         o.waiterMaxWait,
		revocationMaxAttempts: o.revocationMaxAttempts,
		revocationDelay:       o.revocationDelay,
		revocationTimeout:     o.revocationTimeout,
		zipBuilder:            o.zipBuilder,
		wallNow:               o.wallNow,
		monotonicNow:          o.monotonicNow,
		sleep:                 o.sleep,
		clients:               clients,
		state:                 LifecycleInit,
		subjects:              make(map[string]*subjectBinding),
	}, nil
}

func newSDKClients(cfg aws.Config) serviceClients {
	return serviceClients{
		sts:     sts.NewFromConfig(cfg),
		s3:      s3.NewFromConfig(cfg),
		cfn:     cloudformation.NewFromConfig(cfg),
		cognito: cognitoidentityprovider.NewFromConfig(cfg),
		avp: verifiedpermissions.NewFromConfig(cfg, func(o *verifiedpermissions.Options) {
			o.Retryer = aws.NopRetryer{}
		}),
		lambda: lambda.NewFromConfig(cfg, func(o *lambda.Options) {
			o.Retryer = aws.NopRetryer{}
		}),
		iam: iam.NewFromConfig(cfg),
	}
}

func (i *Identity) String() string {
	i.mu.Lock()
	state := i.state
	i.mu.Unlock()
	return fmt.Sprintf("Identity(run=%q, stack_name=%q, state=%q)", i.run, i.stackName, state.String())
}

func (i *Identity) GoString() string           { return i.String() }
func (i *Identity) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte(i.String())) }

func (i *Identity) Run() string               { return i.run }
func (i *Identity) Account() string           { return i.account }
func (i *Identity) Bucket() string            { return i.bucket }
func (i *Identity) StackName() string         { return i.stackName }
func (i *Identity) NormalZipKey() string      { return i.normalZipKey }
func (i *Identity) AlwaysAllowZipKey() string { return i.alwaysAllowZipKey }
func (i *Identity) Architecture() string      { return i.architecture }

func (i *Identity) Outputs() (StackOutputs, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.outputs == nil {
		return StackOutputs{}, false
	}
	return *i.outputs, true
}

func (i *Identity) LastProbeReport() (ProbeReport, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.lastProbeReport == nil {
		return ProbeReport{}, false
	}
	return *i.lastProbeReport, true
}

func (i *Identity) verifyAccount(ctx context.Context) (string, error) {
	ident, err := i.clients.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", fmt.Errorf("STS GetCallerIdentity failed: %w", err)
	}
	accountID := aws.ToString(ident.Account)
	if !accountIDRe.MatchString(accountID) {
		return "", errors.New("STS GetCallerIdentity did not return a 12-digit AWS account ID")
	}
	if strings.HasSuffix(aws.ToString(ident.Arn), ":root") {
		return "", errors.New("STS GetCallerIdentity returned root credentials")
	}
	if accountID != i.account {
		return "", errors.New("AWS account mismatch detected before mutation")
	}
	return accountID, nil
}

func (i *Identity) buildZip(ctx context.Context, alwaysAllow bool) ([]byte, error) {
	if i.zipBuilder != nil {
		return i.zipBuilder(ctx, alwaysAllow, i.architecture)
	}
	return BuildAuthorizerZip(ctx, i.awsDir, alwaysAllow, i.architecture)
}

func (i *Identity) uploadLambdaZip(ctx context.Context, key string, payload []byte, accountID string) error {
	_, err := i.clients.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:              aws.String(i.bucket),
		Key:                 aws.String(key),
		Body:                bytes.NewReader(payload),
		ContentLength:       aws.Int64(int64(len(payload))),
		ContentType:         aws.String("application/zip"),
		Tagging:             aws.String("RunId=" + i.run),
		ExpectedBucketOwner: aws.String(accountID),
	})
	return err
}

func (i *Identity) Create(ctx context.Context, vaults []string) error {
	validatedVaults, err := ValidateVaults(vaults)
	if err != nil {
		return err
	}

	i.mu.Lock()
	if i.state == LifecycleClosed {
		i.mu.Unlock()
		return errors.New("identity has already been closed")
	}
	i.mu.Unlock()

	accountID, err := i.verifyAccount(ctx)
	if err != nil {
		return err
	}

	normalZip, err := i.buildZip(ctx, false)
	if err != nil {
		return err
	}
	alwaysAllowZip, err := i.buildZip(ctx, true)
	if err != nil {
		return err
	}
	if err := i.uploadLambdaZip(ctx, i.normalZipKey, normalZip, accountID); err != nil {
		return err
	}
	if err := i.uploadLambdaZip(ctx, i.alwaysAllowZipKey, alwaysAllowZip, accountID); err != nil {
		return err
	}

	stackOutputs, err := i.ensureStack(ctx)
	if err != nil {
		return err
	}
	if err := i.tagBoundaryPolicy(ctx, stackOutputs); err != nil {
		return err
	}
	bindings, err := i.provisionSubjectsAndPolicies(ctx, stackOutputs, validatedVaults)
	if err != nil {
		return err
	}

	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state == LifecycleClosed {
		return errors.New("identity was closed while create was in progress")
	}
	outCopy := stackOutputs
	i.outputs = &outCopy
	i.vaults = slices.Clone(validatedVaults)
	i.subjects = bindings
	i.state = LifecycleReady
	return nil
}

func (i *Identity) Close(ctx context.Context) error {
	i.mu.Lock()
	i.state = LifecycleClosed
	for _, binding := range i.subjects {
		binding.revoked = true
		binding.generation++
		binding.accessToken = secretToken{}
		binding.revocationToken = secretToken{}
	}
	i.mu.Unlock()

	accountID, err := i.verifyAccount(ctx)
	if err != nil {
		return err
	}
	if err := i.deleteStackIfPresent(ctx); err != nil {
		return err
	}

	for _, key := range []string{i.normalZipKey, i.alwaysAllowZipKey} {
		_, err := i.clients.s3.DeleteObject(ctx, &s3.DeleteObjectInput{
			Bucket:              aws.String(i.bucket),
			Key:                 aws.String(key),
			ExpectedBucketOwner: aws.String(accountID),
		})
		if err != nil && !isNotFoundS3Error(err) {
			return err
		}
	}
	return nil
}
