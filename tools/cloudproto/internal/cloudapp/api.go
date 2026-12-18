package cloudapp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controller"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hostweb"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

type Reader interface {
	hosted.Backend
	Browse(context.Context, string, int64, int) (readerwire.BrowsePage, error)
	Turn(context.Context, string, int64, func(context.Context) error) (controller.TurnLease, error)
}
type Readers interface {
	Open(context.Context, string, vaultcatalog.Vault) (Reader, error)
	Webhook(http.ResponseWriter, *http.Request)
}

// Request objects are flat. Reject aliases, duplicate, missing, and null fields.
func decode(r *http.Request, fields map[string]any) error {
	dec := json.NewDecoder(r.Body)
	if first, err := dec.Token(); err != nil || first != json.Delim('{') {
		return errInput
	}
	for dec.More() {
		token, err := dec.Token()
		name, ok := token.(string)
		if err != nil || !ok || fields[name] == nil {
			return errInput
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil || string(value) == "null" || !utf8.Valid(value) || json.Unmarshal(value, fields[name]) != nil {
			return errInput
		}
		delete(fields, name)
	}
	if last, err := dec.Token(); err != nil || last != json.Delim('}') || len(fields) > 0 {
		return errInput
	}
	if _, err := dec.Token(); err != io.EOF {
		return errInput
	}
	return nil
}

func (c *call) route(r *http.Request) (any, error) {
	ctx := r.Context()
	s := c.session
	subject := s.Subject
	get := r.Method == http.MethodGet
	p := strings.TrimPrefix(r.URL.Path, "/api/")
	if p == "me" && get {
		return map[string]any{"email": s.Email, "login": s.Login, "linked": s.GitHubID > 0, "chatAvailable": c.Model != nil}, nil
	}
	if s.GitHubID <= 0 {
		return nil, hosted.ErrDenied
	}
	switch p {
	case "repositories":
		if !get {
			return nil, errInput
		}
		repos, err := c.Catalog.Repositories(ctx, subject)
		return map[string]any{"repositories": append([]vaultcatalog.Repository{}, repos...)}, err
	case "vaults":
		if get {
			rows, err := c.Catalog.List(ctx, subject)
			return map[string]any{"vaults": append([]vaultcatalog.Vault{}, rows...)}, err
		}
		var repoID int64
		var branch, name string
		if decode(r, map[string]any{"repoId": &repoID, "branch": &branch, "name": &name}) != nil || repoID <= 0 || len(branch) > 255 || len(name) > 256 || strings.TrimSpace(name) == "" {
			return nil, errInput
		}
		return c.Catalog.Add(ctx, subject, repoID, branch, name)
	}
	parts := strings.Split(p, "/")
	if len(parts) != 3 {
		return nil, hosted.ErrRemoved
	}
	id, op := parts[1], parts[2]
	if parts[0] == "repositories" && op == "branches" && get {
		repoID, err := strconv.ParseInt(id, 10, 64)
		if err != nil || repoID <= 0 {
			return nil, errInput
		}
		branches, err := c.Catalog.Branches(ctx, subject, repoID)
		return map[string]any{"branches": append([]string{}, branches...)}, err
	}
	if parts[0] != "vaults" || readerwire.ValidateLabel(id) != nil {
		return nil, hosted.ErrRemoved
	}
	switch {
	case !get && op == "remove":
		if decode(r, nil) != nil {
			return nil, errInput
		}
		return map[string]bool{"ok": true}, c.Catalog.Remove(ctx, subject, id)
	case !get && op == "consent":
		var enabled bool
		if decode(r, map[string]any{"enabled": &enabled}) != nil {
			return nil, errInput
		}
		if enabled && c.Model == nil {
			return nil, hosted.ErrDenied
		}
		return c.Catalog.Consent(ctx, subject, id, enabled)
	case get && op == "status", !get && (op == readerwire.ActionBrowse || op == "search" || op == "read" || op == "chat"):
		return c.vault(r, id, op)
	default:
		return nil, hosted.ErrRemoved
	}
}

type query struct {
	offset                   int
	generation               int64
	handle, search, question string
}

func parseQuery(r *http.Request, op string) (query, error) {
	var q query
	if op == "status" {
		return q, nil
	}
	fields := map[string]any{"generation": &q.generation}
	if op == readerwire.ActionBrowse {
		fields["offset"] = &q.offset
	} else if op == "search" {
		fields["query"] = &q.search
	} else {
		fields["handle"] = &q.handle
	}
	if op == "chat" {
		fields["question"] = &q.question
	}
	if decode(r, fields) != nil || q.generation < 1 {
		return q, errInput
	}
	if op == readerwire.ActionBrowse {
		if q.offset < 0 || q.offset > 1<<31-1 {
			return q, errInput
		}
	} else if op == "search" {
		if strings.TrimSpace(q.search) == "" || readerwire.ValidateOperationValue("search", q.search) != nil {
			return q, errInput
		}
	} else if _, err := hostweb.StableHandleFor(q.handle); err != nil {
		return q, errInput
	}
	if op == "chat" && (strings.TrimSpace(q.question) == "" || len(q.question) > 4096) {
		return q, errInput
	}
	return q, nil
}

func (c *call) vault(r *http.Request, id, op string) (any, error) {
	ctx, subject := r.Context(), c.session.Subject
	q, err := parseQuery(r, op)
	if err != nil {
		return nil, err
	}
	v, err := c.Catalog.Get(ctx, subject, id)
	if err != nil {
		return nil, err
	}
	if v.ID != id || (op == "chat" && (!v.Chat || c.Model == nil)) {
		return nil, hosted.ErrDenied
	}
	reader, err := c.Readers.Open(ctx, subject, v)
	if err != nil {
		return nil, err
	}
	valid := func(ctx context.Context) error {
		if !c.live(ctx) {
			return hosted.ErrDenied
		}
		now, err := c.Catalog.Get(ctx, subject, id)
		if err != nil || now.Epoch != v.Epoch || now.Binding != v.Binding || (op == "chat" && !now.Chat) {
			return hosted.ErrDenied
		}
		return nil
	}
	st, err := reader.Status(ctx, subject)
	if err != nil {
		return nil, err
	}
	if err = valid(ctx); err != nil {
		return nil, err
	}
	c.delivery = func(ctx context.Context) error {
		if reader.Changed(subject, st) {
			return hosted.ErrStale
		}
		return valid(ctx)
	}
	if op == "status" {
		return st, nil
	}
	if st.Generation != q.generation {
		return nil, hosted.ErrStale
	}
	result := map[string]any{"generation": q.generation}
	if op == readerwire.ActionBrowse {
		page, err := reader.Browse(ctx, subject, q.generation, q.offset)
		if err != nil {
			return nil, err
		}
		result["results"] = page.Results
		result["next"] = page.Next
		return result, nil
	}
	if op == "search" {
		handles, err := reader.Search(ctx, subject, q.generation, q.search)
		if err != nil {
			return nil, err
		}
		rows := make([]map[string]string, 0, len(handles))
		for _, h := range handles {
			stable, err := hostweb.StableHandleFor(h)
			if err != nil {
				return nil, hosted.ErrStale
			}
			rows = append(rows, map[string]string{"handle": h, "path": reader.Label(q.generation, stable)})
		}
		result["results"] = rows
		return result, nil
	}
	body, err := reader.Read(ctx, subject, q.generation, q.handle)
	if err != nil {
		return nil, err
	}
	if op == "read" {
		result["content"] = string(body)
		return result, nil
	}
	if !utf8.Valid(body) || len(body) == 0 || len(body) > 32<<10 {
		return nil, errInput
	}
	turn, err := reader.Turn(ctx, subject, q.generation, valid)
	if err != nil {
		return nil, err
	}
	answer, err := c.Model.Ask(ctx, modelcall.Turn{
		Subject: subject, Session: c.session.ID, Vault: id, RepoID: v.Binding.RepoID,
		Generation: q.generation, Lease: turn.Lease, Epoch: turn.Epoch, Revision: turn.Revision,
		GuestKey: turn.Key, Question: q.question, Context: string(body),
	}, turn.Sign, turn.Check)
	if err != nil {
		return nil, err
	}
	if err = turn.Check(ctx); err != nil {
		return nil, err
	}
	result["answer"] = answer
	return result, nil
}
