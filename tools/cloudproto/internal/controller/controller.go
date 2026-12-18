package controller

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

type Policy func(ctx context.Context, subject, vault, operation string) error
type Envelopes func(ctx context.Context, assignment *hosted.Assignment, key [32]byte) error

type Config struct {
	// WrappingKey is required for hosted use. Local fixtures use a generated key.
	WrappingKey              *[32]byte
	Root, Mirror, Vault, Run string
	Binding                  hosted.Binding
	Source                   hosted.Source
	Publisher                hosted.Publisher
	Pool                     hosted.Pool
	Policy                   Policy
	Envelopes                Envelopes
	Now                      func() time.Time
	Idle, Recent, Interval   time.Duration
}

type Controller struct {
	mu                     sync.Mutex
	j                      *journal
	current                version
	active                 hosted.Claim
	labels                 map[string]string
	allowed                map[string]permission
	checking               map[ticket]chan struct{}
	users                  map[string]hosted.Link
	epoch                  map[string]int64
	blocked                map[string]bool
	visits                 map[string]time.Time
	closed                 bool
	syncAt                 time.Time
	build, wake            chan struct{}
	stop                   context.CancelFunc
	worker                 sync.WaitGroup
	source                 hosted.Source
	publisher              hosted.Publisher
	pool                   hosted.Pool
	policy                 Policy
	envelopes              Envelopes
	now                    func() time.Time
	idle, recent, interval time.Duration
	vault, run, mirror     string
}

func New(cfg Config) (*Controller, error) {
	b := cfg.Binding
	if cfg.Source == nil || cfg.Source.Binding() != b || cfg.Publisher == nil || cfg.Policy == nil || cfg.Envelopes == nil || cfg.Pool == nil || cfg.Vault == "" || cfg.Run == "" || b.InstallationID <= 0 || b.OwnerID <= 0 || b.RepoID <= 0 || b.Branch == "" {
		return nil, hosted.ErrDenied
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Idle <= 0 {
		cfg.Idle = 15 * time.Minute
	}
	if cfg.Recent <= 0 {
		cfg.Recent = time.Hour
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Minute
	}
	id, err := json.Marshal(struct {
		Vault   string
		Binding hosted.Binding
	}{cfg.Vault, b})
	if err != nil {
		return nil, err
	}
	j, v, err := openJournal(cfg.Root, string(id), cfg.WrappingKey)
	if err != nil {
		return nil, err
	}
	c := &Controller{j: j, current: v, source: cfg.Source, publisher: cfg.Publisher, pool: cfg.Pool,
		policy: cfg.Policy, envelopes: cfg.Envelopes, now: cfg.Now, idle: cfg.Idle, recent: cfg.Recent, interval: cfg.Interval,
		vault: cfg.Vault, run: cfg.Run, mirror: cfg.Mirror, build: make(chan struct{}, 1), wake: make(chan struct{}, 1),
		users: make(map[string]hosted.Link), epoch: make(map[string]int64), blocked: make(map[string]bool),
		allowed: make(map[string]permission), checking: make(map[ticket]chan struct{}), visits: make(map[string]time.Time)}
	if err = c.loadSubjects(); err != nil {
		_ = j.close()
		return nil, err
	}
	return c, nil
}

func (c *Controller) loadSubjects() error {
	rows, err := c.j.db.Query("SELECT subject,epoch,0 FROM subjects UNION ALL SELECT subject,0,1 FROM blocked")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var subject string
		var epoch int64
		var blocked bool
		if err = rows.Scan(&subject, &epoch, &blocked); err != nil {
			return err
		}
		if blocked {
			c.blocked[subject] = true
		} else {
			c.epoch[subject] = epoch
		}
	}
	return rows.Err()
}

func (c *Controller) detachLocked(reason string, rewrite bool) hosted.Claim {
	c.current.fence++
	if rewrite {
		c.current.lineage++
	}
	c.current.lease = ""
	c.current.Stale = true
	c.current.Reason = reason
	clear(c.allowed)
	old := c.active
	c.active = nil
	c.labels = nil
	return old
}

func (c *Controller) retire(expected hosted.Claim, reason string, rewrite bool) error {
	c.mu.Lock()
	if c.closed || c.active != expected {
		c.mu.Unlock()
		return hosted.ErrStale
	}
	_, err := c.j.db.Exec("UPDATE binding SET lease='',pending='',reason=?,fence=fence+1,lineage=lineage+?,dirty=dirty+1", reason, rewrite)
	old := c.detachLocked(reason, rewrite)
	c.mu.Unlock()
	if old != nil {
		return errors.Join(err, old.Release())
	}
	return err
}

