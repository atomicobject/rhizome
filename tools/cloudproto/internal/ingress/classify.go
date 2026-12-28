package ingress

import (
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const zeroSHA = "0000000000000000000000000000000000000000"

type classifyOutcome uint8

const (
	outcomeDeliver classifyOutcome = iota
	outcomePing
	outcomeIgnore
	outcomeBadRequest
)

type classification struct {
	outcome  classifyOutcome
	delivery hosted.Delivery
}

var (
	installationActionKinds = map[string]string{
		"deleted":                  KindInstallationDeleted,
		"suspend":                  KindInstallationSuspend,
		"new_permissions_accepted": KindInstallationPermissions,
		"unsuspend":                KindInstallationUnsuspend,
		"created":                  KindInstallationCreated,
	}
	repositoryActionKinds = map[string]string{
		"deleted":    KindRepoDeleted,
		"privatized": KindRepoPrivatized,
		"renamed":    KindRepoRenamed,
		"archived":   KindRepoArchived,
		"unarchived": KindRepoUnarchived,
		"publicized": KindRepoPublicized,
	}
	memberActionKinds = map[string]string{
		"removed": KindMemberRemoved,
		"edited":  KindMemberEdited,
	}
	teamActionKinds = map[string]string{
		"removed_from_repository": KindTeamRemovedFromRepo,
		"edited":                  KindTeamEdited,
		"deleted":                 KindTeamDeleted,
	}
)

func classifyEvent(b hosted.Binding, deliveryID, event string, payload map[string]any) classification {
	switch event {
	case "ping":
		return classification{outcome: outcomePing}
	case "push":
		return classifyPush(b, deliveryID, payload)
	case "delete", "create":
		return classifyRefLifecycle(b, deliveryID, event, payload)
	case "installation":
		return classifyInstallation(b, deliveryID, payload)
	case "installation_repositories":
		return classifyInstallationRepositories(b, deliveryID, payload)
	case "repository":
		return classifyRepository(b, deliveryID, payload)
	case "member":
		return classifyMember(b, deliveryID, payload)
	case "membership":
		return classifyMembership(b, deliveryID, payload)
	case "organization":
		return classifyOrganization(b, deliveryID, payload)
	case "team":
		return classifyTeam(b, deliveryID, payload)
	case "github_app_authorization":
		return classifyAppAuth(deliveryID, payload)
	case "meta":
		return classifyMeta(deliveryID, payload)
	default:
		return classification{outcome: outcomeIgnore}
	}
}

func deliver(deliveryID, kind string, userID int64) classification {
	scope, _ := ScopeForKind(kind)
	return classification{
		outcome: outcomeDeliver,
		delivery: hosted.Delivery{
			ID:     deliveryID,
			Kind:   kind,
			UserID: userID,
			Scope:  scope,
		},
	}
}

func deliverMapped(deliveryID, action string, kinds map[string]string, userID int64) classification {
	if kind, ok := kinds[action]; ok {
		return deliver(deliveryID, kind, userID)
	}
	return classification{outcome: outcomeIgnore}
}

func extractRepoBindingIDs(payload map[string]any) (instID, ownerID, repoID int64, ok bool) {
	instID, ok = extractPositiveInt(asMap(payload["installation"]), "id")
	if !ok {
		return 0, 0, 0, false
	}
	repo := asMap(payload["repository"])
	repoID, ok = extractPositiveInt(repo, "id")
	if !ok {
		return 0, 0, 0, false
	}
	ownerID, ok = extractPositiveInt(asMap(repo["owner"]), "id")
	if !ok {
		return 0, 0, 0, false
	}
	return instID, ownerID, repoID, true
}

func extractOrgBindingIDs(payload map[string]any) (instID, orgID int64, ok bool) {
	instID, okInst := extractPositiveInt(asMap(payload["installation"]), "id")
	orgID, okOrg := extractPositiveInt(asMap(payload["organization"]), "id")
	if !okInst || !okOrg {
		return 0, 0, false
	}
	return instID, orgID, true
}

func extractOptionalBool(payload map[string]any, key string) (bool, bool) {
	v, exists := payload[key]
	if !exists {
		return false, true
	}
	b, ok := v.(bool)
	return b, ok
}

func classifyPush(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	instID, ownerID, repoID, ok := extractRepoBindingIDs(payload)
	if !ok {
		return classification{outcome: outcomeBadRequest}
	}
	ref, ok := extractNonEmptyString(payload, "ref")
	deleted, okDel := extractOptionalBool(payload, "deleted")
	forced, okForced := extractOptionalBool(payload, "forced")
	if !ok || !okDel || !okForced {
		return classification{outcome: outcomeBadRequest}
	}
	var after string
	if rawAfter, exists := payload["after"]; exists && rawAfter != nil {
		s, isStr := rawAfter.(string)
		if !isStr || !isHexLen(s, 40) {
			return classification{outcome: outcomeBadRequest}
		}
		after = s
	}
	if instID != b.InstallationID || ownerID != b.OwnerID || repoID != b.RepoID || ref != ghsource.BindingRef(b) {
		return classification{outcome: outcomeIgnore}
	}
	if deleted || after == zeroSHA {
		return deliver(deliveryID, KindBranchDeleted, 0)
	}
	if forced {
		return deliver(deliveryID, KindPushForced, 0)
	}
	return deliver(deliveryID, KindPush, 0)
}

func classifyRefLifecycle(b hosted.Binding, deliveryID, event string, payload map[string]any) classification {
	instID, ownerID, repoID, ok := extractRepoBindingIDs(payload)
	refType, okType := payload["ref_type"].(string)
	ref, okRef := extractNonEmptyString(payload, "ref")
	if !ok || !okType || !okRef {
		return classification{outcome: outcomeBadRequest}
	}
	if instID != b.InstallationID || ownerID != b.OwnerID || repoID != b.RepoID || refType != "branch" || ref != b.Branch {
		return classification{outcome: outcomeIgnore}
	}
	if event == "delete" {
		return deliver(deliveryID, KindBranchDeleted, 0)
	}
	return deliver(deliveryID, KindBranchCreated, 0)
}

func classifyInstallation(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	inst := asMap(payload["installation"])
	instID, okInst := extractPositiveInt(inst, "id")
	acctID, okAcct := extractOptPositiveInt(asMap(inst["account"]), "id")
	if !okAct || !okInst || !okAcct {
		return classification{outcome: outcomeBadRequest}
	}
	if instID != b.InstallationID {
		return classification{outcome: outcomeIgnore}
	}
	if acctID != 0 && acctID != b.OwnerID {
		return deliver(deliveryID, KindInstallationDeleted, 0)
	}
	return deliverMapped(deliveryID, action, installationActionKinds, 0)
}

func classifyInstallationRepositories(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	instID, okInst := extractPositiveInt(asMap(payload["installation"]), "id")
	if !okAct || !okInst {
		return classification{outcome: outcomeBadRequest}
	}
	var field string
	switch action {
	case "removed":
		field = "repositories_removed"
	case "added":
		field = "repositories_added"
	default:
		return classification{outcome: outcomeIgnore}
	}
	repos, ok := payload[field].([]any)
	if !ok {
		return classification{outcome: outcomeBadRequest}
	}
	matched := false
	for _, item := range repos {
		rid, valid := extractPositiveInt(asMap(item), "id")
		if !valid {
			return classification{outcome: outcomeBadRequest}
		}
		if rid == b.RepoID {
			matched = true
		}
	}
	if instID != b.InstallationID || !matched {
		return classification{outcome: outcomeIgnore}
	}
	if action == "removed" {
		return deliver(deliveryID, KindInstallationRepoRemoved, 0)
	}
	return deliver(deliveryID, KindInstallationRepoAdded, 0)
}

func classifyRepository(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	instID, ownerID, repoID, okIDs := extractRepoBindingIDs(payload)
	if !okAct || !okIDs {
		return classification{outcome: outcomeBadRequest}
	}
	if repoID != b.RepoID {
		return classification{outcome: outcomeIgnore}
	}
	if action == "transferred" {
		// On transfer, repository.owner.id holds the new owner; match installation, new owner, or changes.owner.from.
		prevOwnerID := extractTransferPreviousOwner(payload)
		if instID == b.InstallationID || ownerID == b.OwnerID || prevOwnerID == b.OwnerID {
			return deliver(deliveryID, KindRepoTransferred, 0)
		}
		return classification{outcome: outcomeIgnore}
	}
	if instID != b.InstallationID || ownerID != b.OwnerID {
		return classification{outcome: outcomeIgnore}
	}
	return deliverMapped(deliveryID, action, repositoryActionKinds, 0)
}

func extractTransferPreviousOwner(payload map[string]any) int64 {
	frm := asMap(asMap(asMap(payload["changes"])["owner"])["from"])
	for _, key := range []string{"organization", "user"} {
		if id, ok := extractPositiveInt(asMap(frm[key]), "id"); ok {
			return id
		}
	}
	return 0
}

func classifyMember(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	instID, ownerID, repoID, okIDs := extractRepoBindingIDs(payload)
	if !okAct || !okIDs {
		return classification{outcome: outcomeBadRequest}
	}
	if instID != b.InstallationID || ownerID != b.OwnerID || repoID != b.RepoID {
		return classification{outcome: outcomeIgnore}
	}
	userID, _ := extractPositiveInt(asMap(payload["member"]), "id")
	return deliverMapped(deliveryID, action, memberActionKinds, userID)
}

func classifyMembership(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	instID, orgID, okIDs := extractOrgBindingIDs(payload)
	if !okAct || !okIDs {
		return classification{outcome: outcomeBadRequest}
	}
	if instID != b.InstallationID || orgID != b.OwnerID || action != "removed" {
		return classification{outcome: outcomeIgnore}
	}
	userID, _ := extractPositiveInt(asMap(payload["member"]), "id")
	return deliver(deliveryID, KindMembershipRemoved, userID)
}

func classifyOrganization(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	instID, orgID, okIDs := extractOrgBindingIDs(payload)
	if !okAct || !okIDs {
		return classification{outcome: outcomeBadRequest}
	}
	if instID != b.InstallationID || orgID != b.OwnerID || action != "member_removed" {
		return classification{outcome: outcomeIgnore}
	}
	target := asMap(payload["member"])
	if membership := asMap(payload["membership"]); membership != nil {
		target = asMap(membership["user"])
	}
	userID, _ := extractPositiveInt(target, "id")
	return deliver(deliveryID, KindOrgMemberRemoved, userID)
}

func classifyTeam(b hosted.Binding, deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	instID, orgID, okIDs := extractOrgBindingIDs(payload)
	if !okAct || !okIDs {
		return classification{outcome: outcomeBadRequest}
	}
	if rawRepo, exists := payload["repository"]; exists && rawRepo != nil {
		repo := asMap(rawRepo)
		repoID, okRepo := extractPositiveInt(repo, "id")
		repoOwnerID, okOwner := extractPositiveInt(asMap(repo["owner"]), "id")
		if !okRepo || !okOwner {
			return classification{outcome: outcomeBadRequest}
		}
		if repoID != b.RepoID || repoOwnerID != b.OwnerID {
			return classification{outcome: outcomeIgnore}
		}
	}
	if instID != b.InstallationID || orgID != b.OwnerID {
		return classification{outcome: outcomeIgnore}
	}
	return deliverMapped(deliveryID, action, teamActionKinds, 0)
}

func classifyAppAuth(deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	senderID, okSender := extractPositiveInt(asMap(payload["sender"]), "id")
	if !okAct || !okSender {
		return classification{outcome: outcomeBadRequest}
	}
	if action == "revoked" {
		return deliver(deliveryID, KindAppAuthRevoked, senderID)
	}
	return classification{outcome: outcomeIgnore}
}

func classifyMeta(deliveryID string, payload map[string]any) classification {
	action, okAct := extractNonEmptyString(payload, "action")
	if !okAct {
		return classification{outcome: outcomeBadRequest}
	}
	if action == "deleted" {
		return deliver(deliveryID, KindMetaDeleted, 0)
	}
	return classification{outcome: outcomeIgnore}
}

func isHexLen(s string, want int) bool {
	if len(s) != want {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
