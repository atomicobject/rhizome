package managed

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func (m *Managed) cleanupTaskDefinitions(ctx context.Context) error {
	familiesChecked := make(map[string]struct{})
	var deregistered []string
	var deleteRequested []string
	dipSeen := make(map[string]struct{})
	var failures []TaskDefinitionFailure

	families, err := m.listRunTaskDefinitionFamilies(ctx)
	if err != nil {
		return err
	}
	for _, f := range families {
		familiesChecked[f] = struct{}{}
	}
	active, err := m.listRunTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusActive, families)
	if err != nil {
		return err
	}
	for _, tdARN := range active {
		if _, err := m.ecs.DeregisterTaskDefinition(ctx, &ecs.DeregisterTaskDefinitionInput{
			TaskDefinition: aws.String(tdARN),
		}); err != nil {
			if isTaskDefinitionNotFound(err) {
				continue
			}
			reason := clientErrorCode(err)
			if reason == "" {
				reason = "DeregisterError"
			}
			failures = append(failures, TaskDefinitionFailure{
				ARN:    tdARN,
				Reason: reason,
				Detail: clientErrorMessage(err),
			})
			continue
		}
		deregistered = append(deregistered, tdARN)
	}

	families, err = m.listRunTaskDefinitionFamilies(ctx)
	if err != nil {
		return err
	}
	for _, f := range families {
		familiesChecked[f] = struct{}{}
	}
	inactive, err := m.listRunTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusInactive, families)
	if err != nil {
		return err
	}
	for start := 0; start < len(inactive); start += 10 {
		end := start + 10
		if end > len(inactive) {
			end = len(inactive)
		}
		batch := inactive[start:end]
		deleteRequested = append(deleteRequested, batch...)
		resp, err := m.ecs.DeleteTaskDefinitions(ctx, &ecs.DeleteTaskDefinitionsInput{
			TaskDefinitions: batch,
		})
		if err != nil {
			if isTaskDefinitionNotFound(err) {
				continue
			}
			reason := clientErrorCode(err)
			if reason == "" {
				reason = "DeleteError"
			}
			failures = append(failures, TaskDefinitionFailure{
				ARN:    strings.Join(batch, ","),
				Reason: reason,
				Detail: clientErrorMessage(err),
			})
			continue
		}
		for _, item := range resp.Failures {
			failures = append(failures, TaskDefinitionFailure{
				ARN:    aws.ToString(item.Arn),
				Reason: aws.ToString(item.Reason),
				Detail: aws.ToString(item.Detail),
			})
		}
		for _, td := range resp.TaskDefinitions {
			if td.Status == ecstypes.TaskDefinitionStatusDeleteInProgress && aws.ToString(td.TaskDefinitionArn) != "" {
				dipSeen[aws.ToString(td.TaskDefinitionArn)] = struct{}{}
			}
		}
	}

	dipRemaining, err := m.listRunTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusDeleteInProgress, nil)
	if err != nil {
		return err
	}
	for _, arn := range dipRemaining {
		dipSeen[arn] = struct{}{}
	}
	if len(dipRemaining) > 0 {
		deadline := m.now().Add(m.drainTimeout)
		for len(dipRemaining) > 0 && m.now().Before(deadline) {
			if err := m.sleep(ctx, m.pollInterval); err != nil {
				return wrapf(ErrCleanup, err, "wait DELETE_IN_PROGRESS task definitions")
			}
			dipRemaining, err = m.listRunTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusDeleteInProgress, nil)
			if err != nil {
				return err
			}
			for _, arn := range dipRemaining {
				dipSeen[arn] = struct{}{}
			}
		}
	}

	postFamilies, err := m.listRunTaskDefinitionFamilies(ctx)
	if err != nil {
		return err
	}
	for _, f := range postFamilies {
		familiesChecked[f] = struct{}{}
	}
	remainingActive, err := m.listRunTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusActive, postFamilies)
	if err != nil {
		return err
	}
	remainingInactive, err := m.listRunTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusInactive, postFamilies)
	if err != nil {
		return err
	}

	sort.Strings(dipRemaining)
	sort.Strings(remainingActive)
	sort.Strings(remainingInactive)

	evidence := &TaskDefinitionCleanupEvidence{
		FamiliesChecked:           sortedKeys(familiesChecked),
		Deregistered:              deregistered,
		DeleteRequested:           deleteRequested,
		DeleteInProgressSeen:      sortedKeys(dipSeen),
		DeleteInProgressRemaining: dipRemaining,
		RemainingActive:           remainingActive,
		RemainingInactive:         remainingInactive,
		Failures:                  failures,
	}
	m.mu.Lock()
	m.lastTDCleanup = evidence
	m.mu.Unlock()

	var errParts []string
	if len(failures) > 0 {
		errParts = append(errParts, fmt.Sprintf("delete_task_definitions failures: %+v", failures))
	}
	if len(dipRemaining) > 0 {
		errParts = append(errParts, fmt.Sprintf("task definitions still DELETE_IN_PROGRESS: %v", dipRemaining))
	}
	if len(remainingActive) > 0 {
		errParts = append(errParts, fmt.Sprintf("task definitions still ACTIVE: %v", remainingActive))
	}
	if len(remainingInactive) > 0 {
		errParts = append(errParts, fmt.Sprintf("task definitions still INACTIVE: %v", remainingInactive))
	}
	if len(errParts) > 0 {
		return errf(ErrCleanup, "%s", strings.Join(errParts, "; "))
	}
	return nil
}

