package ghsource

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (c *Client) acquireInstallationToken(ctx context.Context, kind string) (string, error) {
	now := c.clock()
	c.mu.Lock()
	if c.cachedInstToken != "" && now.Add(DefaultTokenRefreshSkew).Before(c.cachedInstExpires) {
		tok := c.cachedInstToken
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	appJWT, err := c.appCreds.IssueJWT(now)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	reqBody, err := json.Marshal(struct {
		RepositoryIDs []int64           `json:"repository_ids"`
		Permissions   map[string]string `json:"permissions"`
	}{
		RepositoryIDs: []int64{c.binding.RepoID},
		Permissions:   map[string]string{"contents": "read"},
	})
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	_, payload, err := c.apiJSON(
		ctx,
		http.MethodPost,
		fmt.Sprintf("/app/installations/%d/access_tokens", c.binding.InstallationID),
		appJWT,
		kind,
		"POST /app/installations/:id/access_tokens",
		reqBody,
		http.StatusCreated,
	)
	if err != nil {
		return "", err
	}
	data, ok := asObject(payload)
	if !ok {
		return "", fmt.Errorf("%w: unexpected installation access token response", ErrUnavailable)
	}
	token, ok := asString(data["token"])
	if !ok || strings.TrimSpace(token) == "" || hasControlChars(token) {
		return "", fmt.Errorf("%w: missing or invalid installation access token", ErrUnavailable)
	}
	rawExpiry, ok := asString(data["expires_at"])
	if !ok {
		return "", fmt.Errorf("%w: invalid installation token expires_at", ErrUnavailable)
	}
	expiresAt, err := parseStrictISO8601UTC(rawExpiry)
	if err != nil {
		return "", fmt.Errorf("%w: invalid installation token expires_at", ErrUnavailable)
	}
	if !expiresAt.After(now) {
		return "", fmt.Errorf("%w: installation token is already expired", ErrUnavailable)
	}
	if err := requireExactContentsRead(data["permissions"], "installation token", true); err != nil {
		return "", err
	}
	if reposRaw, exists := data["repositories"]; exists && reposRaw != nil {
		repos, ok := reposRaw.([]any)
		if !ok || len(repos) != 1 {
			return "", fmt.Errorf("%w: installation token is not scoped to the single bound repository", ErrBinding)
		}
		repo0, ok := asObject(repos[0])
		if !ok {
			return "", fmt.Errorf("%w: installation token is not scoped to the single bound repository", ErrBinding)
		}
		owner0, ok := asObject(repo0["owner"])
		repoID, repoOK := strictInt64(repo0["id"])
		ownerID, ownerOK := strictInt64(owner0["id"])
		if !ok || !repoOK || !ownerOK || repoID != c.binding.RepoID || ownerID != c.binding.OwnerID {
			return "", fmt.Errorf("%w: installation token repository scope mismatch", ErrBinding)
		}
	}

	c.mu.Lock()
	c.cachedInstToken = token
	c.cachedInstExpires = expiresAt
	c.mu.Unlock()
	return token, nil
}

func parseStrictISO8601UTC(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}
