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

type VaultKeyConfig struct {
	Clients           AWSClients
	Run               string
	Vault             string
	Revision          string
	Measurements      map[string]string
	RoleARN           string
	PendingWindowDays int32
	KeyID             string
	KeyARN            string
	WrappedKey        []byte
}

// VaultKey manages one ephemeral per-revision attested KMS key and its wrapped vault secret.
type VaultKey struct {
	mu                sync.Mutex
	clients           AWSClients
	run               string
	vault             string
	revision          string
	measurements      map[string]string
	roleARN           string
	partition         string
	accountID         string
	pendingWindowDays int32
	encCtx            map[string]string

	keyID      string
	keyARN     string
	wrappedKey []byte
	state      KeyState
	issuer     cachedIssuerClient
}

func NewVaultKey(cfg VaultKeyConfig) (*VaultKey, error) {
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
	encCtx, err := EncryptionContext(cfg.Run, cfg.Vault, cfg.Revision)
	if err != nil {
		return nil, err
	}
	measurements, err := ValidateMeasurements(cfg.Measurements)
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
	if cfg.WrappedKey != nil && len(cfg.WrappedKey) == 0 {
		return nil, errors.New("wrapped_key must be non-empty bytes")
	}

	state := KeyStateNew
	if cfg.KeyARN != "" && len(cfg.WrappedKey) > 0 {
		state = KeyStateActive
	}
	return &VaultKey{
		clients:           cfg.Clients,
		run:               cfg.Run,
		vault:             cfg.Vault,
		revision:          cfg.Revision,
		measurements:      measurements,
		roleARN:           parsedRole.ARN,
		partition:         parsedRole.Partition,
		accountID:         parsedRole.AccountID,
		pendingWindowDays: pendingDays,
		encCtx:            encCtx,
		keyID:             cfg.KeyID,
		keyARN:            cfg.KeyARN,
		wrappedKey:        append([]byte(nil), cfg.WrappedKey...),
		state:             state,
	}, nil
}

func (v *VaultKey) Run() string                          { return v.run }
func (v *VaultKey) Vault() string                        { return v.vault }
func (v *VaultKey) Revision() string                     { return v.revision }
func (v *VaultKey) RoleARN() string                      { return v.roleARN }
func (v *VaultKey) Measurements() map[string]string      { return cloneStringMap(v.measurements) }
func (v *VaultKey) EncryptionContext() map[string]string { return cloneStringMap(v.encCtx) }

func (v *VaultKey) State() KeyState {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state
}

func (v *VaultKey) KeyID() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.keyID
}

func (v *VaultKey) KeyARN() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.keyARN
}

func (v *VaultKey) WrappedKey() []byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.wrappedKey == nil {
		return nil
	}
	return append([]byte(nil), v.wrappedKey...)
}

func (v *VaultKey) KeyPolicy() (PolicyDocument, error) {
	return KMSKeyPolicy(KeyPolicyConfig{
		AccountID:    v.accountID,
		RoleARN:      v.roleARN,
		Run:          v.run,
		Vault:        v.vault,
		Revision:     v.revision,
		Measurements: v.measurements,
		Partition:    v.partition,
	})
}

func (v *VaultKey) IssuerRolePolicy(keyARNOverride string) (PolicyDocument, error) {
	targetARN := keyARNOverride
	if targetARN == "" {
		targetARN = v.KeyARN()
	}
	if targetARN == "" {
		return PolicyDocument{}, newVaultKeyError("key_arn is unavailable before Create()")
	}
	return IssuerRolePolicy(targetARN, v.run, v.vault, v.revision, v.measurements)
}