func (m *Managed) listRunTaskDefinitionFamilies(ctx context.Context) ([]string, error) {
	families := make(map[string]struct{})
	var nextToken *string
	for {
		resp, err := m.ecs.ListTaskDefinitionFamilies(ctx, &ecs.ListTaskDefinitionFamiliesInput{
			FamilyPrefix: aws.String(m.run),
			Status:       ecstypes.TaskDefinitionFamilyStatusAll,
			NextToken:    nextToken,
		})
		if err != nil {
			return nil, wrapf(ErrCleanup, err, "list task definition families")
		}
		for _, fam := range resp.Families {
			if HasRunPrefix(fam, m.run) {
				families[fam] = struct{}{}
			}
		}
		if aws.ToString(resp.NextToken) == "" {
			break
		}
		nextToken = resp.NextToken
	}
	return sortedKeys(families), nil
}

func (m *Managed) isOwnedTaskDefinitionARN(arn, accountID string) bool {
	region, arnAccount, family, _, ok := ParseTaskDefinitionARN(arn)
	return ok && region == m.region && arnAccount == accountID && HasRunPrefix(family, m.run)
}

func (m *Managed) listRunTaskDefinitions(
	ctx context.Context,
	status ecstypes.TaskDefinitionStatus,
	families []string,
) ([]string, error) {
	accountID, err := m.getAccountID(ctx)
	if err != nil {
		return nil, err
	}
	targetFamilies := families
	if targetFamilies == nil {
		targetFamilies, err = m.listRunTaskDefinitionFamilies(ctx)
		if err != nil {
			return nil, err
		}
	}

	var candidates []string
	seen := make(map[string]struct{})
	listPages := func(prefix *string) error {
		var nextToken *string
		for {
			resp, err := m.ecs.ListTaskDefinitions(ctx, &ecs.ListTaskDefinitionsInput{
				FamilyPrefix: prefix,
				Status:       status,
				NextToken:    nextToken,
			})
			if err != nil {
				return err
			}
			for _, arn := range resp.TaskDefinitionArns {
				if _, exists := seen[arn]; !exists && m.isOwnedTaskDefinitionARN(arn, accountID) {
					seen[arn] = struct{}{}
					candidates = append(candidates, arn)
				}
			}
			if aws.ToString(resp.NextToken) == "" {
				return nil
			}
			nextToken = resp.NextToken
		}
	}
	for _, family := range targetFamilies {
		if err := listPages(aws.String(family)); err != nil {
			return nil, wrapf(ErrCleanup, err, "list task definitions for family %s", family)
		}
	}
	if status == ecstypes.TaskDefinitionStatusDeleteInProgress {
		if err := listPages(nil); err != nil {
			return nil, wrapf(ErrCleanup, err, "list account DELETE_IN_PROGRESS task definitions")
		}
	}

	owned := make([]string, 0, len(candidates))
	for _, arn := range candidates {
		tagResp, err := m.ecs.ListTagsForResource(ctx, &ecs.ListTagsForResourceInput{
			ResourceArn: aws.String(arn),
		})
		if err != nil {
			if isTaskDefinitionNotFound(err) {
				continue
			}
			return nil, wrapf(ErrCleanup, err, "list tags for task definition %s", arn)
		}
		if ecsTagsToMap(tagResp.Tags)["RunId"] == m.run {
			owned = append(owned, arn)
		}
	}
	return owned, nil
}
