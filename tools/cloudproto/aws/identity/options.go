package identity

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
)

type subjectBinding struct {
	subject              string
	username             string
	userPoolID           string
	cognitoSub           string
	principalID          string
	accessToken          secretToken
	allowedVaults        []string
	policyIDs            []string
	forbidPolicyID       string
	revoked              bool
	generation           uint64
	revocationToken      secretToken
	remoteDenialVerified bool
	revokeMu             sync.Mutex
}

// Custom formatting prevents Go's reflect-based %v/%+v/%#v printer from
// reading unexported secretToken fields directly.
func (b *subjectBinding) redactedSummary() string {
	if b == nil {
		return "<nil>"
	}
	return fmt.Sprintf(
		"subjectBinding(subject=%q, principal=%q, revoked=%t, generation=%d)",
		b.subject, b.principalID, b.revoked, b.generation,
	)
}

func (b *subjectBinding) String() string             { return b.redactedSummary() }
func (b *subjectBinding) GoString() string           { return b.redactedSummary() }
func (b *subjectBinding) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte(b.redactedSummary())) }

type authSnapshot struct {
	subject          string
	username         string
	userPoolID       string
	userPoolClientID string
	cognitoSub       string
	principalID      string
	accessToken      secretToken
	generation       uint64
	policyStoreID    string
	expectedRegion   string
	functionName     string
}

func (a authSnapshot) redactedSummary() string {
	return fmt.Sprintf(
		"authSnapshot(subject=%q, principal=%q, generation=%d, function=%q)",
		a.subject, a.principalID, a.generation, a.functionName,
	)
}

func (a authSnapshot) String() string             { return a.redactedSummary() }
func (a authSnapshot) GoString() string           { return a.redactedSummary() }
func (a authSnapshot) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte(a.redactedSummary())) }

type ZipBuilderFunc func(ctx context.Context, alwaysAllow bool, architecture string) ([]byte, error)

type Option func(*options)

type options struct {
	architecture          string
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
	clients               *serviceClients
}

func defaultOptions() options {
	return options{
		architecture:          DefaultArchitecture,
		lambdaTimeout:         DefaultLambdaTimeout,
		waiterDelay:           DefaultWaiterDelay,
		waiterMaxWait:         DefaultWaiterMaxWait,
		revocationMaxAttempts: DefaultRevocationVerifyMaxAttempts,
		revocationDelay:       DefaultRevocationVerifyDelay,
		revocationTimeout:     DefaultRevocationVerifyTimeout,
		wallNow:               time.Now,
		monotonicNow:          time.Now,
		sleep:                 sleepContext,
	}
}

func WithArchitecture(arch string) Option {
	return func(o *options) { o.architecture = arch }
}

func WithLambdaTimeout(d time.Duration) Option {
	return func(o *options) { o.lambdaTimeout = d }
}

func WithWaiterConfig(delay, maxWait time.Duration) Option {
	return func(o *options) {
		o.waiterDelay = delay
		o.waiterMaxWait = maxWait
	}
}

func WithRevocationVerifyConfig(maxAttempts int, delay, timeout time.Duration) Option {
	return func(o *options) {
		o.revocationMaxAttempts = maxAttempts
		o.revocationDelay = delay
		o.revocationTimeout = timeout
	}
}

func WithAuthorizerZipBuilder(fn ZipBuilderFunc) Option {
	return func(o *options) { o.zipBuilder = fn }
}

func WithClocks(wallNow, monotonicNow func() time.Time, sleep func(context.Context, time.Duration) error) Option {
	return func(o *options) {
		if wallNow != nil {
			o.wallNow = wallNow
		}
		if monotonicNow != nil {
			o.monotonicNow = monotonicNow
		}
		if sleep != nil {
			o.sleep = sleep
		}
	}
}

func withClients(c serviceClients) Option {
	return func(o *options) { o.clients = &c }
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type stsAPI interface {
	GetCallerIdentity(ctx context.Context, params *sts.GetCallerIdentityInput, optFns ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}

type s3API interface {
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
}

type cfnAPI interface {
	cloudformation.DescribeStacksAPIClient
	DescribeStackEvents(ctx context.Context, params *cloudformation.DescribeStackEventsInput, optFns ...func(*cloudformation.Options)) (*cloudformation.DescribeStackEventsOutput, error)
	CreateStack(ctx context.Context, params *cloudformation.CreateStackInput, optFns ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error)
	UpdateStack(ctx context.Context, params *cloudformation.UpdateStackInput, optFns ...func(*cloudformation.Options)) (*cloudformation.UpdateStackOutput, error)
	DeleteStack(ctx context.Context, params *cloudformation.DeleteStackInput, optFns ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error)
}

type cognitoAPI interface {
	AdminCreateUser(ctx context.Context, params *cognitoidentityprovider.AdminCreateUserInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminCreateUserOutput, error)
	AdminEnableUser(ctx context.Context, params *cognitoidentityprovider.AdminEnableUserInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminEnableUserOutput, error)
	AdminGetUser(ctx context.Context, params *cognitoidentityprovider.AdminGetUserInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminGetUserOutput, error)
	AdminSetUserPassword(ctx context.Context, params *cognitoidentityprovider.AdminSetUserPasswordInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminSetUserPasswordOutput, error)
	AdminInitiateAuth(ctx context.Context, params *cognitoidentityprovider.AdminInitiateAuthInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminInitiateAuthOutput, error)
	AdminDisableUser(ctx context.Context, params *cognitoidentityprovider.AdminDisableUserInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminDisableUserOutput, error)
	AdminUserGlobalSignOut(ctx context.Context, params *cognitoidentityprovider.AdminUserGlobalSignOutInput, optFns ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminUserGlobalSignOutOutput, error)
}

type avpAPI interface {
	ListPolicies(ctx context.Context, params *verifiedpermissions.ListPoliciesInput, optFns ...func(*verifiedpermissions.Options)) (*verifiedpermissions.ListPoliciesOutput, error)
	CreatePolicy(ctx context.Context, params *verifiedpermissions.CreatePolicyInput, optFns ...func(*verifiedpermissions.Options)) (*verifiedpermissions.CreatePolicyOutput, error)
	DeletePolicy(ctx context.Context, params *verifiedpermissions.DeletePolicyInput, optFns ...func(*verifiedpermissions.Options)) (*verifiedpermissions.DeletePolicyOutput, error)
	IsAuthorizedWithToken(ctx context.Context, params *verifiedpermissions.IsAuthorizedWithTokenInput, optFns ...func(*verifiedpermissions.Options)) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error)
}

type lambdaAPI interface {
	Invoke(ctx context.Context, params *lambda.InvokeInput, optFns ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

type iamAPI interface {
	TagPolicy(ctx context.Context, params *iam.TagPolicyInput, optFns ...func(*iam.Options)) (*iam.TagPolicyOutput, error)
	GetRole(ctx context.Context, params *iam.GetRoleInput, optFns ...func(*iam.Options)) (*iam.GetRoleOutput, error)
	SimulatePrincipalPolicy(ctx context.Context, params *iam.SimulatePrincipalPolicyInput, optFns ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error)
}

type serviceClients struct {
	sts     stsAPI
	s3      s3API
	cfn     cfnAPI
	cognito cognitoAPI
	avp     avpAPI
	lambda  lambdaAPI
	iam     iamAPI
}
