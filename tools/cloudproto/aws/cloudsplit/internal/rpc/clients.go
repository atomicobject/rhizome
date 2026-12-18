// Package rpc implements internal VPC HTTP clients between cloudpolicy,
// cloudrouter, and cloudpublisher, plus S3 ciphertext and AWS KMS adapters.
package rpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// RouterClient calls cloudrouter's internal VPC endpoints and E2E relay paths.
type RouterClient struct {
	BaseURL            string
	Secret             string
	Origin             string
	OriginVerifySecret string
	HTTP               *http.Client
}

func (c *RouterClient) EnsureVault(ctx context.Context, vault string) (wire.ActiveAssignment, error) {
	var resp wire.EnsureVaultResponse
	if err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/router/ensure", c.Secret, wire.EnsureVaultRequest{Vault: vault}, &resp); err != nil {
		return wire.ActiveAssignment{}, err
	}
	return resp.Assignment, nil
}

func (c *RouterClient) SignModelTurn(ctx context.Context, req wire.SignModelTurnRequest) ([]byte, error) {
	var resp wire.SignModelTurnResponse
	if err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/router/sign-model-turn", c.Secret, req, &resp); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.Signature)
}

func (c *RouterClient) E2EPost(ctx context.Context, path string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(c.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Origin != "" {
		host := strings.TrimPrefix(c.Origin, "https://")
		req.Host = host
		req.Header.Set("Origin", c.Origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("CloudFront-Forwarded-Proto", "https")
	}
	if c.OriginVerifySecret != "" {
		req.Header.Set(wire.HeaderOriginVerify, c.OriginVerifySecret)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden {
			return hosted.ErrDenied
		}
		if resp.StatusCode == http.StatusConflict {
			return hosted.ErrStale
		}
		return fmt.Errorf("router E2E %s failed with status %d", path, resp.StatusCode)
	}
	return wire.DecodeStrictJSON(resp.Body, wire.MaxInternalBodyBytes, out)
}

func (c *RouterClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// IssuerClient calls cloudpublisher's internal /internal/issuer/* RPCs.
// It implements both readerclient.TranscriptSigner and router.KeyIssuerRPC.
type IssuerClient struct {
	BaseURL string
	Secret  string
	HTTP    *http.Client
}

func (c *IssuerClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *IssuerClient) SignAssign(ctx context.Context, p readerwire.AssignParamsV2) ([]byte, error) {
	var resp wire.SignatureResponse
	err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/issuer/sign-assign", c.Secret, wire.SignAssignRequest{
		Run:                 p.Run,
		Vault:               p.Vault,
		Revision:            p.Revision,
		Lease:               p.Lease,
		Generation:          p.Generation,
		SessionID:           p.SessionID,
		RecipientKeyHash:    base64.StdEncoding.EncodeToString(p.RecipientKeyHash[:]),
		AssignmentChallenge: base64.StdEncoding.EncodeToString(p.AssignmentChallenge[:]),
		AttestNonce:         base64.StdEncoding.EncodeToString(p.AttestNonce[:]),
	}, &resp)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.Signature)
}

func (c *IssuerClient) SignChallenge(ctx context.Context, p readerwire.ChallengeParamsV2) ([]byte, error) {
	var resp wire.SignatureResponse
	err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/issuer/sign-challenge", c.Secret, wire.SignChallengeRequest{
		Run:                   p.Run,
		Vault:                 p.Vault,
		Revision:              p.Revision,
		Lease:                 p.Lease,
		Generation:            p.Generation,
		SessionID:             p.SessionID,
		RecipientKeyHash:      base64.StdEncoding.EncodeToString(p.RecipientKeyHash[:]),
		AssignmentChallenge:   base64.StdEncoding.EncodeToString(p.AssignmentChallenge[:]),
		AttestNonce:           base64.StdEncoding.EncodeToString(p.AttestNonce[:]),
		ChallengeEnvelopeHash: base64.StdEncoding.EncodeToString(p.ChallengeEnvelopeHash[:]),
	}, &resp)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.Signature)
}

func (c *IssuerClient) VerifyAndAttest(ctx context.Context, p readerclient.RemoteAttestParams) error {
	var resp map[string]bool
	return postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/issuer/attest", c.Secret, wire.AttestRequest{
		Run:                p.SessionBinding.Run,
		Vault:              p.SessionBinding.Vault,
		Revision:           p.SessionBinding.Revision,
		Lease:              p.SessionBinding.Lease,
		Generation:         p.SessionBinding.Generation,
		SessionID:          p.SessionBinding.SessionID,
		Document:           base64.StdEncoding.EncodeToString(p.Document),
		PublicKey:          base64.StdEncoding.EncodeToString(p.PublicKey),
		ModelPublicKey:     base64.StdEncoding.EncodeToString(p.ModelPublicKey),
		E2EPublicKey:       base64.StdEncoding.EncodeToString(p.E2EPublicKey),
		BundleDigest:       p.BundleDigest,
		E2EAttestSignature: base64.StdEncoding.EncodeToString(p.E2EAttestSignature),
	}, &resp)
}

