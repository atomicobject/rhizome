package attestation

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

type ProbeOptions struct {
	ValidDocument            []byte
	WrongMeasurementDocument []byte
	DebugDocument            []byte
	NoErrorOnFailure         bool
}

// ProbeNegativeAccess exercises negative KMS access checks against the active key policy and issuer role.
func (v *VaultKey) ProbeNegativeAccess(ctx context.Context, opts ProbeOptions) ([]ProbeResult, error) {
	v.mu.Lock()
	if v.state != KeyStateActive || v.keyARN == "" || len(v.wrappedKey) == 0 {
		state := v.state
		v.mu.Unlock()
		return nil, newVaultKeyErrorf("cannot probe VaultKey in state %s", state)
	}
	keyARN := v.keyARN
	wrappedKey := append([]byte(nil), v.wrappedKey...)
	issuerKMS, err := v.issuerKMSLocked(ctx)
	v.mu.Unlock()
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
		m := cloneStringMap(v.encCtx)
		for k, val := range overrides {
			m[k] = val
		}
		return m
	}

	probes := []negativeProbe{
		{
			name: "admin_decrypt_without_recipient",
			call: func(ctx context.Context) error {
				_, err := v.clients.KMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey, EncryptionContext: cloneStringMap(v.encCtx),
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_without_recipient",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey, EncryptionContext: cloneStringMap(v.encCtx),
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_wrong_vault_context",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey,
					EncryptionContext: withCtx(map[string]string{"vault": v.vault + "-wrong"}),
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_wrong_revision_context",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey,
					EncryptionContext: withCtx(map[string]string{"revision": v.revision + "-wrong"}),
					Recipient:         validRecip,
				})
				return err
			},
		},
		{
			name: "issuer_decrypt_extra_context_key",
			call: func(ctx context.Context) error {
				_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey,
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
					EncryptionContext: cloneStringMap(v.encCtx),
				})
				return err
			},
		},
	}

	if validRecip != nil {
		probes = append(probes, negativeProbe{
			name: "admin_decrypt_with_valid_recipient",
			call: func(ctx context.Context) error {
				_, err := v.clients.KMS.Decrypt(ctx, &kms.DecryptInput{
					KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey,
					EncryptionContext: cloneStringMap(v.encCtx), Recipient: validRecip,
				})
				return err
			},
		})
	}
	for _, item := range []struct {
		name string
		doc  []byte
	}{
		{"issuer_decrypt_wrong_measurement_document", opts.WrongMeasurementDocument},
		{"issuer_decrypt_debug_document", opts.DebugDocument},
	} {
		if len(item.doc) > 0 {
			doc := item.doc
			probes = append(probes, negativeProbe{
				name: item.name,
				call: func(ctx context.Context) error {
					_, err := issuerKMS.Decrypt(ctx, &kms.DecryptInput{
						KeyId: aws.String(keyARN), CiphertextBlob: wrappedKey,
						EncryptionContext: cloneStringMap(v.encCtx),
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
