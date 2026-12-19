// Package policy implements the Auth, Policy, and atomic DeliveryGate authority
// (cloudpolicy). It holds OAuth secrets, the Ed25519 permit signing key, the
// P-256 release-manifest signing key, and the P-256 DeliveryGate private key.
// It holds NO KMS vault decrypt permissions, NO Nitro host access, and NO OpenAI key.
package policy

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

// Accounts abstracts browser authentication and session revocation.
type Accounts interface {
	http.Handler
	Session(*http.Request) (cloudauth.Session, error)
}

// Catalog abstracts per-subject vault lists and enrolled bindings.
type Catalog interface {
	Repositories(context.Context, string) ([]vaultcatalog.Repository, error)
	Branches(context.Context, string, int64) ([]string, error)
	List(context.Context, string) ([]vaultcatalog.Vault, error)
	Add(context.Context, string, int64, string, string) (vaultcatalog.Vault, error)
	Get(context.Context, string, string) (vaultcatalog.Vault, error)
	Consent(context.Context, string, string, bool) (vaultcatalog.Vault, error)
	Remove(context.Context, string, string) error
}

// AccessChecker verifies live upstream repository read permission for
// subject+vault at an explicit revision (never an independently fetched head).
type AccessChecker interface {
	CheckAccess(ctx context.Context, subject string, vault vaultcatalog.Vault, revision string) error
}

// AssignmentEnsurer asks cloudrouter (over internal VPC RPC) to wake or warm
// an attested Nitro VM for vault when no active assignment exists yet.
type AssignmentEnsurer interface {
	EnsureVault(ctx context.Context, vault string) (wire.ActiveAssignment, error)
}

// ModelRouterTransport relays opaque E2E read frames and 32-byte model-turn
// signing digests to the attested Nitro VM through cloudrouter.
type ModelRouterTransport interface {
	E2EPost(ctx context.Context, path string, body any, out any) error
	SignModelTurn(ctx context.Context, req wire.SignModelTurnRequest) ([]byte, error)
}

// ChatService executes single-turn note questions through the Model Broker when
// chat is explicitly configured and consented for a vault.
type ChatService interface {
	Ask(ctx context.Context, session cloudauth.Session, vault vaultcatalog.Vault, assign wire.ActiveAssignment, handle, question string) (string, error)
}

// Config configures the cloudpolicy HTTP service.
type Config struct {
	Origin             string
	OriginVerifySecret string
	BundleDigest       string
	Accounts           Accounts
	Catalog            Catalog
	Access             AccessChecker
	Assignments        store.AssignmentStore
	Ensurer            AssignmentEnsurer
	Model              modelcall.Client
	ModelRouter        ModelRouterTransport
	Chat               ChatService
	BeforeGate         func() error // optional persistence-barrier / quarantine check (never called while holding gateMu)
	IsQuarantined      func() bool  // optional lock-free quarantine check called inside gateMu

	PolicyPriv   ed25519.PrivateKey
	ManifestPriv *ecdsa.PrivateKey
	GatePriv     *ecdh.PrivateKey

	PermitTTL   time.Duration
	ManifestTTL time.Duration
	Clock       func() time.Time
}

type issuedPermit struct {
	subject       string
	vault         string
	revision      string
	lease         string
	generation    uint64
	e2eSessionID  string
	seq           uint64
	requestDigest [32]byte
	requestNonce  [16]byte
	expiresAt     time.Time
}

// Server serves /healthz, /auth/*, /api/me, /api/repositories*, /api/vaults*,
// /api/vaults/{id}/status, /api/vaults/{id}/permit, /api/vaults/{id}/deliver,
// and optional /api/vaults/{id}/chat.
type Server struct {
	cfg   Config
	edge  wire.EdgeGuard
	now   func() time.Time
	slots chan struct{}

	// gateMu serializes logout, catalog removal, permit issuance/consumption,
	// assignment checks, and DeliveryGate key unwrapping atomically.
	gateMu        sync.Mutex
	issuedPermits map[string]issuedPermit
}

