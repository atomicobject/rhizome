package attestation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
	"github.com/aws/smithy-go"
)

const (
	stsSessionDurationSeconds int32 = 900
	stsRefreshLeeway                = 60 * time.Second
)

// STSAPI is the minimal AWS STS interface used by VaultKey and PooledVaultKey.
// *sts.Client satisfies this interface directly.
type STSAPI interface {
	GetCallerIdentity(ctx context.Context, params *sts.GetCallerIdentityInput, optFns ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
	AssumeRole(ctx context.Context, params *sts.AssumeRoleInput, optFns ...func(*sts.Options)) (*sts.AssumeRoleOutput, error)
}

// KMSAPI is the minimal AWS KMS interface used by VaultKey and PooledVaultKey.
// *kms.Client satisfies this interface directly.
type KMSAPI interface {
	CreateKey(ctx context.Context, params *kms.CreateKeyInput, optFns ...func(*kms.Options)) (*kms.CreateKeyOutput, error)
	Encrypt(ctx context.Context, params *kms.EncryptInput, optFns ...func(*kms.Options)) (*kms.EncryptOutput, error)
	Decrypt(ctx context.Context, params *kms.DecryptInput, optFns ...func(*kms.Options)) (*kms.DecryptOutput, error)
	GenerateDataKey(ctx context.Context, params *kms.GenerateDataKeyInput, optFns ...func(*kms.Options)) (*kms.GenerateDataKeyOutput, error)
	DescribeKey(ctx context.Context, params *kms.DescribeKeyInput, optFns ...func(*kms.Options)) (*kms.DescribeKeyOutput, error)
	DisableKey(ctx context.Context, params *kms.DisableKeyInput, optFns ...func(*kms.Options)) (*kms.DisableKeyOutput, error)
	ScheduleKeyDeletion(ctx context.Context, params *kms.ScheduleKeyDeletionInput, optFns ...func(*kms.Options)) (*kms.ScheduleKeyDeletionOutput, error)
	ListKeys(ctx context.Context, params *kms.ListKeysInput, optFns ...func(*kms.Options)) (*kms.ListKeysOutput, error)
	ListResourceTags(ctx context.Context, params *kms.ListResourceTagsInput, optFns ...func(*kms.Options)) (*kms.ListResourceTagsOutput, error)
}

// AssumedKMSFactory builds a KMS client using short-lived STS assumed-role credentials.
type AssumedKMSFactory func(ctx context.Context, creds ststypes.Credentials, region string) (KMSAPI, error)

// AWSClients bundles the regional STS and KMS clients needed for key lifecycle operations.
type AWSClients struct {
	Region     string
	STS        STSAPI
	KMS        KMSAPI
	AssumedKMS AssumedKMSFactory
	Now        func() time.Time
}

// NewAWSClients constructs AWSClients from an aws.Config with an explicit region.
func NewAWSClients(cfg aws.Config, assumedFactory AssumedKMSFactory) (AWSClients, error) {
	if cfg.Region == "" {
		return AWSClients{}, errors.New("aws config must have an explicit Region")
	}
	if assumedFactory == nil {
		baseCfg := cfg.Copy()
		assumedFactory = func(_ context.Context, creds ststypes.Credentials, region string) (KMSAPI, error) {
			c := baseCfg.Copy()
			c.Region = region
			c.Credentials = credentials.NewStaticCredentialsProvider(
				aws.ToString(creds.AccessKeyId),
				aws.ToString(creds.SecretAccessKey),
				aws.ToString(creds.SessionToken),
			)
			return kms.NewFromConfig(c), nil
		}
	}
	return AWSClients{
		Region:     cfg.Region,
		STS:        sts.NewFromConfig(cfg),
		KMS:        kms.NewFromConfig(cfg),
		AssumedKMS: assumedFactory,
	}, nil
}

func validateAWSClients(c AWSClients) error {
	if c.Region == "" {
		return errors.New("clients must have an explicit Region")
	}
	if c.STS == nil {
		return errors.New("clients.STS is required")
	}
	if c.KMS == nil {
		return errors.New("clients.KMS is required")
	}
	return nil
}

func (c AWSClients) nowUTC() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

type cachedIssuerClient struct {
	expiration time.Time
	kms        KMSAPI
}

func (c cachedIssuerClient) validAt(now time.Time) bool {
	return c.kms != nil && !c.expiration.IsZero() && c.expiration.Add(-stsRefreshLeeway).After(now)
}

func assumeIssuerKMS(
	ctx context.Context,
	clients AWSClients,
	roleARN, run string,
	policy PolicyDocument,
) (cachedIssuerClient, error) {
	policyJSON, err := policy.CompactJSON()
	if err != nil {
		return cachedIssuerClient{}, fmt.Errorf("marshal issuer session policy: %w", err)
	}
	assumed, err := clients.STS.AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         aws.String(roleARN),
		RoleSessionName: aws.String(run + "-issuer"),
		DurationSeconds: aws.Int32(stsSessionDurationSeconds),
		Policy:          aws.String(policyJSON),
	})
	if err != nil {
		return cachedIssuerClient{}, err
	}
	if assumed == nil || assumed.Credentials == nil {
		return cachedIssuerClient{}, newVaultKeyError("STS AssumeRole returned empty Credentials")
	}
	creds := *assumed.Credentials

	var issuerKMS KMSAPI
	if clients.AssumedKMS != nil {
		issuerKMS, err = clients.AssumedKMS(ctx, creds, clients.Region)
		if err != nil {
			return cachedIssuerClient{}, err
		}
	} else {
		cfg := aws.Config{
			Region: clients.Region,
			Credentials: credentials.NewStaticCredentialsProvider(
				aws.ToString(creds.AccessKeyId),
				aws.ToString(creds.SecretAccessKey),
				aws.ToString(creds.SessionToken),
			),
		}
		issuerKMS = kms.NewFromConfig(cfg)
	}
	return cachedIssuerClient{
		expiration: aws.ToTime(creds.Expiration).UTC(),
		kms:        issuerKMS,
	}, nil
}

