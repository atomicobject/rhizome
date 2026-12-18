// Command cloudpublisher runs the separated Publisher and Key Issuer authority
// on a private EC2 instance with encrypted EBS. It verifies Nitro attestations,
// performs KMS Decrypt(Recipient) for per-vault keys, publishes attested
// assignments to DynamoDB, and seals snapshots to S3.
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
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type config struct {
	Listen             string            `json:"listen"`
	Region             string            `json:"region"`
	Run                string            `json:"run"`
	Bucket             string            `json:"bucket"`
	PCR0               string            `json:"pcr0"`
	BundleDigest       string            `json:"bundle_digest"`
	IssuerRoleARN      string            `json:"issuer_role_arn"`
	AssignmentsTable   string            `json:"assignments_table"`
	InternalAuthSecret string            `json:"internal_auth_secret"`
	IssuerSeedB64      string            `json:"issuer_seed_b64"`
	VaultKeys          map[string]string `json:"vault_keys"`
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
	if env := os.Getenv("RHIZOME_CLOUD_PUBLISHER_CONFIG"); env != "" {
		raw = []byte(env)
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
	if v := os.Getenv("INTERNAL_AUTH_SECRET"); v != "" {
		c.InternalAuthSecret = v
	}
	if v := os.Getenv("ISSUER_SEED_B64"); v != "" {
		c.IssuerSeedB64 = v
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Listen == "" {
		c.Listen = ":8081"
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

func run(ctx context.Context, c config) error {
	seed, err := base64.StdEncoding.DecodeString(c.IssuerSeedB64)
	if err != nil {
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
	envAuth, err := rpc.NewKMSEnvelopeAuthority(clients, c.Run, c.PCR0, c.IssuerRoleARN, c.VaultKeys)
	if err != nil {
		return err
	}
	assignments, err := store.NewDynamoAssignmentStore(dynamodb.NewFromConfig(awsCfg), c.AssignmentsTable)
	if err != nil {
		return err
	}
	srv, err := publisher.New(publisher.Config{
		Run:                c.Run,
		BundleDigest:       c.BundleDigest,
		InternalAuthSecret: c.InternalAuthSecret,
		IssuerPriv:         ed25519.NewKeyFromSeed(seed),
		Assignments:        assignments,
		Envelopes:          envAuth,
		Objects:            &rpc.S3ObjectStore{Client: s3.NewFromConfig(awsCfg), Bucket: c.Bucket},
	})
	if err != nil {
		return err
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
