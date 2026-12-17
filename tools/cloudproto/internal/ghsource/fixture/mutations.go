package fixture

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

func (f *Fixture) SetUserOptions(subject string, opts UserOptions) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[subject]
	if !ok {
		return
	}
	if opts.Pull != nil {
		u.pull = *opts.Pull
	}
	if opts.ClearContents {
		u.contentsPermission = ""
		u.hasContentsPerm = false
	} else if opts.Contents != nil {
		u.contentsPermission = *opts.Contents
		u.hasContentsPerm = true
	}
	if opts.Suspended != nil {
		u.suspended = *opts.Suspended
	}
	if opts.InInstallation != nil {
		u.inInstallation = *opts.InInstallation
	}
	if opts.LocalRevoked != nil {
		u.localRevoked = *opts.LocalRevoked
	}
	if opts.ClearExpiry {
		u.localExpiresAt = zeroTime()
	} else if opts.LocalExpiresAt != nil {
		u.localExpiresAt = *opts.LocalExpiresAt
	}
	if opts.OAuthScopes != nil {
		u.oauthScopes = *opts.OAuthScopes
	}
	if opts.AppID != nil {
		u.appID = *opts.AppID
	}
}

func (f *Fixture) RevokeUser(subject, mode string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[subject]
	if !ok {
		return fmt.Errorf("unknown subject %q", subject)
	}
	switch mode {
	case "github":
		u.pull = false
	case "token":
		u.tokenRevoked = true
	case "app_auth":
		u.inInstallation = false
	case "local":
		u.localRevoked = true
	default:
		return fmt.Errorf("unsupported revoke mode %q", mode)
	}
	return nil
}

func (f *Fixture) RotateUserToken(subject string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[subject]
	if !ok {
		return
	}
	delete(f.usersByToken, u.token)
	u.token = "rzm-usr-" + randomHex(20)
	f.usersByToken[u.token] = u
}

func (f *Fixture) TransferUserIdentity(subject string, newGitHubUserID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[subject]; ok {
		u.actualGitHubUserID = newGitHubUserID
	}
}

func (f *Fixture) SetLinkedUserID(subject string, newLinkedUserID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[subject]; ok {
		u.linkedGitHubUserID = newLinkedUserID
	}
}

func (f *Fixture) ExpireUserToken(subject string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[subject]; ok {
		u.tokenExpired = true
	}
}

func (f *Fixture) SetUserOAuthScopes(subject, scopes string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[subject]; ok {
		u.oauthScopes = scopes
	}
}

func (f *Fixture) SuspendInstallation() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installationSuspended = true
}

func (f *Fixture) UnsuspendInstallation() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installationSuspended = false
}

func (f *Fixture) DeleteInstallation() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installationDeleted = true
}

func (f *Fixture) SetInstallationContentsPermission(perm string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if perm == "" {
		f.installationContents = ""
		f.hasInstContents = false
		return
	}
	f.installationContents = perm
	f.hasInstContents = true
}

func (f *Fixture) RemoveRepoFromInstallation() {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.installationRepos, f.binding.RepoID)
}

func (f *Fixture) AddRepoToInstallation() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installationRepos[f.binding.RepoID] = true
}

func (f *Fixture) TransferRepo(newOwnerID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.currentOwnerID = newOwnerID
}

func (f *Fixture) DeleteRepo() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repoDeleted = true
}

func (f *Fixture) DisableRepo(disabled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repoDisabled = disabled
}

func (f *Fixture) RevokeInstallationTokens() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, tok := range f.instTokens {
		tok.revoked = true
	}
}

func (f *Fixture) SetMintedTokenOverride(perms map[string]string, repos []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mintedPermsOverride = cloneStringMap(perms)
	f.hasMintedPermsOverride = perms != nil
	if repos == nil {
		f.mintedReposOverride = nil
		f.hasMintedReposOverride = false
	} else {
		f.mintedReposOverride = append([]map[string]any(nil), repos...)
		f.hasMintedReposOverride = true
	}
}

func (f *Fixture) ConfigureInstallationsPagination(extra []map[string]any, pageSize int, maliciousNextLink string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.extraInstallations = append([]map[string]any(nil), extra...)
	if pageSize <= 0 {
		pageSize = 100
	}
	f.installationsPageSize = pageSize
	f.maliciousNextLink = maliciousNextLink
}

func (f *Fixture) SetRateLimit(limit, remaining int, resetEpoch int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateLimitLimit = limit
	f.rateLimitRemaining = remaining
	if resetEpoch != 0 {
		f.rateLimitReset = resetEpoch
	}
}

func (f *Fixture) InjectFault(rule FaultRule) {
	status := rule.Status
	if status == 0 {
		status = 500
	}
	body := rule.Body
	if body == nil {
		body = []byte(`{"message":"injected fault"}`)
	}
	headers := make(map[string]string, len(rule.Headers))
	for k, v := range rule.Headers {
		headers[strings.ToLower(k)] = v
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = append(f.faults, &activeFault{
		prefix:    rule.EndpointPrefix,
		status:    status,
		body:      append([]byte(nil), body...),
		headers:   headers,
		remaining: rule.Count,
		unlimited: rule.Count <= 0,
		delay:     rule.Delay,
	})
}

func (f *Fixture) ClearFaults() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = nil
}

func (f *Fixture) checkFaultLocked(path string) *activeFault {
	for idx, rule := range f.faults {
		if rule.prefix == "" || strings.HasPrefix(path, rule.prefix) {
			matched := *rule
			if !rule.unlimited {
				rule.remaining--
				if rule.remaining <= 0 {
					f.faults = append(f.faults[:idx], f.faults[idx+1:]...)
				}
			}
			return &matched
		}
	}
	return nil
}

var errInvalidJWT = errors.New("invalid jwt")

func (f *Fixture) AttachOrigin(bareOrigin string, followOrigin bool) error {
	resolved, err := resolveOriginDir(bareOrigin)
	if err != nil {
		return err
	}
	info, err := os.Stat(filepath.Join(resolved, "HEAD"))
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("bareOrigin must be a bare git repository")
	}
	backend, err := findGitHTTPBackend(f.gitBin)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.originDir = resolved
	f.gitHTTPBackend = backend
	f.followOrigin = followOrigin
	f.syncHeadFromOriginLocked()
	return nil
}

func (f *Fixture) Head() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.originDir != "" && f.followOrigin && !f.branchDeletedOverride {
		f.syncHeadFromOriginLocked()
	}
	if f.branchDeleted || f.branchDeletedOverride {
		return ""
	}
	return f.head
}

func (f *Fixture) SetHead(sha string, force bool) error {
	if err := ghsource.ValidateSHA(sha); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.head = sha
	f.branchDeleted = false
	f.branchDeletedOverride = false
	f.knownCommits[sha] = true
	if force || len(f.lineage) == 0 {
		f.lineage = []string{sha}
	} else if f.lineage[len(f.lineage)-1] != sha {
		f.lineage = append(f.lineage, sha)
	}
	return nil
}

func (f *Fixture) DeleteBranch() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branchDeleted = true
	f.branchDeletedOverride = true
	f.head = ""
}

func (f *Fixture) RestoreBranch(sha string) error {
	return f.SetHead(sha, true)
}
