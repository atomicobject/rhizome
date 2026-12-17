package attestation

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
)

type VerifyWrapRevisionRequest struct {
	Nonce          []byte
	Document       []byte
	PublicKey      []byte
	Revision       string
	WrappedDEK     *WrappedRevisionDEK
	CiphertextBlob []byte
	Verify         *VerifyOptions
}

type VerifyWrapSessionRequest struct {
	Nonce     []byte
	Document  []byte
	PublicKey []byte
	Revision  string
	Secret    []byte
	Verify    *VerifyOptions
}

func (p *PooledVaultKey) issuerKMSLocked(ctx context.Context, revision string) (KMSAPI, error) {
	if err := ValidateBindingID(revision, "revision"); err != nil {
		return nil, err
	}
	if cached, ok := p.issuerSessions[revision]; ok && cached.validAt(p.clients.nowUTC()) {
		return cached.kms, nil
	}
	policyDoc, err := PooledIssuerRolePolicy(p.keyARN, p.run, p.vault, p.pcr0, revision, p.extraMeasurements)
	if err != nil {
		return nil, err
	}
	cached, err := assumeIssuerKMS(ctx, p.clients, p.roleARN, p.run, policyDoc)
	if err != nil {
		return nil, err
	}
	if len(p.issuerSessions) >= maxCachedRevisionSessions {
		clear(p.issuerSessions)
	}
	p.issuerSessions[revision] = cached
	return cached.kms, nil
}

func (p *PooledVaultKey) resolveWrappedDEKBlobLocked(revision string, wrapped *WrappedRevisionDEK, rawBlob []byte) ([]byte, error) {
	if err := ValidateBindingID(revision, "revision"); err != nil {
		return nil, err
	}
	var blob []byte
	if wrapped != nil {
		if wrapped.Run != p.run {
			return nil, newVaultKeyError("wrapped DEK run does not match PooledVaultKey")
		}
		if wrapped.Vault != p.vault {
			return nil, newVaultKeyError("wrapped DEK vault does not match PooledVaultKey")
		}
		if wrapped.Revision != revision {
			return nil, newVaultKeyError("wrapped DEK revision does not match requested revision")
		}
		if wrapped.KeyARN != p.keyARN {
			return nil, newVaultKeyError("wrapped DEK key_arn does not match PooledVaultKey")
		}
		blob = wrapped.CiphertextBlob
	} else {
		blob = rawBlob
	}
	if len(blob) == 0 {
		return nil, errors.New("wrapped_dek must be non-empty bytes or WrappedRevisionDEK")
	}
	return blob, nil
}

func (p *PooledVaultKey) WrapRevisionDEK(ctx context.Context, revision string, wrapped WrappedRevisionDEK, document []byte) ([]byte, error) {
	return p.wrapRevisionDEKInternal(ctx, revision, &wrapped, nil, document)
}

func (p *PooledVaultKey) WrapRevisionDEKBlob(ctx context.Context, revision string, ciphertextBlob, document []byte) ([]byte, error) {
	return p.wrapRevisionDEKInternal(ctx, revision, nil, ciphertextBlob, document)
}

func (p *PooledVaultKey) wrapRevisionDEKInternal(
	ctx context.Context,
	revision string,
	wrapped *WrappedRevisionDEK,
	rawBlob []byte,
	document []byte,
) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state != KeyStateActive || p.keyARN == "" {
		return nil, newVaultKeyErrorf("cannot wrap revision DEK in state %s", p.state)
	}
	if len(document) == 0 || len(document) > MaxDocumentBytes {
		return nil, errors.New("document must be non-empty bytes within size limit")
	}
	blob, err := p.resolveWrappedDEKBlobLocked(revision, wrapped, rawBlob)
	if err != nil {
		return nil, err
	}
	encCtx, err := EncryptionContext(p.run, p.vault, revision)
	if err != nil {
		return nil, err
	}
	issuerKMS, err := p.issuerKMSLocked(ctx, revision)
	if err != nil {
		return nil, err
	}
	return decryptForRecipient(ctx, issuerKMS, p.keyARN, blob, encCtx, document)
}

func (p *PooledVaultKey) WrapSessionSecret(ctx context.Context, revision string, secret, document []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state != KeyStateActive || p.keyARN == "" {
		return nil, newVaultKeyErrorf("cannot wrap session secret in state %s", p.state)
	}
	if err := ValidateBindingID(revision, "revision"); err != nil {
		return nil, err
	}
	if len(secret) != SecretBytes {
		return nil, fmt.Errorf("secret must be exactly %d bytes", SecretBytes)
	}
	if len(document) == 0 || len(document) > MaxDocumentBytes {
		return nil, errors.New("document must be non-empty bytes within size limit")
	}
	encCtx, err := EncryptionContext(p.run, p.vault, revision)
	if err != nil {
		return nil, err
	}
	issuerKMS, err := p.issuerKMSLocked(ctx, revision)
	if err != nil {
		return nil, err
	}
	enc, err := issuerKMS.Encrypt(ctx, &kms.EncryptInput{
		KeyId:             aws.String(p.keyARN),
		Plaintext:         secret,
		EncryptionContext: encCtx,
	})
	if err != nil {
		return nil, err
	}
	if enc == nil || len(enc.CiphertextBlob) == 0 {
		return nil, newVaultKeyError("KMS Encrypt returned empty CiphertextBlob for session secret")
	}
	return decryptForRecipient(ctx, issuerKMS, p.keyARN, enc.CiphertextBlob, encCtx, document)
}

func (p *PooledVaultKey) VerifyAndWrapRevisionDEK(ctx context.Context, req VerifyWrapRevisionRequest) ([]byte, error) {
	if _, err := VerifyPooled(req.Nonce, req.Document, req.PublicKey, p.run, p.vault, p.pcr0, p.extraMeasurements, req.Verify); err != nil {
		return nil, err
	}
	return p.wrapRevisionDEKInternal(ctx, req.Revision, req.WrappedDEK, req.CiphertextBlob, req.Document)
}

func (p *PooledVaultKey) VerifyAndWrapSessionSecret(ctx context.Context, req VerifyWrapSessionRequest) ([]byte, error) {
	if _, err := VerifyPooled(req.Nonce, req.Document, req.PublicKey, p.run, p.vault, p.pcr0, p.extraMeasurements, req.Verify); err != nil {
		return nil, err
	}
	return p.WrapSessionSecret(ctx, req.Revision, req.Secret, req.Document)
}
