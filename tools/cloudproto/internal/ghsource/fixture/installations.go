package fixture

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

func (f *Fixture) handleMintInstTokenLocked(reqID string, body []byte) apiResp {
	if reqID != strconv.FormatInt(f.binding.InstallationID, 10) || f.installationDeleted {
		return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
	}
	if f.installationSuspended {
		return f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "Installation suspended"}, nil)
	}
	var req struct {
		RepositoryIDs []int64           `json:"repository_ids"`
		Permissions   map[string]string `json:"permissions"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			return f.jsonRespLocked(http.StatusBadRequest, map[string]any{"message": "Invalid JSON"}, nil)
		}
	}
	if len(req.RepositoryIDs) == 0 {
		return f.jsonRespLocked(http.StatusUnprocessableEntity, map[string]any{"message": "repository_ids required"}, nil)
	}
	repoSet := make(map[int64]bool, len(req.RepositoryIDs))
	for _, rid := range req.RepositoryIDs {
		if !f.installationRepos[rid] {
			return f.jsonRespLocked(http.StatusUnprocessableEntity, map[string]any{"message": "repository not in installation"}, nil)
		}
		repoSet[rid] = true
	}
	if len(req.Permissions) == 0 {
		return f.jsonRespLocked(http.StatusUnprocessableEntity, map[string]any{"message": "permissions required"}, nil)
	}
	for pk, pv := range req.Permissions {
		if pk == "contents" {
			if !f.hasInstContents || (pv == "write" && f.installationContents != "write") {
				return f.jsonRespLocked(http.StatusUnprocessableEntity, map[string]any{"message": "requested contents permission unavailable"}, nil)
			}
		} else if pk != "metadata" {
			return f.jsonRespLocked(http.StatusUnprocessableEntity, map[string]any{"message": "unsupported permission"}, nil)
		}
	}

	tokVal := "rzm-inst-" + randomHex(20)
	expiresAt := f.clock().Add(time.Hour)
	var grantedPerms map[string]string
	if f.hasMintedPermsOverride {
		grantedPerms = cloneStringMap(f.mintedPermsOverride)
	} else {
		grantedPerms = map[string]string{"metadata": "read"}
		for k, v := range req.Permissions {
			grantedPerms[k] = v
		}
	}
	f.instTokens[tokVal] = &mintedInstToken{
		token:          tokVal,
		installationID: f.binding.InstallationID,
		repoIDs:        repoSet,
		permissions:    grantedPerms,
		expiresAt:      expiresAt,
	}

	var reposPayload []map[string]any
	if f.hasMintedReposOverride {
		reposPayload = f.mintedReposOverride
	} else {
		reposPayload = []map[string]any{{
			"id":        f.binding.RepoID,
			"name":      f.repoName,
			"full_name": f.FullName(),
			"owner":     map[string]any{"id": f.currentOwnerID, "login": f.ownerLogin},
		}}
	}
	return f.jsonRespLocked(http.StatusCreated, map[string]any{
		"token":                tokVal,
		"expires_at":           expiresAt.UTC().Format(time.RFC3339),
		"permissions":          grantedPerms,
		"repository_selection": "selected",
		"repositories":         reposPayload,
	}, nil)
}

func (f *Fixture) handleUserInstallationsLocked(u *fixtureUser, query url.Values) apiResp {
	items := make([]map[string]any, 0, len(f.extraInstallations)+1)
	items = append(items, f.extraInstallations...)
	if u.inInstallation && !f.installationDeleted {
		perms := map[string]string{"metadata": "read"}
		if u.hasContentsPerm && f.hasInstContents {
			perms["contents"] = u.contentsPermission
		}
		inst := f.installationPayloadLocked(perms)
		inst["app_id"] = u.appID
		items = append(items, inst)
	}

	page := 1
	if rawPage := query.Get("page"); rawPage != "" {
		p, err := strconv.Atoi(rawPage)
		if err != nil {
			return f.jsonRespLocked(http.StatusBadRequest, map[string]any{"message": "invalid page"}, nil)
		}
		if p > 1 {
			page = p
		}
	}
	pageSize := f.installationsPageSize
	if pageSize < 1 {
		pageSize = 1
	}
	start := (page - 1) * pageSize
	if start > len(items) {
		start = len(items)
	}
	end := start + pageSize
	if end > len(items) {
		end = len(items)
	}
	pageItems := items[start:end]

	var extra map[string]string
	if f.maliciousNextLink != "" {
		extra = map[string]string{"link": fmt.Sprintf(`<%s>; rel="next"`, f.maliciousNextLink)}
	} else if end < len(items) {
		nextURL := fmt.Sprintf("%s/user/installations?per_page=100&page=%d", f.APIBaseURL(), page+1)
		extra = map[string]string{"link": fmt.Sprintf(`<%s>; rel="next"`, nextURL)}
	}
	return f.jsonRespLocked(http.StatusOK, map[string]any{
		"total_count":   len(items),
		"installations": pageItems,
	}, extra)
}

func zeroTime() time.Time { return time.Time{} }

func (f *Fixture) syncHeadFromOriginLocked() {
	if f.originDir == "" {
		return
	}
	env := cleanGitEnv(f.gitHomeDir)
	out, err := runOriginGit(f.gitBin, env, "--git-dir", f.originDir, "rev-parse", "--verify", ghsource.BindingRef(f.binding)+"^{commit}")
	if err != nil {
		f.head = ""
		f.branchDeleted = true
		return
	}
	sha := strings.TrimSpace(out)
	if ghsource.ValidateSHA(sha) != nil {
		f.head = ""
		f.branchDeleted = true
		return
	}
	f.head = sha
	f.branchDeleted = false
	f.knownCommits[sha] = true
	for _, item := range f.lineage {
		if item == sha {
			return
		}
	}
	f.lineage = append(f.lineage, sha)
}
