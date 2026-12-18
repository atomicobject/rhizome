// Package publisher implements the Publisher and Key Issuer authority
// (cloudpublisher). It seals published vault revisions, verifies Nitro
// attestations, wraps revision DEKs via KMS Decrypt(Recipient), signs
// pooled-guest handshake transcripts, and publishes attested assignments to
// DynamoDB. It holds NO browser OAuth credentials, NO Policy/DeliveryGate keys,
// and NO OpenAI secret.
package publisher

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

// EnvelopeAuthority abstracts KMS recipient attestation and wrapping per vault+revision.
type EnvelopeAuthority interface {
	RegisterRevision(ctx context.Context, vault, revision string, dek [32]byte) error
	Attest(ctx context.Context, vault, revision string, attestNonce, document, publicKey []byte) error
	Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error)
}

// ObjectUploader uploads sealed snapshot ciphertext to S3.
type ObjectUploader interface {
	PutCiphertext(ctx context.Context, s3Key string, ciphertext []byte) error
}

// Config configures the cloudpublisher / Key Issuer service.
type Config struct {
	Run                string
	BundleDigest       string
	InternalAuthSecret string
	WebhookHandler     http.Handler // optional GitHub /webhook handler

	IssuerPriv  ed25519.PrivateKey
	Assignments store.AssignmentStore
	Envelopes   EnvelopeAuthority
	Objects     ObjectUploader
	Clock       func() time.Time
}

// Server serves /healthz, /webhook (when configured), and the internal Key Issuer
// RPC endpoints (/internal/issuer/sign-assign, attest, wrap, sign-challenge, sign-open).
type Server struct {
	cfg Config
	now func() time.Time

	mu        sync.Mutex
	revisions map[string]wire.PublishedRevision // vault -> latest published revision
}

func New(cfg Config) (*Server, error) {
	if readerwire.ValidateLabel(cfg.Run) != nil || readerwire.ValidateToken(cfg.BundleDigest) != nil {
		return nil, errors.New("valid run and bundle_digest are required")
	}
	if len(cfg.IssuerPriv) != ed25519.PrivateKeySize {
		return nil, errors.New("issuer Ed25519 private key is required")
	}
	if cfg.Assignments == nil || cfg.Envelopes == nil || cfg.Objects == nil {
		return nil, errors.New("assignments, envelopes, and object uploader are required")
	}
	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}
	return &Server{
		cfg:       cfg,
		now:       clockFn,
		revisions: make(map[string]wire.PublishedRevision),
	}, nil
}

// IssuerPublicKey returns the Ed25519 public key pinned into the Nitro EIF.
func (s *Server) IssuerPublicKey() ed25519.PublicKey {
	return s.cfg.IssuerPriv.Public().(ed25519.PublicKey)
}

// PublishRevision uploads an encrypted snapshot to S3, registers its KMS-wrapped
// DEK with EnvelopeAuthority, and records the published revision metadata.
func (s *Server) PublishRevision(ctx context.Context, vault, revision string, generation uint64, dek [32]byte, ciphertext []byte) (wire.PublishedRevision, error) {
	defer readerwire.ZeroBytes(dek[:])
	if readerwire.ValidateLabel(vault) != nil || readerwire.ValidateLabel(revision) != nil || generation == 0 || len(ciphertext) == 0 {
		return wire.PublishedRevision{}, wire.ErrInvalid
	}
	sum := sha256.Sum256(ciphertext)
	sumHex := hex.EncodeToString(sum[:])
	s3Key := fmt.Sprintf("objects/%s/%s-%s.sealed", vault, revision, sumHex[:16])

	if err := s.cfg.Objects.PutCiphertext(ctx, s3Key, ciphertext); err != nil {
		return wire.PublishedRevision{}, err
	}
	if err := s.cfg.Envelopes.RegisterRevision(ctx, vault, revision, dek); err != nil {
		return wire.PublishedRevision{}, err
	}
	rec := wire.PublishedRevision{
		Vault:            vault,
		Revision:         revision,
		Generation:       generation,
		S3Key:            s3Key,
		CiphertextSHA256: sumHex,
		CiphertextLen:    uint64(len(ciphertext)),
		UpdatedAtMS:      s.now().UnixMilli(),
	}
	if err := s.cfg.Assignments.PutRevision(ctx, rec); err != nil {
		return wire.PublishedRevision{}, err
	}
	s.mu.Lock()
	s.revisions[vault] = rec
	s.mu.Unlock()
	return rec, nil
}

