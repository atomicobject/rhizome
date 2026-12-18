// Command cloudpolicy runs the separated Auth, Policy, and atomic DeliveryGate
// authority for Rhizome Cloud behind CloudFront VPC Origin.
package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/policy"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/modelbroker"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

type config struct {
	Origin             string           `json:"origin"`
	Listen             string           `json:"listen"`
	Region             string           `json:"region"`
	OriginVerifySecret string           `json:"origin_verify_secret"`
	InternalAuthSecret string           `json:"internal_auth_secret"`
	RouterInternalURL  string           `json:"router_internal_url"`
	PolicyStateTable   string           `json:"policy_state_table"`
	AssignmentsTable   string           `json:"assignments_table"`
	StateDir           string           `json:"state_dir"`
	BundleDigest       string           `json:"bundle_digest"`
	GoogleClientID     string           `json:"google_client_id"`
	GoogleClientSecret string           `json:"google_client_secret"`
	GitHubClientID     string           `json:"github_client_id"`
	GitHubClientSecret string           `json:"github_client_secret"`
	GitHubAppID        int64            `json:"github_app_id"`
	GitHubAppKeyPEM    string           `json:"github_app_key_pem"`
	MasterKeyB64       string           `json:"master_key_b64"`
	PolicySeedB64      string           `json:"policy_seed_b64"`
	ManifestKeyPEM     string           `json:"manifest_key_pem"`
	DeliveryGateKeyPEM string           `json:"delivery_gate_key_pem"`
	Vaults             []hosted.Binding `json:"vaults"`
	BrokerAliasARN     string           `json:"broker_alias_arn,omitempty"`
	AuthorityTable     string           `json:"authority_table,omitempty"`
	BrokerSeedB64      string           `json:"broker_seed_b64,omitempty"`
}

type githubAccessChecker struct {
	catalog *vaultcatalog.Catalog
}

func (g githubAccessChecker) CheckAccess(ctx context.Context, subject string, vault vaultcatalog.Vault, revision string) error {
	src, err := g.catalog.Source(vault.Binding)
	if err != nil {
		return err
	}
	link, err := src.Link(subject)
	if err != nil {
		return err
	}
	return src.Authorize(ctx, subject, revision, link)
}

func prepareWritableDir(dir string, uid, gid int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if uid >= 0 && gid >= 0 {
		if err := os.Chown(dir, uid, gid); err != nil {
			return err
		}
	}
	return os.Chmod(dir, 0o700)
}

func main() {
	cfgPath := flag.String("config", "", "path to JSON config file (or use RHIZOME_CLOUD_POLICY_CONFIG env)")
	check := flag.Bool("check", false, "validate config and exit")
	prepareDir := flag.String("prepare-dir", "", "create/chown writable runtime directory and exit (Fargate init container)")
	prepareUID := flag.Int("prepare-uid", 65532, "owner UID for -prepare-dir")
	prepareGID := flag.Int("prepare-gid", 65532, "owner GID for -prepare-dir")
	flag.Parse()

	if *prepareDir != "" {
		if err := prepareWritableDir(*prepareDir, *prepareUID, *prepareGID); err != nil {
			log.Fatalf("cloudpolicy prepare-dir failed: %v", err)
		}
		return
	}

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("cloudpolicy config error: %v", err)
	}
	if *check {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg); err != nil {
		log.Fatalf("cloudpolicy failed: %v", err)
	}
}

