package ingress

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	KindPush                    = "push"
	KindPushForced              = "push.forced"
	KindBranchDeleted           = "branch.deleted"
	KindBranchCreated           = "branch.created"
	KindInstallationDeleted     = "installation.deleted"
	KindInstallationSuspend     = "installation.suspend"
	KindInstallationUnsuspend   = "installation.unsuspend"
	KindInstallationCreated     = "installation.created"
	KindInstallationPermissions = "installation.permissions"
	KindInstallationRepoRemoved = "installation_repositories.removed"
	KindInstallationRepoAdded   = "installation_repositories.added"
	KindRepoDeleted             = "repository.deleted"
	KindRepoTransferred         = "repository.transferred"
	KindRepoPrivatized          = "repository.privatized"
	KindRepoRenamed             = "repository.renamed"
	KindRepoArchived            = "repository.archived"
	KindRepoUnarchived          = "repository.unarchived"
	KindRepoPublicized          = "repository.publicized"
	KindMemberRemoved           = "member.removed"
	KindMemberEdited            = "member.edited"
	KindMembershipRemoved       = "membership.removed"
	KindOrgMemberRemoved        = "organization.member_removed"
	KindTeamRemovedFromRepo     = "team.removed_from_repository"
	KindTeamEdited              = "team.edited"
	KindTeamDeleted             = "team.deleted"
	KindAppAuthRevoked          = "github_app_authorization.revoked"
	KindMetaDeleted             = "meta.deleted"
)

var kindScopes = map[string]hosted.Invalidation{
	KindPush:                    hosted.SyncOnly,
	KindBranchCreated:           hosted.SyncOnly,
	KindInstallationUnsuspend:   hosted.SyncOnly,
	KindInstallationCreated:     hosted.SyncOnly,
	KindInstallationRepoAdded:   hosted.SyncOnly,
	KindRepoRenamed:             hosted.SyncOnly,
	KindRepoArchived:            hosted.SyncOnly,
	KindRepoUnarchived:          hosted.SyncOnly,
	KindRepoPublicized:          hosted.SyncOnly,
	KindMemberRemoved:           hosted.InvalidateUsers,
	KindMemberEdited:            hosted.InvalidateUsers,
	KindMembershipRemoved:       hosted.InvalidateUsers,
	KindOrgMemberRemoved:        hosted.InvalidateUsers,
	KindAppAuthRevoked:          hosted.InvalidateUsers,
	KindPushForced:              hosted.InvalidateBinding,
	KindBranchDeleted:           hosted.InvalidateBinding,
	KindInstallationDeleted:     hosted.InvalidateBinding,
	KindInstallationSuspend:     hosted.InvalidateBinding,
	KindInstallationPermissions: hosted.InvalidateBinding,
	KindInstallationRepoRemoved: hosted.InvalidateBinding,
	KindRepoDeleted:             hosted.InvalidateBinding,
	KindRepoTransferred:         hosted.InvalidateBinding,
	KindRepoPrivatized:          hosted.InvalidateBinding,
	KindTeamRemovedFromRepo:     hosted.InvalidateBinding,
	KindTeamEdited:              hosted.InvalidateBinding,
	KindTeamDeleted:             hosted.InvalidateBinding,
	KindMetaDeleted:             hosted.InvalidateBinding,
}

func ScopeForKind(kind string) (hosted.Invalidation, bool) {
	scope, ok := kindScopes[kind]
	return scope, ok
}

func IsFenceKind(kind string) bool {
	scope, ok := kindScopes[kind]
	return ok && scope != hosted.SyncOnly
}

func IsUserSignal(kind string) bool {
	scope, ok := kindScopes[kind]
	return ok && scope == hosted.InvalidateUsers
}

func ValidateBinding(b hosted.Binding) error {
	if b.InstallationID <= 0 {
		return errors.New("installation_id must be a positive integer")
	}
	if b.OwnerID <= 0 {
		return errors.New("owner_id must be a positive integer")
	}
	if b.RepoID <= 0 {
		return errors.New("repo_id must be a positive integer")
	}
	return ValidateBranch(b.Branch)
}

func ValidateBranch(branch string) error {
	if branch == "" {
		return errors.New("branch must be a non-empty string")
	}
	if !utf8.ValidString(branch) {
		return errors.New("branch must be valid UTF-8")
	}
	if len(branch) > 255 {
		return errors.New("branch exceeds maximum length")
	}
	if strings.HasPrefix(branch, "refs/") {
		return errors.New("branch must be a short branch name without refs/ prefix")
	}
	if strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") || strings.Contains(branch, "//") {
		return errors.New("branch has invalid slash placement")
	}
	if strings.HasPrefix(branch, "-") || strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return errors.New("branch violates git ref format rules")
	}
	if branch == "@" {
		return errors.New("branch cannot be '@'")
	}
	for i := 0; i < len(branch); i++ {
		c := branch[i]
		if c < 0x20 || c == 0x7f || strings.IndexByte(" ~^:?*[\\", c) >= 0 {
			return errors.New("branch contains forbidden character")
		}
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return errors.New("branch segment violates git ref format rules")
		}
	}
	return nil
}

func Ref(b hosted.Binding) string {
	return "refs/heads/" + b.Branch
}

func OpaqueKey(b hosted.Binding) (string, error) {
	if err := ValidateBinding(b); err != nil {
		return "", err
	}
	material := fmt.Sprintf(
		"rhizome-github-binding-v1:%d:%d:%d:%s",
		b.InstallationID,
		b.OwnerID,
		b.RepoID,
		b.Branch,
	)
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:])[:32], nil
}

func DeduplicationID(bindingKey, deliveryID string) string {
	sum := sha256.Sum256([]byte(bindingKey + ":" + deliveryID))
	return hex.EncodeToString(sum[:])
}

func Redact(text string, secrets ...string) string {
	cleaned := text
	for _, secret := range secrets {
		if secret != "" {
			cleaned = strings.ReplaceAll(cleaned, secret, "[REDACTED]")
		}
	}
	return cleaned
}