func New(cfg Config) (*Server, error) {
	edge, err := wire.NewEdgeGuard(cfg.Origin, cfg.OriginVerifySecret)
	if err != nil {
		return nil, err
	}
	if cfg.Accounts == nil || cfg.Catalog == nil || cfg.Access == nil || cfg.Assignments == nil {
		return nil, errors.New("accounts, catalog, access checker, and assignments store are required")
	}
	if len(cfg.PolicyPriv) != ed25519.PrivateKeySize {
		return nil, errors.New("policy Ed25519 private key is required")
	}
	if cfg.ManifestPriv == nil {
		return nil, errors.New("manifest P-256 private key is required")
	}
	if cfg.GatePriv == nil || cfg.GatePriv.Curve() != ecdh.P256() {
		return nil, errors.New("delivery gate P-256 private key is required")
	}
	if readerwire.ValidateToken(cfg.BundleDigest) != nil {
		return nil, errors.New("valid bundle_digest is required")
	}
	if cfg.PermitTTL <= 0 {
		cfg.PermitTTL = 30 * time.Second
	}
	if cfg.PermitTTL > wire.MaxOuterPermitTTL {
		cfg.PermitTTL = wire.MaxOuterPermitTTL
	}
	if cfg.ManifestTTL <= 0 {
		cfg.ManifestTTL = 5 * time.Minute
	}
	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}
	return &Server{
		cfg:           cfg,
		edge:          edge,
		now:           clockFn,
		slots:         make(chan struct{}, 64),
		issuedPermits: make(map[string]issuedPermit),
	}, nil
}

// PolicyPublicKey returns the Ed25519 public key used by cloudrouter and Nitro guests.
func (s *Server) PolicyPublicKey() ed25519.PublicKey {
	return s.cfg.PolicyPriv.Public().(ed25519.PublicKey)
}

// DeliveryGatePublicKey returns the uncompressed P-256 public key pinned into Nitro EIFs.
func (s *Server) DeliveryGatePublicKey() *ecdh.PublicKey {
	return s.cfg.GatePriv.PublicKey()
}

// ManifestPublicKeyRaw returns the 65-byte uncompressed P-256 public key embedded in web/cloud.
func (s *Server) ManifestPublicKeyRaw() ([]byte, error) {
	pub, err := s.cfg.ManifestPriv.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	return pub.Bytes(), nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	wire.SetSecurityHeaders(w)
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
		return
	}
	if !s.edge.ValidateRequest(r) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return
	}

	p := r.URL.Path
	if strings.HasPrefix(p, "/auth/") {
		limit := int64(4096)
		if p == cloudauth.SAMLACS && r.Method == http.MethodPost {
			limit = 128 << 10
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if p == "/auth/logout" && r.Method == http.MethodPost {
			// Serialize logout with DeliveryGate unwrap to prevent split-send races.
			s.gateMu.Lock()
			if sess, err := s.cfg.Accounts.Session(r); err == nil && sess.Subject != "" {
				s.revokeSubjectVaultLocked(sess.Subject, "")
			}
			s.cfg.Accounts.ServeHTTP(w, r)
			s.gateMu.Unlock()
			return
		}
		s.cfg.Accounts.ServeHTTP(w, r)
		return
	}
	if !strings.HasPrefix(p, "/api/") || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if !s.edge.ValidateSameOrigin(r) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	session, err := s.cfg.Accounts.Session(r)
	if err != nil || session.Subject == "" || session.ID == "" || session.Done == nil || !s.now().Before(session.Expires) {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), minTime(s.now().Add(2*time.Minute), session.Expires))
	defer cancel()
	go func() {
		select {
		case <-session.Done:
			cancel()
		case <-ctx.Done():
		}
	}()

	s.routeAPI(w, r.WithContext(ctx), session)
}

