// Command cloudserver serves the AO alpha on prepared Nitro infrastructure.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/modelbroker"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudapp"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

func main() {
	path := flag.String("config", "", "absolute path to private settings JSON")
	check := flag.Bool("check", false, "validate local configuration only")
	flag.Parse()
	c, err := load(*path)
	if err != nil || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(2)
	}
	if *check {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, c); err != nil {
		fmt.Fprintln(os.Stderr, "cloud service failed, verify configuration and reconcile the reader ledger before restarting")
		os.Exit(1)
	}
}

func run(ctx context.Context, c *runtimeConfig) (result error) {
	auth, err := cloudauth.New(cloudauth.Config{
		Origin: c.Origin, Dir: filepath.Join(c.Root, "identity"), Key: c.authKey,
		GoogleClientID: c.GoogleClientID, GoogleClientSecret: c.GoogleClientSecret,
		GitHubClientID: c.GitHubClientID, GitHubClientSecret: c.GitHubClientSecret,
	})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, auth.Close()) }()
	catalog, err := vaultcatalog.New(vaultcatalog.Config{
		Dir: filepath.Join(c.Root, "vaults"), Key: c.catalogKey, Prepared: c.prepared,
		GitHub: ghsource.Config{AppCredentials: c.app, UserLinks: func(subject string) (ghsource.UserLink, bool, error) {
			link, err := auth.Link(subject)
			return link, err == nil, err
		}},
	})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, catalog.Close()) }()
	assets, err := os.OpenRoot(c.Assets)
	if err != nil {
		return err
	}
	defer assets.Close()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"))
	if err != nil {
		return err
	}
	var broker modelcall.Client
	if c.Broker != nil {
		broker, err = modelbroker.NewClient(c.Broker.AliasARN, c.issuer, lambda.NewFromConfig(cfg), c.Broker.AuthorityTable, dynamodb.NewFromConfig(cfg))
		if err != nil {
			return err
		}
	}
	start, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	rt, err := nitropool.New(start, cfg, c.Nitro)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, rt.Pool.Close()) }()
	readers, err := cloudapp.NewRegistry(ctx, cloudapp.ReaderConfig{
		Directory: catalog, Root: filepath.Join(c.Root, "readers"), Artifacts: c.Artifacts, Run: c.Nitro.Run, Key: c.readerKey,
		WebhookSecret: []byte(c.WebhookSecret), Pool: rt.Pool, Envelopes: rt.Envelopes, Limit: len(c.prepared),
	})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, readers.Close()) }()
	app, err := cloudapp.New(cloudapp.Config{Origin: c.Origin, Assets: assets.FS(), Accounts: auth, Catalog: catalog, Readers: readers, Model: broker})
	if err != nil {
		return err
	}
	return serve(ctx, c, app)
}

func serve(ctx context.Context, c *runtimeConfig, handler http.Handler) error {
	srv := &http.Server{
		Handler: handler, Addr: c.Listen, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		IdleTimeout: time.Minute, WriteTimeout: 4 * time.Minute, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
		TLSConfig:   &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{c.cert}},
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServeTLS("", "") }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		timeout, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(timeout); err != nil {
			return errors.Join(err, srv.Close())
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
