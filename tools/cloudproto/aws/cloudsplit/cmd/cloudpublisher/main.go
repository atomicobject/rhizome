// Command cloudpublisher runs the separated Publisher and Key Issuer authority
// on a private EC2 instance with encrypted EBS. It mirrors enrolled Git vaults,
// builds and seals snapshots with projectionwatch/cloudseal, verifies signed
// GitHub webhooks, verifies Nitro attestations, performs KMS Decrypt(Recipient)
// for per-vault keys, and publishes issuer-verified assignments to DynamoDB.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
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

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type config struct {
	Origin             string            `json:"origin,omitempty"`
	OriginVerifySecret string            `json:"origin_verify_secret,omitempty"`
	Listen             string            `json:"listen"`
	Region             string            `json:"region"`
	Run                string            `json:"run"`
	Bucket             string            `json:"bucket"`
	PCR0               string            `json:"pcr0"`
	BundleDigest       string            `json:"bundle_digest"`
	IssuerRoleARN      string            `json:"issuer_role_arn"`
	AssignmentsTable   string            `json:"assignments_table"`
	StateDir           string            `json:"state_dir"`
	ArtifactsDir       string            `json:"artifacts_dir"`
	InternalAuthSecret string            `json:"internal_auth_secret"`
	IssuerSeedB64      string            `json:"issuer_seed_b64"`
	WebhookSecret      string            `json:"webhook_secret,omitempty"`
	GitHubAppID        int64             `json:"github_app_id,omitempty"`
	GitHubAppKeyPEM    string            `json:"github_app_key_pem,omitempty"`
	VaultKeys          map[string]string `json:"vault_keys"`
	Vaults             []hosted.Binding  `json:"vaults,omitempty"`
}

func main() {
	cfgPath := flag.String("config", "", "path to JSON config file (or use RHIZOME_CLOUD_PUBLISHER_CONFIG env)")
	check := flag.Bool("check", false, "validate config and exit")
	flag.Parse()

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("cloudpublisher config error: %v", err)
	}
	if *check {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg); err != nil {
		log.Fatalf("cloudpublisher failed: %v", err)
	}
}

func loadConfig(path string) (config, error) {
	var raw []byte
	var err error
	fromEnvConfig := false
	if env := os.Getenv("RHIZOME_CLOUD_PUBLISHER_CONFIG"); env != "" {
		raw = []byte(env)
		fromEnvConfig = true
	} else if path != "" {
		raw, err = os.ReadFile(path)
		if err != nil {
			return config{}, err
		}
	} else {
		return config{}, errors.New("missing -config or RHIZOME_CLOUD_PUBLISHER_CONFIG")
	}
	var c config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return config{}, err
	}
	// S45: Deployed SSM config (RHIZOME_CLOUD_PUBLISHER_CONFIG) is readable by DeployRole
	// for pin verification, so reject inline signing/auth secrets there.
	if fromEnvConfig && (c.OriginVerifySecret != "" || c.InternalAuthSecret != "" ||
		c.IssuerSeedB64 != "" || c.WebhookSecret != "" || c.GitHubAppKeyPEM != "") {
		return config{}, errors.New("signing seeds and secrets must be injected from Secrets Manager env vars, not RHIZOME_CLOUD_PUBLISHER_CONFIG")
	}
	override(&c.OriginVerifySecret, "ORIGIN_VERIFY_SECRET")
	override(&c.InternalAuthSecret, "INTERNAL_AUTH_SECRET")
	override(&c.IssuerSeedB64, "ISSUER_SEED_B64")
	override(&c.WebhookSecret, "WEBHOOK_SECRET")
	override(&c.GitHubAppKeyPEM, "GITHUB_APP_KEY_PEM")
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Listen == "" {
		c.Listen = ":8081"
	}
	if c.StateDir == "" {
		c.StateDir = "/var/lib/rhizome-cloud"
	}
	if c.ArtifactsDir == "" {
		c.ArtifactsDir = "/usr/local/lib/rhizome-cloud"
	}
	seed, err := base64.StdEncoding.DecodeString(c.IssuerSeedB64)
	if err != nil || len(seed) != 32 {
		return config{}, errors.New("issuer_seed_b64 must be a 32-byte base64 seed")
	}
	if c.Run == "" || c.Bucket == "" || c.PCR0 == "" || c.BundleDigest == "" || c.IssuerRoleARN == "" || c.AssignmentsTable == "" || len(c.VaultKeys) == 0 {
		return config{}, errors.New("run, bucket, pcr0, bundle_digest, issuer_role_arn, assignments_table, and vault_keys are required")
	}
	return c, nil
}

func override(dst *string, env string) {
	if v := os.Getenv(env); v != "" {
		*dst = v
	}
}

func run(ctx context.Context, c config) error {
	seed, err := base64.StdEncoding.DecodeString(c.IssuerSeedB64)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		return err
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(c.Region))
	if err != nil {
		return err
	}
	clients, err := attestation.NewAWSClients(awsCfg, nil)
	if err != nil {
		return err
	}
	stateFile := filepath.Join(c.StateDir, "wrapped-revisions.json")
	envAuth, err := rpc.NewKMSEnvelopeAuthority(clients, c.Run, c.PCR0, c.IssuerRoleARN, c.VaultKeys, stateFile)
	if err != nil {
		return err
	}
	assignments, err := store.NewDynamoAssignmentStore(dynamodb.NewFromConfig(awsCfg), c.AssignmentsTable)
	if err != nil {
		return err
	}

	var pipe *gitPipeline
	var webhookHandler http.Handler
	if len(c.Vaults) > 0 && c.GitHubAppID > 0 && c.GitHubAppKeyPEM != "" {
		pipe, err = newGitPipeline(c, assignments)
		if err != nil {
			return err
		}
		defer pipe.Close()
		webhookHandler = pipe.WebhookHandler()
	}

	srv, err := publisher.New(publisher.Config{
		Run:                c.Run,
		BundleDigest:       c.BundleDigest,
		InternalAuthSecret: c.InternalAuthSecret,
		WebhookHandler:     webhookHandler,
		IssuerPriv:         ed25519.NewKeyFromSeed(seed),
		Assignments:        assignments,
		Envelopes:          envAuth,
		Objects:            &rpc.S3ObjectStore{Client: s3.NewFromConfig(awsCfg), Bucket: c.Bucket},
	})
	if err != nil {
		return err
	}

	if pipe != nil {
		pipe.Attach(srv)
		go pipe.RunSyncLoop(ctx)
	}

	httpSrv := &http.Server{
		Addr:              c.Listen,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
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