func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request, session cloudauth.Session) {
	ctx := r.Context()
	p := strings.TrimPrefix(r.URL.Path, "/api/")
	get := r.Method == http.MethodGet

	if p == "me" && get {
		pubRaw, err := s.ManifestPublicKeyRaw()
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]any{
			"email":                 session.Email,
			"login":                 session.Login,
			"linked":                session.GitHubID > 0,
			"chatAvailable":         s.chatEnabled(),
			"e2e":                   true,
			"bundleDigest":          s.cfg.BundleDigest,
			"releaseVerifierPubKey": base64.StdEncoding.EncodeToString(pubRaw),
		})
		return
	}
	if session.GitHubID <= 0 {
		fail(w, hosted.ErrDenied)
		return
	}

	switch p {
	case "repositories":
		if !get {
			fail(w, wire.ErrInvalid)
			return
		}
		repos, err := s.cfg.Catalog.Repositories(ctx, session.Subject)
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]any{"repositories": append([]vaultcatalog.Repository{}, repos...)})
		return
	case "vaults":
		if get {
			rows, err := s.cfg.Catalog.List(ctx, session.Subject)
			if err != nil {
				fail(w, err)
				return
			}
			wire.WriteJSON(w, http.StatusOK, map[string]any{"vaults": append([]vaultcatalog.Vault{}, rows...)})
			return
		}
		var req struct {
			RepoID int64  `json:"repoId"`
			Branch string `json:"branch"`
			Name   string `json:"name"`
		}
		if err := wire.DecodeStrictJSON(r.Body, 32<<10, &req); err != nil || req.RepoID <= 0 || len(req.Branch) > 255 || len(req.Name) > 256 || strings.TrimSpace(req.Name) == "" {
			fail(w, wire.ErrInvalid)
			return
		}
		v, err := s.cfg.Catalog.Add(ctx, session.Subject, req.RepoID, req.Branch, req.Name)
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, v)
		return
	}

	parts := strings.Split(p, "/")
	if len(parts) != 3 {
		fail(w, hosted.ErrRemoved)
		return
	}
	id, op := parts[1], parts[2]
	if parts[0] == "repositories" && op == "branches" && get {
		repoID, err := strconv.ParseInt(id, 10, 64)
		if err != nil || repoID <= 0 {
			fail(w, wire.ErrInvalid)
			return
		}
		branches, err := s.cfg.Catalog.Branches(ctx, session.Subject, repoID)
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]any{"branches": append([]string{}, branches...)})
		return
	}
	if parts[0] != "vaults" || readerwire.ValidateLabel(id) != nil {
		fail(w, hosted.ErrRemoved)
		return
	}

	switch {
	case !get && op == "remove":
		var empty struct{}
		if err := wire.DecodeStrictJSON(r.Body, 1024, &empty); err != nil {
			fail(w, wire.ErrInvalid)
			return
		}
		// Serialize catalog removal with DeliveryGate so an in-flight delivery
		// cannot unwrap a response key after removal starts.
		s.gateMu.Lock()
		s.revokeSubjectVaultLocked(session.Subject, id)
		err := s.cfg.Catalog.Remove(ctx, session.Subject, id)
		s.gateMu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case !get && op == "consent":
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := wire.DecodeStrictJSON(r.Body, 1024, &req); err != nil {
			fail(w, wire.ErrInvalid)
			return
		}
		if req.Enabled && !s.chatEnabled() {
			fail(w, hosted.ErrDenied)
			return
		}
		// Serialize consent changes with DeliveryGate/chat unwrap so disabling
		// chat cannot race an in-flight evidence unwrap.
		s.gateMu.Lock()
		v, err := s.cfg.Catalog.Consent(ctx, session.Subject, id, req.Enabled)
		s.gateMu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		wire.WriteJSON(w, http.StatusOK, v)
	case !get && op == "chat":
		s.handleChat(w, r, session, id)
	case get && op == "status":
		s.handleStatus(w, r, session, id)
	case !get && op == "permit":
		s.handlePermit(w, r, session, id)
	case !get && op == "deliver":
		s.handleDeliver(w, r, session, id)
	default:
		fail(w, hosted.ErrRemoved)
	}
}
