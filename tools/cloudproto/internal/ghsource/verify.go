package ghsource

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

func (c *Client) verifyInstallation(ctx context.Context, kind string) (map[string]any, error) {
	appJWT, err := c.appCreds.IssueJWT(c.clock())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	_, payload, err := c.apiJSON(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/app/installations/%d", c.binding.InstallationID),
		appJWT,
		kind,
		"GET /app/installations/:id",
		nil,
		http.StatusOK,
	)
	if err != nil {
		return nil, err
	}
	data, ok := asObject(payload)
	if !ok {
		return nil, fmt.Errorf("%w: unexpected installation response", ErrBinding)
	}
	if id, ok := strictInt64(data["id"]); !ok || id != c.binding.InstallationID {
		return nil, fmt.Errorf("%w: installation id mismatch", ErrBinding)
	}
	if appID, ok := strictInt64(data["app_id"]); !ok || appID != c.appCreds.AppID() {
		return nil, fmt.Errorf("%w: installation app_id mismatch", ErrBinding)
	}
	if data["suspended_at"] != nil {
		return nil, fmt.Errorf("%w: github app installation is suspended", ErrBinding)
	}
	account, ok := asObject(data["account"])
	if !ok {
		return nil, fmt.Errorf("%w: installation account id missing", ErrBinding)
	}
	if ownerID, ok := strictInt64(account["id"]); !ok || ownerID != c.binding.OwnerID {
		return nil, fmt.Errorf("%w: installation account owner mismatch", ErrBinding)
	}
	if err := requireExactContentsRead(data["permissions"], "installation", false); err != nil {
		return nil, err
	}
	return data, nil
}

func (c *Client) verifyUserIdentity(ctx context.Context, link UserLink) error {
	resp, payload, err := c.apiJSON(
		ctx,
		http.MethodGet,
		"/user",
		link.UserToken,
		"authorize",
		"GET /user",
		nil,
		http.StatusOK,
	)
	if err != nil {
		return err
	}
	for _, scopes := range resp.Header.Values("X-OAuth-Scopes") {
		if strings.TrimSpace(scopes) != "" {
			return deny("non-App OAuth token rejected", nil)
		}
	}
	data, ok := asObject(payload)
	if !ok {
		return deny("unexpected /user response", nil)
	}
	if id, ok := strictInt64(data["id"]); !ok || id != link.GitHubUserID {
		return deny("github numeric user identity mismatch", nil)
	}
	if data["suspended_at"] != nil {
		return deny("github user is suspended", nil)
	}
	return nil
}

func (c *Client) verifyUserInstallationPermission(ctx context.Context, userToken string) error {
	nextPath := "/user/installations?per_page=100"
	for page := 1; nextPath != ""; page++ {
		if page > c.maxInstallPages {
			return deny("user installations pagination limit exceeded", nil)
		}
		resp, payload, err := c.apiJSON(
			ctx,
			http.MethodGet,
			nextPath,
			userToken,
			"authorize",
			"GET /user/installations",
			nil,
			http.StatusOK,
		)
		if err != nil {
			return err
		}
		data, ok := asObject(payload)
		if !ok {
			return deny("unexpected /user/installations response", nil)
		}
		items, ok := data["installations"].([]any)
		if !ok {
			return deny("unexpected /user/installations response", nil)
		}
		for _, rawItem := range items {
			item, ok := asObject(rawItem)
			if !ok {
				continue
			}
			id, ok := strictInt64(item["id"])
			if !ok || id != c.binding.InstallationID {
				continue
			}
			if appID, ok := strictInt64(item["app_id"]); !ok || appID != c.appCreds.AppID() {
				return deny("user token app_id mismatch", nil)
			}
			if item["suspended_at"] != nil {
				return deny("installation is suspended for user", nil)
			}
			account, ok := asObject(item["account"])
			if !ok {
				return deny("user installation owner mismatch", nil)
			}
			if ownerID, ok := strictInt64(account["id"]); !ok || ownerID != c.binding.OwnerID {
				return deny("user installation owner mismatch", nil)
			}
			if err := requireExactContentsRead(item["permissions"], "user installation token", false); err != nil {
				return deny(err.Error(), err)
			}
			return nil
		}
		linkHeader := strings.Join(resp.Header.Values("Link"), ",")
		nextPath, err = c.parseSafeNextLink(linkHeader, "/user/installations")
		if err != nil {
			return err
		}
	}
	return deny("bound installation not accessible to user token", nil)
}

