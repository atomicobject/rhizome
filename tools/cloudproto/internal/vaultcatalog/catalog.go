// Package vaultcatalog stores private AO vault memberships. The controller
// independently authorizes every read against the current publication.
package vaultcatalog

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type Config struct {
	Dir      string
	Key      [32]byte
	GitHub   ghsource.Config
	Prepared []hosted.Binding
}

type Repository struct {
	ID            int64  `json:"id"`
	Path          string `json:"path"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"defaultBranch"`
}

type Vault struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Path    string         `json:"path"`
	Branch  string         `json:"branch"`
	Chat    bool           `json:"chat"`
	Binding hosted.Binding `json:"-"`
	Epoch   int64          `json:"-"`
}

type Catalog struct {
	db       *sql.DB
	aead     cipher.AEAD
	indexKey []byte
	pinKey   []byte
	github   *ghsource.Discovery
	allowed  map[int64]bool
	prepared map[hosted.Binding]bool
}

func New(cfg Config) (*Catalog, error) {
	if cfg.GitHub.UserLinks == nil || len(cfg.Prepared) == 0 || cfg.Key == [32]byte{} {
		return nil, hosted.ErrDenied
	}
	allowed := make(map[int64]bool, len(cfg.Prepared))
	prepared := make(map[hosted.Binding]bool, len(cfg.Prepared))
	for _, b := range cfg.Prepared {
		if ghsource.ValidateBinding(b) != nil || prepared[b] {
			return nil, hosted.ErrDenied
		}
		allowed[b.RepoID] = true
		prepared[b] = true
	}
	github, err := ghsource.NewDiscovery(cfg.GitHub)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	c := &Catalog{github: github, allowed: allowed, prepared: prepared}
	if err = c.initStore(cfg.Dir, cfg.Key); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Catalog) Close() error { return c.db.Close() }

func (c *Catalog) Source(binding hosted.Binding) (hosted.Source, error) {
	if !c.prepared[binding] {
		return nil, hosted.ErrDenied
	}
	if err := c.checkEnrollment(context.Background(), nil, binding); err != nil {
		return nil, err
	}
	src, err := c.github.Source(binding)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	return src, nil
}

func githubError(err error) error {
	if errors.Is(err, ghsource.ErrUnavailable) {
		return hosted.ErrStale
	}
	return hosted.ErrDenied
}

func (c *Catalog) Repositories(ctx context.Context, subject string) ([]Repository, error) {
	link, err := c.github.Link(subject)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	repos, err := c.github.Repositories(ctx, subject, link, c.allowed)
	if err != nil {
		return nil, githubError(err)
	}
	out := make([]Repository, 0, len(repos))
	for _, r := range repos {
		enrolled := false
		for b := range c.prepared {
			if b.RepoID == r.Binding.RepoID && b.OwnerID == r.Binding.OwnerID && b.InstallationID == r.Binding.InstallationID {
				enrolled = true
				break
			}
		}
		if !enrolled {
			continue
		}
		if err = c.checkEnrollment(ctx, nil, r.Binding); err == hosted.ErrDenied {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, Repository{ID: r.Binding.RepoID, Path: r.Path, Private: r.Private, DefaultBranch: r.Binding.Branch})
	}
	if !c.current(subject, link) {
		return nil, hosted.ErrDenied
	}
	return out, nil
}

func (c *Catalog) Branches(ctx context.Context, subject string, repoID int64) ([]string, error) {
	link, err := c.github.Link(subject)
	if err != nil || !c.allowed[repoID] {
		return nil, hosted.ErrDenied
	}
	names, binding, err := c.github.Branches(ctx, subject, link, repoID)
	if err != nil {
		return nil, githubError(err)
	}
	if err = c.checkEnrollment(ctx, nil, binding); err != nil {
		return nil, err
	}
	if !c.current(subject, link) {
		return nil, hosted.ErrDenied
	}
	return slices.DeleteFunc(names, func(branch string) bool {
		binding.Branch = branch
		return !c.prepared[binding]
	}), nil
}

func (c *Catalog) prove(ctx context.Context, subject string, link hosted.Link, b hosted.Binding) error {
	src, err := c.Source(b)
	if err != nil {
		return err
	}
	tip, err := src.Tip(ctx)
	if err != nil {
		return githubError(err)
	}
	if err = src.Authorize(ctx, subject, tip, link); err != nil {
		return githubError(err)
	}
	return nil
}