func loadConfig(path string) (config, error) {
	var raw []byte
	var err error
	fromEnvConfig := false
	if env := os.Getenv("RHIZOME_CLOUD_POLICY_CONFIG"); env != "" {
		raw = []byte(env)
		fromEnvConfig = true
	} else if path != "" {
		raw, err = os.ReadFile(path)
		if err != nil {
			return config{}, err
		}
	} else {
		return config{}, errors.New("missing -config or RHIZOME_CLOUD_POLICY_CONFIG")
	}
	var c config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return config{}, err
	}
	// S38: Deployed SSM config (RHIZOME_CLOUD_POLICY_CONFIG) is readable by DeployRole
	// for bundle_digest pin verification, so reject inline signing seeds/private keys there.
	if fromEnvConfig && (c.BrokerSeedB64 != "" || c.PolicySeedB64 != "" || c.MasterKeyB64 != "" ||
		c.ManifestKeyPEM != "" || c.DeliveryGateKeyPEM != "" || c.GitHubAppKeyPEM != "" ||
		c.GoogleClientSecret != "" || c.GitHubClientSecret != "") {
		return config{}, errors.New("signing seeds and secrets must be injected from Secrets Manager env vars, not RHIZOME_CLOUD_POLICY_CONFIG")
	}
	// Allow env overrides for sensitive values injected from Secrets Manager in ECS.
	override(&c.GoogleClientSecret, "GOOGLE_CLIENT_SECRET")
	override(&c.GitHubClientSecret, "GITHUB_CLIENT_SECRET")
	override(&c.GitHubAppKeyPEM, "GITHUB_APP_KEY_PEM")
	override(&c.OriginVerifySecret, "ORIGIN_VERIFY_SECRET")
	override(&c.InternalAuthSecret, "INTERNAL_AUTH_SECRET")
	override(&c.MasterKeyB64, "MASTER_KEY_B64")
	override(&c.PolicySeedB64, "POLICY_SEED_B64")
	override(&c.ManifestKeyPEM, "MANIFEST_KEY_PEM")
	override(&c.DeliveryGateKeyPEM, "DELIVERY_GATE_KEY_PEM")
	override(&c.BrokerSeedB64, "BROKER_SEED_B64")
	override(&c.PolicyStateTable, "POLICY_STATE_TABLE")
	override(&c.AssignmentsTable, "ASSIGNMENTS_TABLE")
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.StateDir == "" {
		c.StateDir = "/tmp/cloudpolicy"
	}
	if err := validateConfig(c); err != nil {
		return config{}, err
	}
	return c, nil
}

func validateConfig(c config) error {
	if c.Origin == "" || c.AssignmentsTable == "" || c.BundleDigest == "" {
		return errors.New("origin, assignments_table, and bundle_digest are required")
	}
	if _, err := parseSeed32(c.MasterKeyB64); err != nil {
		return fmt.Errorf("master_key_b64: %w", err)
	}
	if _, err := parseSeed32(c.PolicySeedB64); err != nil {
		return fmt.Errorf("policy_seed_b64: %w", err)
	}
	if _, err := parseECDSAP256(c.ManifestKeyPEM); err != nil {
		return fmt.Errorf("manifest_key_pem: %w", err)
	}
	if _, err := parseECDHP256(c.DeliveryGateKeyPEM); err != nil {
		return fmt.Errorf("delivery_gate_key_pem: %w", err)
	}
	return nil
}

func run(ctx context.Context, c config) error {
	master, err := parseSeed32(c.MasterKeyB64)
	if err != nil {
		return err
	}
	policySeed, err := parseSeed32(c.PolicySeedB64)
	if err != nil {
		return err
	}
	manifestPriv, err := parseECDSAP256(c.ManifestKeyPEM)
	if err != nil {
		return err
	}
	gatePriv, err := parseECDHP256(c.DeliveryGateKeyPEM)
	if err != nil {
		return err
	}
	var authKey, catalogKey [32]byte
	for label, dst := range map[string]*[32]byte{"login": &authKey, "catalog": &catalogKey} {
		k, err := hkdf.Key(sha256.New, master, nil, "rhizome-ao-v2/"+c.Origin+"/"+label, 32)
		if err != nil {
			return err
		}
		copy(dst[:], k)
	}
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		return err
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(c.Region))
	if err != nil {
		return err
	}
	ddb := dynamodb.NewFromConfig(awsCfg)
	var stateSync *store.PolicyStateStore
	if c.PolicyStateTable != "" {
		stateSync, err = store.NewPolicyStateStore(ddb, c.PolicyStateTable)
		if err != nil {
			return err
		}
		if err := stateSync.Restore(ctx, c.StateDir); err != nil {
			return err
		}
	}
	auth, err := cloudauth.New(cloudauth.Config{
		Origin: c.Origin, Dir: filepath.Join(c.StateDir, "identity"), Key: authKey,
		GoogleClientID: c.GoogleClientID, GoogleClientSecret: c.GoogleClientSecret,
		GitHubClientID: c.GitHubClientID, GitHubClientSecret: c.GitHubClientSecret,
	})
	if err != nil {
		return err
	}
	defer auth.Close()

	appCreds, err := ghsource.NewAppCredentials(c.GitHubAppID, []byte(c.GitHubAppKeyPEM), 0)
	if err != nil {
		return err
	}
	catalog, err := vaultcatalog.New(vaultcatalog.Config{
		Dir: filepath.Join(c.StateDir, "vaults"), Key: catalogKey, Prepared: c.Vaults,
		GitHub: ghsource.Config{
			AppCredentials: appCreds,
			UserLinks: func(subject string) (ghsource.UserLink, bool, error) {
				link, err := auth.Link(subject)
				return link, err == nil, err
			},
		},
	})
	if err != nil {
		return err
	}
	defer catalog.Close()

	assignments, err := store.NewDynamoAssignmentStore(ddb, c.AssignmentsTable)
	if err != nil {
		return err
	}

	var routerClient *rpc.RouterClient
	if c.RouterInternalURL != "" {
		routerClient = &rpc.RouterClient{
			BaseURL:            c.RouterInternalURL,
			Secret:             c.InternalAuthSecret,
			Origin:             c.Origin,
			OriginVerifySecret: c.OriginVerifySecret,
		}
	}

	var broker modelcall.Client
	if c.BrokerAliasARN != "" && c.AuthorityTable != "" && c.BrokerSeedB64 != "" {
		seed, err := parseSeed32(c.BrokerSeedB64)
		if err != nil {
			return err
		}
		broker, err = modelbroker.NewClient(c.BrokerAliasARN, ed25519.NewKeyFromSeed(seed), lambda.NewFromConfig(awsCfg), c.AuthorityTable, ddb)
		if err != nil {
			return err
		}
	}

	srv, err := policy.New(policy.Config{
		Origin:             c.Origin,
		OriginVerifySecret: c.OriginVerifySecret,
		BundleDigest:       c.BundleDigest,
		Accounts:           auth,
		Catalog:            catalog,
		Access:             githubAccessChecker{catalog: catalog},
		Assignments:        assignments,
		Ensurer:            routerClient,
		Model:              broker,
		ModelRouter:        routerClient,
		PolicyPriv:         ed25519.NewKeyFromSeed(policySeed),
		ManifestPriv:       manifestPriv,
		GatePriv:           gatePriv,
	})
	if err != nil {
		return err
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var handler http.Handler = srv
	if stateSync != nil {
		handler = newSyncingHandler(srv, stateSync, c.StateDir, func(err error) {
			log.Printf("cloudpolicy quarantining task after state commit failure: %v", err)
			cancelRun()
		})
	}

	httpSrv := &http.Server{
		Addr:              c.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
		BaseContext:       func(net.Listener) context.Context { return runCtx },
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	select {
	case err := <-errCh:
		return err
	case <-runCtx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutCtx)
	}
}