func (c *IssuerClient) SignOpen(ctx context.Context, p readerwire.OpenParamsV2, _ readerclient.AttestedIdentity) ([]byte, error) {
	var resp wire.SignatureResponse
	err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/issuer/sign-open", c.Secret, wire.SignOpenRequest{
		Run:                   p.Run,
		Vault:                 p.Vault,
		Revision:              p.Revision,
		Lease:                 p.Lease,
		Generation:            p.Generation,
		SessionID:             p.SessionID,
		RecipientKeyHash:      base64.StdEncoding.EncodeToString(p.RecipientKeyHash[:]),
		AssignmentChallenge:   base64.StdEncoding.EncodeToString(p.AssignmentChallenge[:]),
		ChallengeEnvelopeHash: base64.StdEncoding.EncodeToString(p.ChallengeEnvelopeHash[:]),
		VaultKeyEnvelopeHash:  base64.StdEncoding.EncodeToString(p.VaultKeyEnvelopeHash[:]),
		CiphertextHash:        base64.StdEncoding.EncodeToString(p.CiphertextHash[:]),
		CiphertextLen:         p.CiphertextLen,
		HandshakeNonce:        base64.StdEncoding.EncodeToString(p.HandshakeNonce[:]),
	}, &resp)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.Signature)
}

func (c *IssuerClient) SignModelTurnGrant(ctx context.Context, p readerwire.GrantParamsV2) ([]byte, error) {
	var resp wire.SignatureResponse
	err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/issuer/sign-model-turn", c.Secret, wire.SignModelTurnGrantRequest{
		Run:              p.Run,
		Vault:            p.Vault,
		Revision:         p.Revision,
		Lease:            p.Lease,
		Generation:       p.Generation,
		SessionID:        p.SessionID,
		RecipientKeyHash: base64.StdEncoding.EncodeToString(p.RecipientKeyHash[:]),
		Subject:          p.Subject,
		Operation:        p.Operation,
		Seq:              p.Seq,
		RequestDigest:    base64.StdEncoding.EncodeToString(p.RequestDigest[:]),
		SessionNonce:     base64.StdEncoding.EncodeToString(p.SessionNonce[:]),
		RequestNonce:     base64.StdEncoding.EncodeToString(p.RequestNonce[:]),
		IssuedAtMS:       p.IssuedAtMS,
		ExpiresAtMS:      p.ExpiresAtMS,
	}, &resp)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.Signature)
}

func (c *IssuerClient) Attest(_ context.Context, _, _ string, _, _, _ []byte) error {
	// Attestation is verified by cloudpublisher during VerifyAndAttest with
	// issuer-computed transcripts and E2E identity commitments.
	return hosted.ErrDenied
}

func (c *IssuerClient) Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error) {
	req := wire.WrapRequest{
		Vault:    vault,
		Revision: revision,
		Document: base64.StdEncoding.EncodeToString(document),
	}
	if len(secret) > 0 {
		req.Secret = base64.StdEncoding.EncodeToString(secret)
	}
	var resp wire.WrapResponse
	if err := postJSON(ctx, c.httpClient(), c.BaseURL+"/internal/issuer/wrap", c.Secret, req, &resp); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.Envelope)
}

func postJSON(ctx context.Context, client *http.Client, endpoint, secret string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/"), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set(wire.HeaderInternalAuth, secret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden {
			return hosted.ErrDenied
		}
		return fmt.Errorf("internal RPC %s failed with status %d", endpoint, resp.StatusCode)
	}
	return wire.DecodeStrictJSON(resp.Body, wire.MaxInternalBodyBytes, out)
}

// S3ObjectStore reads and writes encrypted snapshot blobs in S3.
type S3ObjectStore struct {
	Client *s3.Client
	Bucket string
}

func (s *S3ObjectStore) PutCiphertext(ctx context.Context, s3Key string, ciphertext []byte) error {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s3Key),
		Body:   bytes.NewReader(ciphertext),
	})
	return err
}

func (s *S3ObjectStore) GetCiphertext(ctx context.Context, s3Key string) ([]byte, error) {
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s3Key),
	})
	if err != nil {
		return nil, err
	}
	defer out.Body.Close()
	return io.ReadAll(io.LimitReader(out.Body, 256<<20))
}

