package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	gitpub "github.com/atomicobject/rhizome/tools/cloudproto/internal/publisher"
)

type vaultPipeline struct {
	id       string
	binding  hosted.Binding
	source   hosted.Source
	hook     *ingress.Handler
	dir      string
	mirror   string
	mu       sync.Mutex
	pub      *gitpub.Publisher
	manifest []hosted.Entry
}

type gitPipeline struct {
	cfg           config
	edge          wire.EdgeGuard
	hasEdge       bool
	webhookSecret []byte
	assignments   store.AssignmentStore
	srv           *publisher.Server
	vaults        map[string]*vaultPipeline
	trigger       chan string
}

func newGitPipeline(c config, assignments store.AssignmentStore) (*gitPipeline, error) {
	appCreds, err := ghsource.NewAppCredentials(c.GitHubAppID, []byte(c.GitHubAppKeyPEM), 0)
	if err != nil {
		return nil, err
	}
	gp := &gitPipeline{
		cfg:           c,
		webhookSecret: []byte(c.WebhookSecret),
		assignments:   assignments,
		vaults:        make(map[string]*vaultPipeline, len(c.Vaults)),
		trigger:       make(chan string, 64),
	}
	if c.Origin != "" {
		edge, err := wire.NewEdgeGuard(c.Origin, c.OriginVerifySecret)
		if err != nil {
			return nil, err
		}
		gp.edge = edge
		gp.hasEdge = true
	}
	for _, b := range c.Vaults {
		if err := ghsource.ValidateBinding(b); err != nil {
			return nil, err
		}
		id := ghsource.BindingOpaqueKey(b)
		src, err := ghsource.NewClient(ghsource.Config{Binding: b, AppCredentials: appCreds})
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(c.StateDir, "vaults", id)
		vp := &vaultPipeline{
			id:      id,
			binding: b,
			source:  src,
			dir:     dir,
			mirror:  filepath.Join(dir, "origin.git"),
		}
		if len(gp.webhookSecret) >= 32 {
			vaultID := id
			hook, err := ingress.NewWithConfig(ingress.Config{
				Binding: b,
				Secret:  gp.webhookSecret,
				Enqueue: func(_ context.Context, d hosted.Delivery) error {
					if d.Scope == hosted.InvalidateBinding {
						_ = gp.assignments.DeleteAssignment(context.Background(), vaultID)
					}
					select {
					case gp.trigger <- vaultID:
					default:
					}
					return nil
				},
			})
			if err != nil {
				return nil, err
			}
			vp.hook = hook
		}
		gp.vaults[id] = vp
	}
	return gp, nil
}

func (gp *gitPipeline) Attach(srv *publisher.Server) {
	gp.srv = srv
}

func (gp *gitPipeline) Close() {
	for _, vp := range gp.vaults {
		vp.mu.Lock()
		if vp.pub != nil {
			_ = vp.pub.Close()
			vp.pub = nil
		}
		vp.mu.Unlock()
	}
}

func (gp *gitPipeline) RunSyncLoop(ctx context.Context) {
	for id := range gp.vaults {
		if err := gp.syncVault(ctx, id); err != nil {
			log.Printf("cloudpublisher initial sync %s: %v", id, err)
		}
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-gp.trigger:
			if err := gp.syncVault(ctx, id); err != nil {
				log.Printf("cloudpublisher webhook sync %s: %v", id, err)
			}
		case <-ticker.C:
			for id := range gp.vaults {
				if err := gp.syncVault(ctx, id); err != nil {
					log.Printf("cloudpublisher periodic sync %s: %v", id, err)
				}
			}
		}
	}
}

func (gp *gitPipeline) syncVault(ctx context.Context, vaultID string) error {
	vp := gp.vaults[vaultID]
	if vp == nil || gp.srv == nil {
		return nil
	}
	vp.mu.Lock()
	defer vp.mu.Unlock()

	tip, err := vp.source.Tip(ctx)
	if err != nil {
		return fmt.Errorf("tip: %w", err)
	}
	var nextGen uint64 = 1
	if existing, err := gp.assignments.GetRevision(ctx, vaultID); err == nil {
		if existing.Revision == tip {
			return nil
		}
		nextGen = existing.Generation + 1
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}

	if err := os.MkdirAll(vp.dir, 0o700); err != nil {
		return err
	}
	if err := vp.source.Fetch(ctx, vp.mirror, tip); err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	if vp.pub == nil {
		pub, err := gitpub.New(filepath.Join(vp.dir, "work"), vp.mirror, vp.binding.Branch, gp.cfg.ArtifactsDir, vaultID)
		if err != nil {
			return fmt.Errorf("publisher init: %w", err)
		}
		vp.pub = pub
		vp.manifest = loadManifest(filepath.Join(vp.dir, "manifest.json"))
	}
	snap, err := vp.pub.Build(ctx, tip, vp.manifest)
	if err != nil {
		return fmt.Errorf("build snapshot: %w", err)
	}
	if _, err := gp.srv.PublishRevision(ctx, vaultID, snap.Revision, nextGen, snap.Key, snap.Ciphertext); err != nil {
		return fmt.Errorf("publish revision: %w", err)
	}
	vp.manifest = snap.Manifest
	saveManifest(filepath.Join(vp.dir, "manifest.json"), snap.Manifest)
	return nil
}

func (gp *gitPipeline) WebhookHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gp.hasEdge && !gp.edge.ValidateRequest(r) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if len(gp.webhookSecret) < 32 {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ingress.DefaultMaxBodyBytes))
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if !ingress.Authentic(gp.webhookSecret, r.Header, body) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		for _, vp := range gp.vaults {
			if vp.hook == nil {
				continue
			}
			_ = vp.hook.Handle(r.Context(), r.Header, body)
		}
		w.WriteHeader(http.StatusAccepted)
	})
}

func loadManifest(path string) []hosted.Entry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var entries []hosted.Entry
	if json.Unmarshal(raw, &entries) != nil {
		return nil
	}
	return entries
}

func saveManifest(path string, entries []hosted.Entry) {
	raw, err := json.Marshal(entries)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}