func isStateMutatingRequest(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/auth/") {
		return true
	}
	if r.Method != http.MethodPost {
		return false
	}
	return p == "/api/vaults" || strings.HasSuffix(p, "/consent") || strings.HasSuffix(p, "/remove")
}

type bufferedResponse struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: make(http.Header)}
}

func (b *bufferedResponse) Header() http.Header         { return b.header }
func (b *bufferedResponse) WriteHeader(code int)        { b.code = code }
func (b *bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }

// newSyncingHandler serializes reads and mutations with an RWMutex, buffers
// state-mutating HTTP responses, and commits changes durably to PolicyStateTable
// BEFORE acknowledging the client. If persistence fails, the task is immediately
// quarantined (rejecting ALL further reads, mutations, and /healthz with 503)
// and onFatal is invoked so ECS replaces it from clean DynamoDB state (S9).
func newSyncingHandler(next http.Handler, stateSync *store.PolicyStateStore, stateDir string, onFatal func(error)) http.Handler {
	var rwMu sync.RWMutex
	var quarantined atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if quarantined.Load() {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		if !isStateMutatingRequest(r) {
			rwMu.RLock()
			if quarantined.Load() {
				rwMu.RUnlock()
				http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
			rwMu.RUnlock()
			return
		}
		rwMu.Lock()
		defer rwMu.Unlock()
		if quarantined.Load() {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		rec := newBufferedResponse()
		next.ServeHTTP(rec, r)
		code := rec.code
		if code == 0 {
			code = http.StatusOK
		}
		if code < 500 {
			if err := stateSync.Sync(r.Context(), stateDir); err != nil {
				quarantined.Store(true)
				if onFatal != nil {
					onFatal(err)
				}
				http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
				return
			}
		}
		for k, vals := range rec.header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(code)
		_, _ = w.Write(rec.body.Bytes())
	})
}

func override(dst *string, env string) {
	if v := os.Getenv(env); v != "" {
		*dst = v
	}
}

func parseSeed32(b64 string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(b) != 32 {
		return nil, errors.New("expected base64 32-byte seed")
	}
	return b, nil
}

func parseECDSAP256(pemText string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, errors.New("invalid PEM")
	}
	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	anyKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ecKey, ok := anyKey.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an ECDSA key")
	}
	return ecKey, nil
}

func parseECDHP256(pemText string) (*ecdh.PrivateKey, error) {
	ecKey, err := parseECDSAP256(pemText)
	if err != nil {
		return nil, err
	}
	return ecKey.ECDH()
}