func (c *Catalog) Add(ctx context.Context, subject string, repoID int64, branch, name string) (Vault, error) {
	link, err := c.github.Link(subject)
	if err != nil || !c.allowed[repoID] || !utf8.ValidString(branch) || ghsource.ValidateBranch(branch) != nil {
		return Vault{}, hosted.ErrDenied
	}
	if !utf8.ValidString(name) || len(name) > 256 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return Vault{}, hosted.ErrDenied
	}
	repos, err := c.github.Repositories(ctx, subject, link, map[int64]bool{repoID: true})
	if err != nil {
		return Vault{}, githubError(err)
	}
	if len(repos) != 1 {
		return Vault{}, hosted.ErrDenied
	}
	repo := repos[0]
	b := repo.Binding
	b.Branch = branch
	if err = c.prove(ctx, subject, link, b); err != nil {
		return Vault{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = repo.Path
	}
	v := Vault{ID: ghsource.BindingOpaqueKey(b), Name: name, Path: repo.Path, Branch: branch, Binding: b}
	return c.change(ctx, subject, link, v.ID, func(old Vault) (Vault, error) {
		if old.ID != "" {
			return old, nil
		}
		return v, nil
	})
}

func (c *Catalog) List(ctx context.Context, subject string) ([]Vault, error) {
	link, err := c.github.Link(subject)
	if err != nil {
		return nil, hosted.ErrDenied
	}
	saved, err := c.read(ctx, c.db, subject, link)
	if err != nil {
		return nil, err
	}
	out := make([]Vault, 0, len(saved))
	for _, v := range saved {
		if err = c.prove(ctx, subject, link, v.Binding); err == hosted.ErrDenied {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	latest, err := c.read(ctx, c.db, subject, link)
	if err != nil {
		return nil, err
	}
	if !c.current(subject, link) {
		return nil, hosted.ErrDenied
	}
	if !maps.Equal(saved, latest) {
		return nil, hosted.ErrStale
	}
	slices.SortFunc(out, func(a, b Vault) int {
		if a.Name == b.Name {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// Get checks only local membership and the current link. It grants no GitHub access.
func (c *Catalog) Get(ctx context.Context, subject, id string) (Vault, error) {
	link, err := c.github.Link(subject)
	if err != nil {
		return Vault{}, hosted.ErrDenied
	}
	return c.get(ctx, subject, id, link)
}

func (c *Catalog) get(ctx context.Context, subject, id string, link hosted.Link) (Vault, error) {
	saved, err := c.read(ctx, c.db, subject, link)
	if err != nil {
		return Vault{}, err
	}
	if !c.current(subject, link) {
		return Vault{}, hosted.ErrDenied
	}
	v, ok := saved[id]
	if !ok || !c.prepared[v.Binding] {
		return Vault{}, hosted.ErrRemoved
	}
	return v, nil
}

func (c *Catalog) current(subject string, expected hosted.Link) bool {
	link, err := c.github.Link(subject)
	return err == nil && link == expected
}

func (c *Catalog) Remove(ctx context.Context, subject, id string) error {
	link, err := c.github.Link(subject)
	if err != nil {
		return hosted.ErrDenied
	}
	_, err = c.change(ctx, subject, link, id, func(old Vault) (Vault, error) {
		if old.ID == "" || !c.prepared[old.Binding] {
			return Vault{}, hosted.ErrRemoved
		}
		return Vault{}, nil
	})
	return err
}

func (c *Catalog) Consent(ctx context.Context, subject, id string, enabled bool) (Vault, error) {
	link, err := c.github.Link(subject)
	if err != nil {
		return Vault{}, hosted.ErrDenied
	}
	v, err := c.get(ctx, subject, id, link)
	if err != nil {
		return Vault{}, err
	}
	if enabled {
		if err = c.prove(ctx, subject, link, v.Binding); err != nil {
			return Vault{}, err
		}
	}
	return c.change(ctx, subject, link, id, func(old Vault) (Vault, error) {
		if old.Epoch != v.Epoch {
			return Vault{}, hosted.ErrStale
		}
		old.Chat = enabled
		return old, nil
	})
}