func verifySessionAccount(ctx context.Context, stsClient STSAPI, expectedAccountID, expectedPartition string) (string, string, error) {
	ident, err := stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", "", err
	}
	account := ""
	arn := ""
	if ident != nil {
		account = aws.ToString(ident.Account)
		arn = aws.ToString(ident.Arn)
	}
	if err := ValidateAccountID(account); err != nil {
		return "", "", newVaultKeyError("STS GetCallerIdentity returned invalid account")
	}
	if expectedAccountID != "" && account != expectedAccountID {
		return "", "", newVaultKeyErrorf("session account %s does not match expected account %s", account, expectedAccountID)
	}
	if expectedPartition != "" && !strings.HasPrefix(arn, "arn:"+expectedPartition+":") {
		return "", "", newVaultKeyErrorf("session partition does not match expected partition %s", expectedPartition)
	}
	return account, arn, nil
}

func apiErrorCode(err error) (string, bool) {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.ErrorCode()
		if code == "" {
			return "UnknownClientError", true
		}
		return code, true
	}
	return "", false
}

func formatTimeUTC(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func decryptForRecipient(
	ctx context.Context,
	issuerKMS KMSAPI,
	keyARN string,
	ciphertextBlob []byte,
	encCtx map[string]string,
	document []byte,
) ([]byte, error) {
	resp, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
		KeyId:             aws.String(keyARN),
		CiphertextBlob:    ciphertextBlob,
		EncryptionContext: cloneStringMap(encCtx),
		Recipient: &kmstypes.RecipientInfo{
			KeyEncryptionAlgorithm: kmstypes.KeyEncryptionMechanismRsaesOaepSha256,
			AttestationDocument:    document,
		},
	})
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, newVaultKeyError("KMS Decrypt returned empty response")
	}
	if len(resp.Plaintext) > 0 {
		return nil, newVaultKeyError("KMS Decrypt returned Plaintext despite Recipient parameter")
	}
	if resp.KeyId != nil && *resp.KeyId != keyARN {
		return nil, newVaultKeyError("KMS Decrypt returned mismatched KeyId")
	}
	if len(resp.CiphertextForRecipient) == 0 {
		return nil, newVaultKeyError("KMS Decrypt returned empty CiphertextForRecipient")
	}
	return append([]byte(nil), resp.CiphertextForRecipient...), nil
}

type negativeProbe struct {
	name string
	call func(ctx context.Context) error
}

func runNegativeProbes(ctx context.Context, probes []negativeProbe, noErrorOnFailure bool) ([]ProbeResult, error) {
	results := make([]ProbeResult, 0, len(probes))
	var failures []string
	for _, probe := range probes {
		err := probe.call(ctx)
		if err == nil {
			results = append(results, ProbeResult{
				Name:   probe.name,
				Denied: false,
				Detail: "KMS call unexpectedly succeeded",
			})
			failures = append(failures, probe.name+":UNEXPECTED_SUCCESS")
			continue
		}
		code, ok := apiErrorCode(err)
		if !ok {
			return results, err
		}
		denied := code == "AccessDeniedException"
		detail := "denied by policy as expected"
		if !denied {
			detail = "unexpected error code " + code
			failures = append(failures, probe.name+":"+code)
		}
		results = append(results, ProbeResult{
			Name:      probe.name,
			Denied:    denied,
			ErrorCode: code,
			Detail:    detail,
		})
	}
	if len(failures) > 0 && !noErrorOnFailure {
		return results, &NegativeProbeFailureError{Failures: failures, Results: results}
	}
	return results, nil
}