// DirectKeyIssuer returns an in-process adapter implementing both
// readerclient.TranscriptSigner and router.KeyIssuerRPC (useful for tests).
func (s *Server) DirectKeyIssuer() *DirectIssuerAdapter {
	return &DirectIssuerAdapter{s: s}
}

type DirectIssuerAdapter struct {
	s *Server
}

func (d *DirectIssuerAdapter) SignAssign(ctx context.Context, p readerwire.AssignParamsV2) ([]byte, error) {
	return d.s.signAssign(ctx, p)
}

func (d *DirectIssuerAdapter) SignChallenge(ctx context.Context, p readerwire.ChallengeParamsV2) ([]byte, error) {
	return d.s.signChallenge(ctx, p)
}

func (d *DirectIssuerAdapter) SignOpen(ctx context.Context, p readerwire.OpenParamsV2, id readerclient.AttestedIdentity) ([]byte, error) {
	return d.s.signOpen(ctx, p, id)
}

func (d *DirectIssuerAdapter) Attest(ctx context.Context, vault, revision string, attestNonce, document, publicKey []byte) error {
	return d.s.cfg.Envelopes.Attest(ctx, vault, revision, attestNonce, document, publicKey)
}

func (d *DirectIssuerAdapter) Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error) {
	return d.s.cfg.Envelopes.Wrap(ctx, vault, revision, document, secret)
}

func (s *Server) lookupRevision(ctx context.Context, vault string) (wire.PublishedRevision, error) {
	s.mu.Lock()
	if rev, ok := s.revisions[vault]; ok {
		s.mu.Unlock()
		return rev, nil
	}
	s.mu.Unlock()
	return s.cfg.Assignments.GetRevision(ctx, vault)
}

func (s *Server) signAssign(ctx context.Context, p readerwire.AssignParamsV2) ([]byte, error) {
	if p.Run != s.cfg.Run {
		return nil, hosted.ErrDenied
	}
	rev, err := s.lookupRevision(ctx, p.Vault)
	if err != nil || rev.Revision != p.Revision || rev.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	return ed25519.Sign(s.cfg.IssuerPriv, readerwire.AssignTranscriptV2(p)), nil
}

func (s *Server) signChallenge(ctx context.Context, p readerwire.ChallengeParamsV2) ([]byte, error) {
	if p.Run != s.cfg.Run {
		return nil, hosted.ErrDenied
	}
	rev, err := s.lookupRevision(ctx, p.Vault)
	if err != nil || rev.Revision != p.Revision || rev.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	return ed25519.Sign(s.cfg.IssuerPriv, readerwire.ChallengeTranscriptV2(p)), nil
}

