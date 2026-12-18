// Command cloudrouter runs the untrusted E2E ciphertext router and Nitro warm-pool
// scheduler behind CloudFront VPC Origin. It holds ONLY PolicyService's Ed25519
// public key and delegates all attestation/KMS signing to cloudpublisher.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/router"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type config struct {
	Origin                string            `json:"origin"`
	Listen                string            `json:"listen"`
	Region                string            `json:"region"`
	OriginVerifySecret    string            `json:"origin_verify_secret"`
	InternalAuthSecret    string            `json:"internal_auth_secret"`
	PublisherInternalURL  string            `json:"publisher_internal_url"`
	AssignmentsTable      string            `json:"assignments_table"`
	Run                   string            `json:"run"`
	Account               string            `json:"account"`
	Bucket                string            `json:"bucket"`
	StateDir              string            `json:"state_dir"`
	DirectLedgerS3Key     string            `json:"direct_ledger_s3_key,omitempty"`
	Network               map[string]string `json:"network"`
	CPUOvercommit         bool              `json:"cpu_overcommit"`
	PCR0                  string            `json:"pcr0"`
	IssuerPublicKeyHex    string            `json:"issuer_public_key_hex"`
	PolicySignerHex       string            `json:"policy_signer_hex"`
	DeliveryGatePubKeyHex string            `json:"delivery_gate_pubkey_hex"`
	BundleDigest          string            `json:"bundle_digest"`
	Hosts                 map[string]string `json:"hosts"`
	CAFile                string            `json:"ca_file"`
	CertFile              string            `json:"cert_file"`
	KeyFile               string            `json:"key_file"`
	CAPEM                 string            `json:"ca_pem,omitempty"`
	ClientCertPEM         string            `json:"client_cert_pem,omitempty"`
	ClientKeyPEM          string            `json:"client_key_pem,omitempty"`
	IdleTimeoutSeconds    int               `json:"idle_timeout_seconds,omitempty"`
}

func directLedgerPath(stateDir, run string) string {
	return filepath.Join(stateDir, run+"-direct-state.json")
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
	cfgPath := flag.String("config", "", "path to JSON config file (or use RHIZOME_CLOUD_ROUTER_CONFIG env)")
	check := flag.Bool("check", false, "validate config and exit")
	prepareDir := flag.String("prepare-dir", "", "create/chown writable runtime directory and exit (Fargate init container)")
	prepareUID := flag.Int("prepare-uid", 65532, "owner UID for -prepare-dir")
	prepareGID := flag.Int("prepare-gid", 65532, "owner GID for -prepare-dir")
	flag.Parse()

	if *prepareDir != "" {
		if err := prepareWritableDir(*prepareDir, *prepareUID, *prepareGID); err != nil {
			log.Fatalf("cloudrouter prepare-dir failed: %v", err)
		}
		return
	}

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("cloudrouter config error: %v", err)
	}
	if *check {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg); err != nil {
		log.Fatalf("cloudrouter failed: %v", err)
	}
}

func loadConfig(path string) (config, error) {
	var raw []byte
	var err error
	fromEnvConfig := false
	if env := os.Getenv("RHIZOME_CLOUD_ROUTER_CONFIG"); env != "" {
		raw = []byte(env)
		fromEnvConfig = true
	} else if path != "" {
		raw, err = os.ReadFile(path)
		if err != nil {
			return config{}, err
		}
	} else {
		return config{}, errors.New("missing -config or RHIZOME_CLOUD_ROUTER_CONFIG")
	}
	var c config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return config{}, err
	}
	// S45: Deployed SSM config (RHIZOME_CLOUD_ROUTER_CONFIG) is readable by DeployRole
	// for pin verification, so reject inline shared auth secrets and mTLS private keys there.
	if fromEnvConfig && (c.OriginVerifySecret != "" || c.InternalAuthSecret != "" ||
		c.CAPEM != "" || c.ClientCertPEM != "" || c.ClientKeyPEM != "") {
		return config{}, errors.New("transport secrets and mTLS PEMs must be injected from Secrets Manager env vars, not RHIZOME_CLOUD_ROUTER_CONFIG")
	}
	if v := os.Getenv("ORIGIN_VERIFY_SECRET"); v != "" {
		c.OriginVerifySecret = v
	}
	if v := os.Getenv("INTERNAL_AUTH_SECRET"); v != "" {
		c.InternalAuthSecret = v
	}
	if v := os.Getenv("NITRO_CA_PEM"); v != "" {
		c.CAPEM = v
	}
	if v := os.Getenv("NITRO_CLIENT_CERT_PEM"); v != "" {
		c.ClientCertPEM = v
	}
	if v := os.Getenv("NITRO_CLIENT_KEY_PEM"); v != "" {
		c.ClientKeyPEM = v
	}
	if c.StateDir == "" {
		c.StateDir = "/tmp/cloudrouter"
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	policyPub, err := hex.DecodeString(c.PolicySignerHex)
	if err != nil || len(policyPub) != ed25519.PublicKeySize {
		return config{}, errors.New("policy_signer_hex must be 64 lowercase hex characters")
	}
	if c.IdleTimeoutSeconds < 0 {
		return config{}, errors.New("idle_timeout_seconds must be >= 0")
	}
	if c.Origin == "" || c.PublisherInternalURL == "" || c.AssignmentsTable == "" || c.Run == "" || c.Bucket == "" {
		return config{}, errors.New("origin, publisher_internal_url, assignments_table, run, and bucket are required")
	}
	return c, nil
}

