package ghsource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

// Discovery uses the same pinned transport and link resolver as bound sources.
type Discovery struct {
	api *Client
	cfg Config
}

type Repository struct {
	Binding hosted.Binding // Branch is the current default.
	Path    string
	Private bool
}

func NewDiscovery(cfg Config) (*Discovery, error) {
	cfg.Binding = hosted.Binding{}
	api, err := newClient(cfg)
	if err != nil {
		return nil, err
	}
	cfg.HTTPClient = api.httpClient
	cfg.GitBin = api.gitBin
	return &Discovery{api: api, cfg: cfg}, nil
}

func (d *Discovery) Link(subject string) (hosted.Link, error) { return d.api.Link(subject) }

func (d *Discovery) Source(b hosted.Binding) (*Client, error) {
	cfg := d.cfg
	cfg.Binding = b
	return NewClient(cfg)
}

// Repositories starts from the user's App grants. Never probe an operator's
// enrollment list with a user token to find out which IDs exist.
func (d *Discovery) Repositories(ctx context.Context, subject string, link hosted.Link, allowed map[int64]bool) ([]Repository, error) {
	u, err := d.api.resolveAndMatchLink(subject, link)
	if err != nil {
		return nil, err
	}
	if err = d.api.verifyUserIdentity(ctx, u); err != nil {
		return nil, err
	}
	installs, err := d.api.pages(ctx, u.UserToken, "/user/installations", "installations")
	if err != nil {
		return nil, err
	}
	found := make(map[int64]Repository)
	for _, inst := range installs {
		app, _ := strictInt64(inst["app_id"])
		id, _ := strictInt64(inst["id"])
		account, _ := asObject(inst["account"])
		owner, _ := strictInt64(account["id"])
		if id <= 0 || owner <= 0 || app != d.api.appCreds.AppID() || inst["suspended_at"] != nil || requireExactContentsRead(inst["permissions"], "installation", true) != nil {
			continue
		}
		path := fmt.Sprintf("/user/installations/%d/repositories", id)
		repos, err := d.api.pages(ctx, u.UserToken, path, "repositories")
		if err != nil {
			return nil, err
		}
		for _, raw := range repos {
			repoID, _ := strictInt64(raw["id"])
			o, _ := asObject(raw["owner"])
			ownerID, _ := strictInt64(o["id"])
			if !allowed[repoID] || repoID <= 0 || ownerID != owner {
				continue
			}
			if raw["disabled"] != nil && raw["disabled"] != false {
				continue
			}
			if perms, present := raw["permissions"]; present {
				grants, _ := asObject(perms)
				if grants["pull"] != true {
					continue
				}
			}
			if prev, ok := found[repoID]; ok {
				if prev.Binding.InstallationID != id || prev.Binding.OwnerID != owner {
					return nil, ErrBinding
				}
				continue
			}
			b := hosted.Binding{InstallationID: id, OwnerID: owner, RepoID: repoID}
			repo, err := d.repository(ctx, u.UserToken, b)
			if errors.Is(err, ErrUnavailable) {
				return nil, err
			}
			if err != nil {
				continue
			}
			found[repoID] = repo
		}
	}
	if _, err = d.api.resolveAndMatchLink(subject, link); err != nil {
		return nil, err
	}
	out := make([]Repository, 0, len(found))
	for _, repo := range found {
		out = append(out, repo)
	}
	slices.SortFunc(out, func(a, b Repository) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func (d *Discovery) repository(ctx context.Context, userToken string, b hosted.Binding) (Repository, error) {
	// The installation listing may contain only a minimal repository object.
	cfg := d.cfg
	cfg.Binding = b
	c, err := newClient(cfg)
	if err != nil {
		return Repository{}, err
	}
	user, err := c.fetchAndVerifyRepo(ctx, userToken, "discovery", true)
	if err != nil {
		return Repository{}, err
	}
	path, _ := asString(user["full_name"])
	private, ok := user["private"].(bool)
	b.Branch, _ = asString(user["default_branch"])
	if !ok || validateFullName(path) != nil || ValidateBinding(b) != nil {
		return Repository{}, ErrBinding
	}
	inst, err := c.verifyInstallation(ctx, "discovery")
	if err != nil {
		return Repository{}, err
	}
	if err = requireExactContentsRead(inst["permissions"], "installation", true); err != nil {
		return Repository{}, err
	}
	token, err := c.acquireInstallationToken(ctx, "discovery")
	if err != nil {
		return Repository{}, err
	}
	app, err := c.fetchAndVerifyRepo(ctx, token, "discovery", false)
	if err != nil {
		return Repository{}, err
	}
	if app["full_name"] != path || app["private"] != private || app["default_branch"] != b.Branch {
		return Repository{}, ErrBinding
	}
	return Repository{Binding: b, Path: path, Private: private}, nil
}

func (d *Discovery) Branches(ctx context.Context, subject string, link hosted.Link, repoID int64) ([]string, hosted.Binding, error) {
	repos, err := d.Repositories(ctx, subject, link, map[int64]bool{repoID: true})
	if err != nil {
		return nil, hosted.Binding{}, err
	}
	if len(repos) != 1 {
		return nil, hosted.Binding{}, hosted.ErrDenied
	}
	u, err := d.api.resolveAndMatchLink(subject, link)
	if err != nil {
		return nil, hosted.Binding{}, err
	}
	items, err := d.api.pages(ctx, u.UserToken, fmt.Sprintf("/repositories/%d/branches", repoID), "")
	if err != nil {
		return nil, hosted.Binding{}, err
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		name, _ := asString(item["name"])
		commit, _ := asObject(item["commit"])
		sha, _ := asString(commit["sha"])
		if ValidateBranch(name) != nil || ValidateSHA(sha) != nil {
			return nil, hosted.Binding{}, ErrBinding
		}
		names = append(names, name)
	}
	if _, err = d.api.resolveAndMatchLink(subject, link); err != nil {
		return nil, hosted.Binding{}, err
	}
	slices.Sort(names)
	return slices.Compact(names), repos[0].Binding, nil
}

func (c *Client) pages(ctx context.Context, token, path, field string) ([]map[string]any, error) {
	var items []map[string]any
	next := path + "?per_page=100"
	for page := 1; next != ""; page++ {
		if page > c.maxInstallPages {
			return nil, ErrUnavailable
		}
		resp, payload, err := c.apiJSON(ctx, http.MethodGet, next, token, "discovery", "GET "+path, nil, http.StatusOK)
		if err != nil {
			return nil, err
		}
		if field != "" {
			obj, _ := asObject(payload)
			payload = obj[field]
		}
		pageItems, ok := payload.([]any)
		if !ok || len(pageItems) > 100 {
			return nil, ErrBinding
		}
		for _, raw := range pageItems {
			item, ok := asObject(raw)
			if !ok {
				return nil, ErrBinding
			}
			items = append(items, item)
		}
		next, err = c.parseSafeNextLink(strings.Join(resp.Header.Values("Link"), ","), path)
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}