func (s *Server) signOpen(ctx context.Context, p readerwire.OpenParamsV2, id readerclient.AttestedIdentity) ([]byte, error) {
	if p.Run != s.cfg.Run {
		return nil, hosted.ErrDenied
	}
	rev, err := s.lookupRevision(ctx, p.Vault)
	if err != nil || rev.Revision != p.Revision || rev.Generation != p.Generation {
		return nil, hosted.ErrDenied
	}
	if hex.EncodeToString(p.CiphertextHash[:]) != rev.CiphertextSHA256 || p.CiphertextLen != rev.CiphertextLen {
		return nil, hosted.ErrDenied
	}
	if id.BundleDigest != s.cfg.BundleDigest || len(id.E2EPublicKey) != readerwire.E2EP256PublicKeySize || len(id.ModelPublicKey) != ed25519.PublicKeySize {
		return nil, hosted.ErrDenied
	}
	if _, err := readerwire.ParseP256PublicKeyRaw(id.E2EPublicKey); err != nil {
		return nil, hosted.ErrDenied
	}

	// Publish the attested assignment BEFORE returning the OpOpen signature so
	// PolicyService and Router immediately agree on the active lease & VM key.
	assign := wire.ActiveAssignment{
		Vault:          p.Vault,
		Revision:       p.Revision,
		Lease:          p.Lease,
		Generation:     p.Generation,
		BundleDigest:   id.BundleDigest,
		VMSignPub:      base64.StdEncoding.EncodeToString(id.E2EPublicKey),
		ModelPublicKey: base64.StdEncoding.EncodeToString(id.ModelPublicKey),
		S3Key:          rev.S3Key,
		CiphertextHash: rev.CiphertextSHA256,
		UpdatedAtMS:    s.now().UnixMilli(),
	}
	if err := s.cfg.Assignments.PutAssignment(ctx, assign); err != nil {
		return nil, err
	}
	return ed25519.Sign(s.cfg.IssuerPriv, readerwire.OpenTranscriptV2(p)), nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	wire.SetSecurityHeaders(w)
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
		return
	}
	if r.URL.Path == "/webhook" && s.cfg.WebhookHandler != nil {
		s.cfg.WebhookHandler.ServeHTTP(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/internal/issuer/") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !wire.CheckInternalAuth(r, s.cfg.InternalAuthSecret) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}

	ctx := r.Context()
	switch r.URL.Path {
	case "/internal/issuer/sign-assign":
		var req wire.SignAssignRequest
		if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		ch, err2 := decode32(req.AssignmentChallenge)
		nonce, err3 := decode32(req.AttestNonce)
		if err1 != nil || err2 != nil || err3 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		sig, err := s.signAssign(ctx, readerwire.AssignParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, AssignmentChallenge: ch, AttestNonce: nonce,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	case "/internal/issuer/attest":
		var req wire.AttestRequest
		if err := wire.DecodeStrictJSON(r.Body, 256<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		nonce, err1 := base64.StdEncoding.DecodeString(req.AttestNonce)
		doc, err2 := base64.StdEncoding.DecodeString(req.Document)
		pub, err3 := base64.StdEncoding.DecodeString(req.PublicKey)
		if err1 != nil || err2 != nil || err3 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		if err := s.cfg.Envelopes.Attest(ctx, req.Vault, req.Revision, nonce, doc, pub); err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	case "/internal/issuer/wrap":
		var req wire.WrapRequest
		if err := wire.DecodeStrictJSON(r.Body, 256<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		doc, err := base64.StdEncoding.DecodeString(req.Document)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		var secret []byte
		if req.Secret != "" {
			secret, err = base64.StdEncoding.DecodeString(req.Secret)
			if err != nil {
				http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
				return
			}
		}
		env, err := s.cfg.Envelopes.Wrap(ctx, req.Vault, req.Revision, doc, secret)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.WrapResponse{Envelope: base64.StdEncoding.EncodeToString(env)})

	case "/internal/issuer/sign-challenge":
		var req wire.SignChallengeRequest
		if err := wire.DecodeStrictJSON(r.Body, 16<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		ch, err2 := decode32(req.AssignmentChallenge)
		nonce, err3 := decode32(req.AttestNonce)
		envHash, err4 := decode32(req.ChallengeEnvelopeHash)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		sig, err := s.signChallenge(ctx, readerwire.ChallengeParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, AssignmentChallenge: ch, AttestNonce: nonce, ChallengeEnvelopeHash: envHash,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	case "/internal/issuer/sign-open":
		var req wire.SignOpenRequest
		if err := wire.DecodeStrictJSON(r.Body, 32<<10, &req); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		fp, err1 := decode32(req.RecipientKeyHash)
		ch, err2 := decode32(req.AssignmentChallenge)
		cHash, err3 := decode32(req.ChallengeEnvelopeHash)
		vHash, err4 := decode32(req.VaultKeyEnvelopeHash)
		ctHash, err5 := decode32(req.CiphertextHash)
		hsNonce, err6 := decode32(req.HandshakeNonce)
		modelPub, err7 := base64.StdEncoding.DecodeString(req.ModelPublicKey)
		e2ePub, err8 := base64.StdEncoding.DecodeString(req.E2EPublicKey)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || err6 != nil || err7 != nil || err8 != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		sig, err := s.signOpen(ctx, readerwire.OpenParamsV2{
			SessionBinding: readerwire.SessionBinding{
				Run: req.Run, Vault: req.Vault, Revision: req.Revision,
				Lease: req.Lease, Generation: req.Generation, SessionID: req.SessionID,
			},
			RecipientKeyHash: fp, AssignmentChallenge: ch,
			ChallengeEnvelopeHash: cHash, VaultKeyEnvelopeHash: vHash,
			CiphertextHash: ctHash, CiphertextLen: req.CiphertextLen, HandshakeNonce: hsNonce,
		}, readerclient.AttestedIdentity{
			ModelPublicKey: ed25519.PublicKey(modelPub),
			E2EPublicKey:   e2ePub,
			BundleDigest:   req.BundleDigest,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		wire.WriteJSON(w, http.StatusOK, wire.SignatureResponse{Signature: base64.StdEncoding.EncodeToString(sig)})

	default:
		http.NotFound(w, r)
	}
}

func decode32(b64 string) ([32]byte, error) {
	var out [32]byte
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != 32 {
		return out, wire.ErrInvalid
	}
	copy(out[:], raw)
	return out, nil
}

// Keep imports referenced.
var _ = bytes.Equal
