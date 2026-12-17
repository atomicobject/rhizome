package attestation

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

const maxCachedRevisionSessions = 32

type PooledVaultKeyConfig struct {
	Clients           AWSClients
	Run               string
	Vault             string
	PCR0              string
	RoleARN           string
	ExtraMeasurements map[string]string
	PendingWindowDays int32
	KeyID             string
	KeyARN            string
}

// PooledVaultKey manages one stable KMS key per vault wrapping per-revision DEKs under PCR0+PCR16.
type PooledVaultKey struct {
	mu                sync.Mutex
	clients           AWSClients
	run               string
	vault             string
	pcr0              string
	pcr16             string
	measurements      map[string]string
	extraMeasurements map[string]string
	roleARN           string
	partition         string
	accountID         string
	pendingWindowDays int32

	keyID          string
	keyARN         string
	state          KeyState
	issuerSessions map[string]cachedIssuerClient
}

func NewPooledVaultKey(cfg PooledVaultKeyConfig) (*PooledVaultKey, error) {
	if err := validateAWSClients(cfg.Clients); err != nil {
		return nil, err
	}
	pendingDays := cfg.PendingWindowDays
	if pendingDays == 0 {
		pendingDays = DefaultPendingWindowDays
	}
	if pendingDays < MinPendingWindowDays || pendingDays > MaxPendingWindowDays {
		return nil, errors.New("pending_window_in_days must be between 7 and 30")
	}
	if err := ValidateRunID(cfg.Run); err != nil {
		return nil, err
	}
	if err := ValidateBindingID(cfg.Vault, "vault"); err != nil {
		return nil, err
	}
	if err := ValidatePCR0(cfg.PCR0); err != nil {
		return nil, err
	}
	pcr16, err := ExpectedPCR16(cfg.Run, cfg.Vault)
	if err != nil {
		return nil, err
	}
	measurements, err := PooledMeasurements(cfg.Run, cfg.Vault, cfg.PCR0, cfg.ExtraMeasurements)
	if err != nil {
		return nil, err
	}
	parsedRole, err := ValidateRoleARN(cfg.RoleARN)
	if err != nil {
		return nil, err
	}
	if cfg.KeyARN != "" {
		parsedKey, err := ValidateKeyARN(cfg.KeyARN)
		if err != nil {
			return nil, err
		}
		if parsedKey.Partition != parsedRole.Partition ||
			parsedKey.AccountID != parsedRole.AccountID ||
			parsedKey.Region != cfg.Clients.Region {
			return nil, errors.New("key_arn does not match session region or role_arn account")
		}
	}

	state := KeyStateNew
	if cfg.KeyARN != "" {
		state = KeyStateActive
	}
	return &PooledVaultKey{
		clients:           cfg.Clients,
		run:               cfg.Run,
		vault:             cfg.Vault,
		pcr0:              cfg.PCR0,
		pcr16:             pcr16,
		measurements:      measurements,
		extraMeasurements: cloneStringMap(cfg.ExtraMeasurements),
		roleARN:           parsedRole.ARN,
		partition:         parsedRole.Partition,
		accountID:         parsedRole.AccountID,
		pendingWindowDays: pendingDays,
		keyID:             cfg.KeyID,
		keyARN:            cfg.KeyARN,
		state:             state,
		issuerSessions:    make(map[string]cachedIssuerClient),
	}, nil
}

func (p *PooledVaultKey) Run() string                     { return p.run }
func (p *PooledVaultKey) Vault() string                   { return p.vault }
func (p *PooledVaultKey) PCR0() string                    { return p.pcr0 }
func (p *PooledVaultKey) PCR16() string                   { return p.pcr16 }
func (p *PooledVaultKey) RoleARN() string                 { return p.roleARN }
func (p *PooledVaultKey) Measurements() map[string]string { return cloneStringMap(p.measurements) }

func (p *PooledVaultKey) State() KeyState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *PooledVaultKey) KeyID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keyID
}

func (p *PooledVaultKey) KeyARN() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keyARN
}

func (p *PooledVaultKey) KeyPolicy() (PolicyDocument, error) {
	return PooledKMSKeyPolicy(PooledKeyPolicyConfig{
		AccountID:         p.accountID,
		RoleARN:           p.roleARN,
		Run:               p.run,
		Vault:             p.vault,
		PCR0:              p.pcr0,
		ExtraMeasurements: p.extraMeasurements,
		Partition:         p.partition,
	})
}