func (c *Controller) currentClaim() hosted.Claim {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}

func (c *Controller) Changed(subject string, previous hosted.Status) bool {
	t, err := c.ticket(subject)
	if err != nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active == nil || c.current.Status != previous || !c.allowed[subject].valid(t, c.now())
}

func (c *Controller) Status(ctx context.Context, subject string) (hosted.Status, error) {
	active := c.currentClaim()
	if active != nil && !active.Healthy() {
		if err := c.retire(active, "host_lost", false); err != nil {
			return hosted.Status{}, err
		}
		active = nil
	}
	if active == nil {
		if err := c.refresh(ctx, subject, open); err != nil {
			return hosted.Status{}, err
		}
	}
	t, err := c.ticket(subject)
	if err != nil {
		return hosted.Status{}, err
	}
	if t.base.lease == "" {
		return hosted.Status{}, hosted.ErrStale
	}
	if err = c.check(ctx, t, "read", t.base.Revision, true); err != nil {
		return hosted.Status{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err = c.validLocked(t); err != nil {
		return hosted.Status{}, err
	}
	if c.current != t.base || !c.allowed[subject].valid(t, c.now()) {
		return hosted.Status{}, hosted.ErrStale
	}
	c.visits[subject] = c.now()
	return c.current.Status, nil
}

func (c *Controller) request(ctx context.Context, subject string, generation int64, op, value string) (hosted.Reply, error) {
	t, err := c.ticket(subject)
	if err != nil {
		return hosted.Reply{}, err
	}
	active := c.currentClaim()
	if active == nil || t.base.Generation != generation || t.base.lease == "" {
		return hosted.Reply{}, hosted.ErrStale
	}
	if !active.Healthy() {
		_ = c.retire(active, "host_lost", false)
		return hosted.Reply{}, hosted.ErrStale
	}
	checks := 0
	reply, err := active.Guest().Request(ctx, subject, op, value, func(ctx context.Context) error {
		if err := c.check(ctx, t, op, t.base.Revision, true); err != nil {
			return err
		}
		checks++
		return nil
	})
	if errors.Is(err, hosted.ErrDisconnected) || !active.Healthy() {
		_ = c.retire(active, "disconnected", false)
		return hosted.Reply{}, hosted.ErrStale
	}
	if err != nil {
		return hosted.Reply{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err = c.validLocked(t); err != nil {
		return hosted.Reply{}, err
	}
	if checks < 2 || !c.allowed[subject].valid(t, c.now()) {
		return hosted.Reply{}, hosted.ErrDenied
	}
	if c.active != active || ctx.Err() != nil {
		return hosted.Reply{}, hosted.ErrStale
	}
	c.visits[subject] = c.now()
	return reply, nil
}

func (c *Controller) Browse(ctx context.Context, subject string, generation int64, offset int) (readerwire.BrowsePage, error) {
	var page readerwire.BrowsePage
	reply, err := c.request(ctx, subject, generation, readerwire.ActionBrowse, strconv.Itoa(offset))
	if err != nil {
		return page, err
	}
	if err = json.Unmarshal(reply.Body, &page); err != nil {
		return page, hosted.ErrDenied
	}
	return page, nil
}

func (c *Controller) Search(ctx context.Context, subject string, generation int64, query string) ([]string, error) {
	reply, err := c.request(ctx, subject, generation, "search", query)
	return reply.Handles, err
}
func (c *Controller) Read(ctx context.Context, subject string, generation int64, handle string) ([]byte, error) {
	reply, err := c.request(ctx, subject, generation, "read", handle)
	return reply.Body, err
}
func (c *Controller) Label(generation int64, stable string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current.Generation != generation {
		return ""
	}
	return strings.TrimPrefix(c.labels[stable], "notes/")
}

func (c *Controller) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	if c.stop != nil {
		c.stop()
	}
	old := c.detachLocked("closed", false)
	c.mu.Unlock()
	c.worker.Wait()
	c.build <- struct{}{}
	defer func() { <-c.build }()
	var err error
	if old != nil {
		err = old.Release()
	}
	return errors.Join(err, c.publisher.Close(), c.j.close())
}