func run(ctx context.Context, c config) error {
	policyPub, err := hex.DecodeString(c.PolicySignerHex)
	if err != nil {
		return err
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(c.Region))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		return err
	}
	objects := &rpc.S3ObjectStore{Client: s3.NewFromConfig(awsCfg), Bucket: c.Bucket}
	// Materialize Nitro mTLS credentials from Secrets Manager env vars into the
	// private writable runtime directory so read-only Fargate containers need no baked keys.
	if c.CAPEM != "" && c.ClientCertPEM != "" && c.ClientKeyPEM != "" {
		tlsDir := filepath.Join(c.StateDir, "tls")
		if err := os.MkdirAll(tlsDir, 0o700); err != nil {
			return err
		}
		c.CAFile = filepath.Join(tlsDir, "ca.pem")
		c.CertFile = filepath.Join(tlsDir, "client.pem")
		c.KeyFile = filepath.Join(tlsDir, "client-key.pem")
		for p, pemBytes := range map[string]string{c.CAFile: c.CAPEM, c.CertFile: c.ClientCertPEM, c.KeyFile: c.ClientKeyPEM} {
			if err := os.WriteFile(p, []byte(pemBytes), 0o600); err != nil {
				return err
			}
		}
	}
	// Hydrate the prepared Direct ledger from S3 if configured and not already on disk.
	// Matches tools/cloudproto/aws/direct/direct.go (<run>-direct-state.json).
	if c.DirectLedgerS3Key != "" {
		ledgerPath := directLedgerPath(c.StateDir, c.Run)
		if _, statErr := os.Stat(ledgerPath); errors.Is(statErr, os.ErrNotExist) {
			rawLedger, err := objects.GetCiphertext(ctx, c.DirectLedgerS3Key)
			if err != nil {
				return err
			}
			if err := os.WriteFile(ledgerPath, rawLedger, 0o600); err != nil {
				return err
			}
		}
	}
	assignments, err := store.NewDynamoAssignmentStore(dynamodb.NewFromConfig(awsCfg), c.AssignmentsTable)
	if err != nil {
		return err
	}
	issuerRPC := &rpc.IssuerClient{BaseURL: c.PublisherInternalURL, Secret: c.InternalAuthSecret}
	pool, err := nitropool.NewRouterPool(ctx, awsCfg, nitropool.RouterConfig{
		Run:                   c.Run,
		Account:               c.Account,
		Bucket:                c.Bucket,
		StateDir:              c.StateDir,
		Network:               c.Network,
		CPUOvercommit:         c.CPUOvercommit,
		PCR0:                  c.PCR0,
		IssuerPublicKeyHex:    c.IssuerPublicKeyHex,
		PolicySignerHex:       c.PolicySignerHex,
		DeliveryGatePubKeyHex: c.DeliveryGatePubKeyHex,
		BundleDigest:          c.BundleDigest,
		Hosts:                 c.Hosts,
		CAFile:                c.CAFile,
		CertFile:              c.CertFile,
		KeyFile:               c.KeyFile,
		RemoteSigner:          issuerRPC,
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	srv, err := router.New(router.Config{
		Origin:             c.Origin,
		OriginVerifySecret: c.OriginVerifySecret,
		InternalAuthSecret: c.InternalAuthSecret,
		Run:                c.Run,
		PolicyPub:          ed25519.PublicKey(policyPub),
		Pool:               pool,
		Assignments:        assignments,
		Objects:            objects,
		Issuer:             issuerRPC,
		IdleTimeout:        time.Duration(c.IdleTimeoutSeconds) * time.Second,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	reaperCtx, stopReaper := context.WithCancel(ctx)
	reaperDone := make(chan struct{})
	go func() {
		defer close(reaperDone)
		srv.RunReaper(reaperCtx, 0)
	}()
	defer func() {
		stopReaper()
		<-reaperDone
	}()

	httpSrv := &http.Server{
		Addr:              c.Listen,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      3 * time.Minute,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutCtx)
	}
}
