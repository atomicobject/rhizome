package attestation

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

type PooledProbeOptions struct {
	Revision           string
	WrappedDEK         *WrappedRevisionDEK
	CiphertextBlob     []byte
	ValidDocument      []byte
	WrongPCR0Document  []byte
	WrongPCR16Document []byte
	ZeroPCR16Document  []byte
	DebugDocument      []byte
	NoErrorOnFailure   bool
}

// ProbeNegativeAccess exercises negative KMS access checks against the pooled vault key policy and issuer role.
func (p *PooledVaultKey) ProbeNegativeAccess(ctx context.Context, opts PooledProbeOptions) ([]ProbeResult, error) {
	p.mu.Lock()
	if p.state != KeyStateActive || p.keyARN == "" {
		state := p.state
		p.mu.Unlock()
		return nil, newVaultKeyErrorf("cannot probe PooledVaultKey in state %s", state)
	}
	blob, err := p.resolveWrappedDEKBlobLocked(opts.Revision, opts.WrappedDEK, opts.CiphertextBlob)
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	keyARN := p.keyARN
	issuerKMS, err := p.issuerKMSLocked(ctx, opts.Revision)
	p.mu.Unlock()
	if err != nil {
		return nil, err
	}

	encCtx, err := EncryptionContext(p.run, p.vault, opts.Revision)
	if err != nil {
		return nil, err
	}
	var validRecip *kmstypes.RecipientInfo
	if len(opts.ValidDocument) > 0 {
		validRecip = &kmstypes.RecipientInfo{
			KeyEncryptionAlgorithm: kmstypes.KeyEncryptionMechanismRsaesOaepSha256,
			AttestationDocument:    opts.ValidDocument,
		}
	}
	withCtx := func(overrides map[string]string) map[string]string {
		m := cloneStringMap(encCtx)
		for k, val := range overrides {
			m[k] = val
		}
		return m
	}

	probes := []negativeProbe{
		{
			name: "admin_decrypt_without_recipient",
			call: func(ctx context.Context) error {
				_, err := p.clients.KMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob, EncryptionContext: cloneStringMap(encCtx),
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_without_recipient",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob, EncryptionContext: cloneStringMap(encCtx),
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_wrong_vault_context",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob,
					EncryptionContext: withCtx(map[string]string{"vault": p.vault + "-wrong"}),
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_wrong_revision_context",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob,
					EncryptionContext: withCtx(map[string]string{"revision": opts.Revision + "-wrong"}),
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_missing_revision_context",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob,
					EncryptionContext: map[string]string{"run": p.run, "vault": p.vault},
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_empty_revision_context",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob,
					EncryptionContext: withCtx(map[string]string{"revision": ""}),
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_extra_context_key",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob,
					EncryptionContext: withCtx(map[string]string{"extra": "unexpected"}),
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_generate_data_key_denied",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.GenerateDataKey(ctx, &kms.GenerateDataKeyInput{
					KeyId: aws.String(keyARN), KeySpec: kmstypes.DataKeySpecAes256,
					EncryptionContext: cloneStringMap(encCtx),
				})
				return err
			},
		},
	}

	if validRecip != nil {
		probes = append(probes, negativeProbe{
			name: "admin_decrypt_with_valid_recipient",
			call: func(ctx context.Context) error {
				_, err := p.clients.KMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: blob,
					EncryptionContext: cloneStringMap(encCtx), Recipient: validRecip,
				})
				return err
			},
		})
	}
	for _, item := range []struct {
		name string
		doc  []byte
	}{
		{"issuer_decrypt_wrong_pcr0_document", opts.WrongPCR0Document},
		{"issuer_decrypt_wrong_pcr16_document", opts.WrongPCR16Document},
		{"issuer_decrypt_zero_pcr16_document", opts.ZeroPCR16Document},
		{"issuer_decrypt_debug_document", opts.DebugDocument},
	} {
		if len(item.doc) > 0 {
			doc := item.doc
			probes = append(probes, negativeProbe{
				name: item.name,
				call: func(ctx context.Context) error {
					_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
						KeyId: aws.String(keyARN), CiphertextBlob: blob,
						EncryptionContext: cloneStringMap(encCtx),
						Recipient: &kmstypes.RecipientInfo{
							KeyEncryptionAlgorithm: kmstypes.KeyEncryptionMechanismRsaesOaepSha256,
							AttestationDocument:    doc,
						},
					})
					return err
				},
			})
		}
	}
	return runNegativeProbes(ctx, probes, opts.NoErrorOnFailure)
}