func (v *VaultKey) Create(ctx context.Context, secret []byte) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.state != KeyStateNew || v.keyID != "" || v.keyARN != "" {
		return nil, newVaultKeyErrorf("cannot create VaultKey in state %s", v.state)
	}
	if len(secret) != SecretBytes {
		return nil, fmt.Errorf("secret must be exactly %d bytes", SecretBytes)
	}
	if _, _, err := verifySessionAccount(ctx, v.clients.STS, v.accountID, v.partition); err != nil {
		return nil, err
	}
	policyDoc, err := v.KeyPolicy()
	if err != nil {
		return nil, err
	}
	policyJSON, err := policyDoc.CompactJSON()
	if err != nil {
		return nil, err
	}

	created, err := v.clients.KMS.CreateKey(ctx, &kms.CreateKeyInput{
		Description: aws.String(fmt.Sprintf("rhizome cloudproto %s %s %s", v.run, v.vault, v.revision)),
		KeyUsage:    kmstypes.KeyUsageTypeEncryptDecrypt,
		KeySpec:     kmstypes.KeySpecSymmetricDefault,
		Origin:      kmstypes.OriginTypeAwsKms,
		Policy:      aws.String(policyJSON),
		Tags: []kmstypes.Tag{
			{TagKey: aws.String("RunId"), TagValue: aws.String(v.run)},
			{TagKey: aws.String("ManagedBy"), TagValue: aws.String(ManagedByTagValue)},
			{TagKey: aws.String("VaultId"), TagValue: aws.String(v.vault)},
			{TagKey: aws.String("RevisionId"), TagValue: aws.String(v.revision)},
		},
	})
	if err != nil {
		return nil, err
	}
	if created == nil || created.KeyMetadata == nil {
		return nil, newVaultKeyError("KMS CreateKey returned empty KeyMetadata")
	}

	// Record key identifiers before Encrypt so Close() cleans up if Encrypt fails.
	v.keyID = aws.ToString(created.KeyMetadata.KeyId)
	v.keyARN = aws.ToString(created.KeyMetadata.Arn)

	encrypted, err := v.clients.KMS.Encrypt(ctx, &kms.EncryptInput{
		KeyId:             aws.String(v.keyARN),
		Plaintext:         secret,
		EncryptionContext: cloneStringMap(v.encCtx),
	})
	if err != nil {
		return nil, err
	}
	if encrypted == nil || len(encrypted.CiphertextBlob) == 0 {
		return nil, newVaultKeyError("KMS Encrypt returned empty CiphertextBlob")
	}

	v.wrappedKey = append([]byte(nil), encrypted.CiphertextBlob...)
	v.state = KeyStateActive
	return append([]byte(nil), v.wrappedKey...), nil
}

func (v *VaultKey) issuerKMSLocked(ctx context.Context) (KMSAPI, error) {
	if v.issuer.validAt(v.clients.nowUTC()) {
		return v.issuer.kms, nil
	}
	policyDoc, err := IssuerRolePolicy(v.keyARN, v.run, v.vault, v.revision, v.measurements)
	if err != nil {
		return nil, err
	}
	cached, err := assumeIssuerKMS(ctx, v.clients, v.roleARN, v.run, policyDoc)
	if err != nil {
		return nil, err
	}
	v.issuer = cached
	return cached.kms, nil
}

// Wrap returns a KMS CMS CiphertextForRecipient envelope for either the vault secret (secret == nil)
// or a 32-byte ephemeral session secret.
func (v *VaultKey) Wrap(ctx context.Context, document, secret []byte) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.state != KeyStateActive || v.keyARN == "" || len(v.wrappedKey) == 0 {
		return nil, newVaultKeyErrorf("cannot wrap VaultKey in state %s", v.state)
	}
	if len(document) == 0 || len(document) > MaxDocumentBytes {
		return nil, errors.New("document must be non-empty bytes within size limit")
	}
	if secret != nil && len(secret) != SecretBytes {
		return nil, fmt.Errorf("secret must be nil or exactly %d bytes", SecretBytes)
	}

	issuerKMS, err := v.issuerKMSLocked(ctx)
	if err != nil {
		return nil, err
	}
	ciphertextBlob := v.wrappedKey
	if secret != nil {
		enc, err := issuerKMS.Encrypt(ctx, &kms.EncryptInput{
			KeyId:             aws.String(v.keyARN),
			Plaintext:         secret,
			EncryptionContext: cloneStringMap(v.encCtx),
		})
		if err != nil {
			return nil, err
		}
		if enc == nil || len(enc.CiphertextBlob) == 0 {
			return nil, newVaultKeyError("KMS Encrypt returned empty CiphertextBlob for session secret")
		}
		ciphertextBlob = enc.CiphertextBlob
	}
	return decryptForRecipient(ctx, issuerKMS, v.keyARN, ciphertextBlob, v.encCtx, document)
}

func (v *VaultKey) Close(ctx context.Context) (DeletionReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.issuer = cachedIssuerClient{}
	if v.keyID == "" && v.keyARN == "" {
		v.state = KeyStateClosed
		return DeletionReport{
			Run:                 v.run,
			Vault:               v.vault,
			Revision:            v.revision,
			Status:              "not_created",
			PendingWindowInDays: v.pendingWindowDays,
		}, nil
	}
	if _, _, err := verifySessionAccount(ctx, v.clients.STS, v.accountID, v.partition); err != nil {
		return DeletionReport{}, err
	}
	report, err := disableAndScheduleKey(
		ctx,
		v.clients.KMS,
		v.keyID,
		v.keyARN,
		v.run,
		v.vault,
		v.revision,
		v.pendingWindowDays,
	)
	if err != nil {
		return DeletionReport{}, err
	}
	v.keyID = report.KeyID
	v.keyARN = report.KeyARN
	clear(v.wrappedKey)
	v.wrappedKey = nil
	v.state = KeyStateClosed
	return report, nil
}
