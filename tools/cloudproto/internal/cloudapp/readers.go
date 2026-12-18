package cloudapp

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controller"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

type Directory interface {
	Get(context.Context, string, string) (vaultcatalog.Vault, error)
	Source(hosted.Binding) (hosted.Source, error)
}

type ReaderConfig struct {
	Directory            Directory
	Root, Artifacts, Run string
	Key                  [32]byte
	WebhookSecret        []byte
	Pool                 hosted.Pool
	Envelopes            controller.Envelopes
	Limit                int
}

type instance struct {
	binding    hosted.Binding
	ready      chan struct{}
	controller *controller.Controller
	hook       *ingress.Handler
	err        error
}

type Registry struct {
	cfg         ReaderConfig
	mu          sync.Mutex
	slots       map[string]*instance
	ctx         context.Context
	cancel      context.CancelFunc
	maintenance sync.WaitGroup
}

func NewRegistry(parent context.Context, cfg ReaderConfig) (*Registry, error) {
	if cfg.Directory == nil || !filepath.IsAbs(cfg.Root) || !filepath.IsAbs(cfg.Artifacts) || readerwire.ValidateLabel(cfg.Run) != nil ||
		cfg.Key == [32]byte{} || len(cfg.WebhookSecret) < 32 || cfg.Pool == nil || cfg.Envelopes == nil || cfg.Limit < 1 || cfg.Limit > 128 {
		return nil, errors.New("invalid reader configuration")
	}
	if err := os.MkdirAll(cfg.Root, 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(cfg.Root); err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("reader directory must be private")
	}
	ctx, cancel := context.WithCancel(parent)
	r := &Registry{cfg: cfg, slots: make(map[string]*instance), ctx: ctx, cancel: cancel}
	r.maintenance.Go(r.beforeFirstOpen)
	return r, nil
}

// Until the first controller takes over maintenance, refresh spares even if
// nobody connects for longer than the lifetime of a prebooted guest.
func (r *Registry) beforeFirstOpen() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-tick.C:
		}
		r.mu.Lock()
		for _, s := range r.slots {
			select {
			case <-s.ready:
				r.mu.Unlock()
				return
			default:
			}
		}
		r.mu.Unlock()
		_, _ = r.cfg.Pool.Maintain(r.ctx)
	}

}

// Publish each controller once. Concurrent first opens of different vaults do
// not wait on one another's GitHub API calls or git subprocesses.
func (r *Registry) Open(ctx context.Context, subject string, v vaultcatalog.Vault) (Reader, error) {
	if readerwire.ValidateLabel(v.ID) != nil {
		return nil, hosted.ErrDenied
	}
	r.mu.Lock()
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return nil, hosted.ErrDisconnected
	}
	if prev := r.slots[v.ID]; prev != nil {
		r.mu.Unlock()
		if prev.binding != v.Binding {
			return nil, hosted.ErrDenied
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-prev.ready:
			return prev.controller, prev.err
		}
	}
	if len(r.slots) >= r.cfg.Limit {
		r.mu.Unlock()
		return nil, hosted.ErrCapacity
	}
	slot := &instance{binding: v.Binding, ready: make(chan struct{})}
	r.slots[v.ID] = slot
	r.mu.Unlock()
	slot.err = r.initialize(ctx, slot, subject, v)
	r.mu.Lock()
	if slot.err != nil {
		delete(r.slots, v.ID)
	}
	close(slot.ready)
	r.mu.Unlock()
	return slot.controller, slot.err
}

func (r *Registry) initialize(ctx context.Context, slot *instance, subject string, v vaultcatalog.Vault) error {
	source, err := r.cfg.Directory.Source(v.Binding)
	if err != nil || source == nil || source.Binding() != v.Binding {
		return hosted.ErrDenied
	}
	policy := func(ctx context.Context, user, id, op string) error {
		if id != v.ID || (op != "read" && op != "search" && op != readerwire.ActionBrowse) {
			return hosted.ErrDenied
		}
		saved, err := r.cfg.Directory.Get(ctx, user, id)
		if err != nil || saved.Binding != v.Binding {
			return hosted.ErrDenied
		}
		return nil
	}
	if err = policy(ctx, subject, v.ID, "read"); err != nil {
		return err
	}
	// Publisher.New needs a populated bare mirror. Do not create the checkout
	// with an installation credential alone, even on recovery.
	link, err := source.Link(subject)
	if err != nil {
		return hosted.ErrDenied
	}
	tip, err := source.Tip(ctx)
	if err != nil || source.Authorize(ctx, subject, tip, link) != nil {
		return hosted.ErrDenied
	}
	dir := filepath.Join(r.cfg.Root, v.ID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return hosted.ErrDenied
	}
	mirror := filepath.Join(dir, "origin.git")
	if err = source.Fetch(ctx, mirror, tip); err != nil {
		return err
	}
	key, err := hkdf.Key(sha256.New, r.cfg.Key[:], nil, "rhizome-snapshot-v1/"+v.ID, 32)
	if err != nil {
		return err
	}
	defer clear(key)
	pub, err := publisher.New(filepath.Join(dir, "work"), mirror, v.Branch, r.cfg.Artifacts, v.ID)
	if err != nil {
		return err
	}
	c, err := controller.New(controller.Config{
		Root: filepath.Join(dir, "journal"), Mirror: mirror, Vault: v.ID, Run: r.cfg.Run, Binding: v.Binding,
		Source: source, Publisher: pub, Pool: r.cfg.Pool, Policy: policy, Envelopes: r.cfg.Envelopes, WrappingKey: (*[32]byte)(key),
	})
	if err != nil {
		return errors.Join(err, pub.Close())
	}
	hook, err := ingress.NewWithConfig(ingress.Config{Binding: v.Binding, Secret: r.cfg.WebhookSecret, Enqueue: c.Enqueue})
	if err == nil {
		err = c.Start(r.ctx)
	}
	if err != nil {
		return errors.Join(err, c.Close())
	}
	slot.hook, slot.controller = hook, c
	return nil
}

// Inactive vaults have no cached grants, and refresh on their next open.
// For active vaults, acknowledge only after delivery and invalidation commit.
func (r *Registry) Webhook(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, ingress.DefaultMaxBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	if !ingress.Authentic(r.cfg.WebhookSecret, req.Header, body) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	r.mu.Lock()
	var hooks []*ingress.Handler
	for _, s := range r.slots {
		select {
		case <-s.ready:
			hooks = append(hooks, s.hook)
		default:
			// No active grant exists while the initial mirror is being fetched.
		}
	}
	r.mu.Unlock()
	code := http.StatusNoContent
	for _, h := range hooks {
		status := h.Handle(req.Context(), req.Header, body)
		if status != http.StatusNoContent && code < 400 {
			code = status
		}
	}
	w.WriteHeader(code)
}

// Close after HTTP shutdown so requests can no longer open or use a controller.
func (r *Registry) Close() error {
	r.cancel()
	r.maintenance.Wait()
	r.mu.Lock()
	slots := r.slots
	r.slots = nil
	r.mu.Unlock()
	var err error
	for _, s := range slots {
		<-s.ready
		if s.controller != nil {
			err = errors.Join(err, s.controller.Close())
		}
	}
	return err
}