func (p *PooledVaultKey) IssuerRolePolicy(revision, keyARNOverride string) (PolicyDocument, error) {
	targetARN := keyARNOverride
	if targetARN == "" {
		targetARN = p.KeyARN()
	}
	if targetARN == "" {
		return PolicyDocument{}, newVaultKeyError("key_arn is unavailable before Create()")
	}
	return PooledIssuerRolePolicy(targetARN, p.run, p.vault, p.pcr0, revision, p.extraMeasurements)
}

func (p *PooledVaultKey) Create(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state != KeyStateNew || p.keyID != "" || p.keyARN != "" {
		return "", newVaultKeyErrorf("cannot create PooledVaultKey in state %s", p.state)
	}
	if _, _, err := verifySessionAccount(ctx, p.clients.STS, p.accountID, p.partition); err != nil {
		return "", err
	}
	policyDoc, err := p.KeyPolicy()
	if err != nil {
		return "", err
	}
	policyJSON, err := policyDoc.CompactJSON()
	if err != nil {
		return "", err
	}

	created, err := p.clients.KMS.CreateKey(ctx, &kms.CreateKeyInput{
		Description: aws.String(fmt.Sprintf("rhizome cloudproto pooled %s %s", p.run, p.vault)),
		KeyUsage:    kmstypes.KeyUsageTypeEncryptDecrypt,
		KeySpec:     kmstypes.KeySpecSymmetricDefault,
		Origin:      kmstypes.OriginTypeAwsKms,
		Policy:      aws.String(policyJSON),
		Tags: []kmstypes.Tag{
			{TagKey: aws.String("RunId"), TagValue: aws.String(p.run)},
			{TagKey: aws.String("ManagedBy"), TagValue: aws.String(ManagedByTagValue)},
			{TagKey: aws.String("VaultId"), TagValue: aws.String(p.vault)},
			{TagKey: aws.String("Mode"), TagValue: aws.String("pooled")},
		},
	})
	if err != nil {
		return "", err
	}
	if created == nil || created.KeyMetadata == nil {
		return "", newVaultKeyError("KMS CreateKey returned empty KeyMetadata")
	}

	p.keyID = aws.ToString(created.KeyMetadata.KeyId)
	p.keyARN = aws.ToString(created.KeyMetadata.Arn)
	p.state = KeyStateActive
	return p.keyARN, nil
}

func (p *PooledVaultKey) EncryptRevisionDEK(ctx context.Context, revision string, secret []byte) (WrappedRevisionDEK, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state != KeyStateActive || p.keyARN == "" {
		return WrappedRevisionDEK{}, newVaultKeyErrorf("cannot encrypt revision DEK in state %s", p.state)
	}
	if err := ValidateBindingID(revision, "revision"); err != nil {
		return WrappedRevisionDEK{}, err
	}
	if len(secret) != SecretBytes {
		return WrappedRevisionDEK{}, fmt.Errorf("secret must be exactly %d bytes", SecretBytes)
	}
	encCtx, err := EncryptionContext(p.run, p.vault, revision)
	if err != nil {
		return WrappedRevisionDEK{}, err
	}
	encrypted, err := p.clients.KMS.Encrypt(ctx, &kms.EncryptInput{
		KeyId:             aws.String(p.keyARN),
		Plaintext:         secret,
		EncryptionContext: encCtx,
	})
	if err != nil {
		return WrappedRevisionDEK{}, err
	}
	if encrypted == nil || len(encrypted.CiphertextBlob) == 0 {
		return WrappedRevisionDEK{}, newVaultKeyError("KMS Encrypt returned empty CiphertextBlob")
	}
	return WrappedRevisionDEK{
		Run:            p.run,
		Vault:          p.vault,
		Revision:       revision,
		KeyARN:         p.keyARN,
		CiphertextBlob: append([]byte(nil), encrypted.CiphertextBlob...),
	}, nil
}

func (p *PooledVaultKey) Close(ctx context.Context) (DeletionReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	clear(p.issuerSessions)
	if p.keyID == "" && p.keyARN == "" {
		p.state = KeyStateClosed
		return DeletionReport{
			Run:                 p.run,
			Vault:               p.vault,
			Status:              "not_created",
			PendingWindowInDays: p.pendingWindowDays,
		}, nil
	}
	if _, _, err := verifySessionAccount(ctx, p.clients.STS, p.accountID, p.partition); err != nil {
		return DeletionReport{}, err
	}
	report, err := disableAndScheduleKey(
		ctx,
		p.clients.KMS,
		p.keyID,
		p.keyARN,
		p.run,
		p.vault,
		"",
		p.pendingWindowDays,
	)
	if err != nil {
		return DeletionReport{}, err
	}
	p.keyID = report.KeyID
	p.keyARN = report.KeyARN
	p.state = KeyStateClosed
	return report, nil
}