// KMSEnvelopeAuthority wraps per-vault AWS KMS PooledVaultKeys for cloudpublisher
// and persists KMS-wrapped revision DEK ciphertexts (never plaintext DEKs) to
// stateFile so restarts restore active revision issuers automatically.
type KMSEnvelopeAuthority struct {
	keys      map[string]*attestation.PooledVaultKey
	registry  *attestation.RecipientRegistry
	stateFile string

	mu      sync.Mutex
	issuers map[string]*attestation.PooledRevisionIssuer // vault+"|"+revision
	wrapped map[string]attestation.WrappedRevisionDEK    // vault+"|"+revision -> KMS ciphertext blob
}

func NewKMSEnvelopeAuthority(clients attestation.AWSClients, run, pcr0, issuerRoleARN string, vaultKeys map[string]string, stateFile string) (*KMSEnvelopeAuthority, error) {
	keys := make(map[string]*attestation.PooledVaultKey, len(vaultKeys))
	for vault, arn := range vaultKeys {
		k, err := attestation.NewPooledVaultKey(attestation.PooledVaultKeyConfig{
			Clients: clients,
			Run:     run,
			Vault:   vault,
			PCR0:    pcr0,
			RoleARN: issuerRoleARN,
			KeyARN:  arn,
		})
		if err != nil {
			return nil, err
		}
		keys[vault] = k
	}
	auth := &KMSEnvelopeAuthority{
		keys:      keys,
		registry:  attestation.NewRecipientRegistry(),
		stateFile: stateFile,
		issuers:   make(map[string]*attestation.PooledRevisionIssuer),
		wrapped:   make(map[string]attestation.WrappedRevisionDEK),
	}
	if err := auth.restoreState(); err != nil {
		return nil, err
	}
	return auth, nil
}

func (k *KMSEnvelopeAuthority) restoreState() error {
	if k.stateFile == "" {
		return nil
	}
	raw, err := os.ReadFile(k.stateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read wrapped revision state: %w", err)
	}
	var saved map[string]attestation.WrappedRevisionDEK
	if err := json.Unmarshal(raw, &saved); err != nil {
		return fmt.Errorf("parse wrapped revision state: %w", err)
	}
	for key, blob := range saved {
		vault, revision, ok := strings.Cut(key, "|")
		if !ok {
			continue
		}
		vk := k.keys[vault]
		if vk == nil {
			continue
		}
		iss, err := attestation.NewPooledRevisionIssuer(vk, revision, blob, &attestation.IssuerOptions{Registry: k.registry})
		if err != nil {
			return fmt.Errorf("restore revision issuer %s: %w", key, err)
		}
		k.issuers[key] = iss
		k.wrapped[key] = blob
	}
	return nil
}

func (k *KMSEnvelopeAuthority) persistLocked() error {
	if k.stateFile == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(k.stateFile), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(k.wrapped, "", "  ")
	if err != nil {
		return err
	}
	tmp := k.stateFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, k.stateFile)
}

func (k *KMSEnvelopeAuthority) RegisterRevision(ctx context.Context, vault, revision string, dek [32]byte) error {
	defer readerwire.ZeroBytes(dek[:])
	vk := k.keys[vault]
	if vk == nil {
		return hosted.ErrDenied
	}
	wrapped, err := vk.EncryptRevisionDEK(ctx, revision, dek[:])
	if err != nil {
		return err
	}
	iss, err := attestation.NewPooledRevisionIssuer(vk, revision, wrapped, &attestation.IssuerOptions{Registry: k.registry})
	if err != nil {
		return err
	}
	key := vault + "|" + revision
	k.mu.Lock()
	k.issuers[key] = iss
	k.wrapped[key] = wrapped
	err = k.persistLocked()
	k.mu.Unlock()
	return err
}

func (k *KMSEnvelopeAuthority) issuerFor(vault, revision string) (*attestation.PooledRevisionIssuer, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	iss := k.issuers[vault+"|"+revision]
	if iss == nil {
		return nil, errors.New("unknown revision")
	}
	return iss, nil
}

func (k *KMSEnvelopeAuthority) Attest(ctx context.Context, vault, revision string, attestNonce, document, publicKey []byte) error {
	iss, err := k.issuerFor(vault, revision)
	if err != nil {
		return hosted.ErrDenied
	}
	return iss.Attest(ctx, attestNonce, document, publicKey)
}

func (k *KMSEnvelopeAuthority) Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error) {
	iss, err := k.issuerFor(vault, revision)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	return iss.Wrap(ctx, document, secret)
}