func (c *Client) fetchAndVerifyRepo(ctx context.Context, token, kind string, requireUserPull bool) (map[string]any, error) {
	_, payload, err := c.apiJSON(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/repositories/%d", c.binding.RepoID),
		token,
		kind,
		"GET /repositories/:id",
		nil,
		http.StatusOK,
	)
	if err != nil {
		return nil, err
	}
	data, ok := asObject(payload)
	if !ok {
		return nil, fmt.Errorf("%w: unexpected repository response", ErrBinding)
	}
	if id, ok := strictInt64(data["id"]); !ok || id != c.binding.RepoID {
		return nil, fmt.Errorf("%w: repository numeric id mismatch", ErrBinding)
	}
	owner, ok := asObject(data["owner"])
	if !ok {
		return nil, fmt.Errorf("%w: repository numeric owner id mismatch", ErrBinding)
	}
	if ownerID, ok := strictInt64(owner["id"]); !ok || ownerID != c.binding.OwnerID {
		return nil, fmt.Errorf("%w: repository numeric owner id mismatch", ErrBinding)
	}
	if disabled, exists := data["disabled"]; exists && disabled != nil {
		b, ok := disabled.(bool)
		if !ok || b {
			return nil, fmt.Errorf("%w: repository is disabled", ErrBinding)
		}
	}
	if requireUserPull {
		perms, ok := asObject(data["permissions"])
		if !ok {
			return nil, deny("user lacks pull permission on repository", nil)
		}
		pull, ok := perms["pull"].(bool)
		if !ok || !pull {
			return nil, deny("user lacks pull permission on repository", nil)
		}
	}
	return data, nil
}

func (c *Client) fetchAndVerifyBranch(ctx context.Context, token, kind string) (string, error) {
	escapedBranch := escapeBranchPath(c.binding.Branch)
	_, payload, err := c.apiJSON(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/repositories/%d/branches/%s", c.binding.RepoID, escapedBranch),
		token,
		kind,
		"GET /repositories/:id/branches/:branch",
		nil,
		http.StatusOK,
	)
	if err != nil {
		return "", err
	}
	data, ok := asObject(payload)
	if !ok {
		return "", fmt.Errorf("%w: unexpected branch response", ErrBinding)
	}
	if name, ok := asString(data["name"]); !ok || name != c.binding.Branch {
		return "", fmt.Errorf("%w: branch name mismatch", ErrBinding)
	}
	commit, ok := asObject(data["commit"])
	if !ok {
		return "", fmt.Errorf("%w: branch commit payload missing", ErrBinding)
	}
	sha, ok := asString(commit["sha"])
	if !ok {
		return "", fmt.Errorf("%w: branch tip sha missing", ErrBinding)
	}
	if err := ValidateSHA(sha); err != nil {
		return "", fmt.Errorf("%w: %v", ErrBinding, err)
	}
	return sha, nil
}

func (c *Client) verifyRevisionLineage(ctx context.Context, userToken, revision, branchSHA string) error {
	if revision == branchSHA {
		_, payload, err := c.apiJSON(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/repositories/%d/commits/%s", c.binding.RepoID, revision),
			userToken,
			"authorize",
			"GET /repositories/:id/commits/:sha",
			nil,
			http.StatusOK,
		)
		if err != nil {
			return err
		}
		data, ok := asObject(payload)
		if !ok {
			return deny("commit verification mismatch", nil)
		}
		if sha, ok := asString(data["sha"]); !ok || sha != revision {
			return deny("commit verification mismatch", nil)
		}
		return nil
	}

	_, payload, err := c.apiJSON(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/repositories/%d/compare/%s...%s", c.binding.RepoID, revision, branchSHA),
		userToken,
		"authorize",
		"GET /repositories/:id/compare/:base...:head",
		nil,
		http.StatusOK,
	)
	if err != nil {
		return err
	}
	data, ok := asObject(payload)
	if !ok {
		return deny("unexpected compare response", nil)
	}
	status, _ := asString(data["status"])
	behindBy, behindOK := strictInt64(data["behind_by"])
	baseCommit, baseOK := asObject(data["base_commit"])
	mergeBase, mergeOK := asObject(data["merge_base_commit"])
	baseSHA, _ := asString(baseCommit["sha"])
	mergeSHA, _ := asString(mergeBase["sha"])
	if (status != "identical" && status != "ahead") ||
		!behindOK || behindBy != 0 ||
		!baseOK || baseSHA != revision ||
		!mergeOK || mergeSHA != revision {
		return deny("published revision is not on current branch lineage", nil)
	}
	return nil
}

func requireExactContentsRead(rawPerms any, label string, forbidElevated bool) error {
	perms, ok := asObject(rawPerms)
	if !ok {
		return fmt.Errorf("%w: %s permissions missing", ErrBinding, label)
	}
	contents, ok := asString(perms["contents"])
	if !ok || contents != "read" {
		return fmt.Errorf("%w: %s lacks exact contents=read permission", ErrBinding, label)
	}
	if forbidElevated {
		for _, val := range perms {
			s, ok := asString(val)
			if !ok || s != "read" {
				return fmt.Errorf("%w: %s returned unexpected permission scope", ErrBinding, label)
			}
		}
	}
	return nil
}
