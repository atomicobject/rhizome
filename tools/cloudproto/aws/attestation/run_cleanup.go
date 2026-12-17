package attestation

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

func listKeyTags(ctx context.Context, kmsClient KMSAPI, keyID string) (map[string]string, error) {
	tags := make(map[string]string)
	var marker *string
	for {
		resp, err := kmsClient.ListResourceTags(ctx, &kms.ListResourceTagsInput{
			KeyId:  aws.String(keyID),
			Marker: marker,
		})
		if err != nil {
			return nil, err
		}
		if resp == nil {
			break
		}
		for _, item := range resp.Tags {
			tags[aws.ToString(item.TagKey)] = aws.ToString(item.TagValue)
		}
		if !resp.Truncated || resp.NextMarker == nil || *resp.NextMarker == "" {
			break
		}
		marker = resp.NextMarker
	}
	return tags, nil
}

func disableAndScheduleKey(
	ctx context.Context,
	kmsClient KMSAPI,
	keyID, keyARN, run, vault, revision string,
	pendingWindowDays int32,
) (DeletionReport, error) {
	target := keyARN
	if target == "" {
		target = keyID
	}
	descOut, err := kmsClient.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(target)})
	if err != nil {
		return DeletionReport{}, err
	}
	if descOut == nil || descOut.KeyMetadata == nil {
		return DeletionReport{}, newVaultKeyError("KMS DescribeKey returned empty KeyMetadata")
	}
	meta := descOut.KeyMetadata
	resolvedID := aws.ToString(meta.KeyId)
	resolvedARN := aws.ToString(meta.Arn)
	currentState := meta.KeyState

	if currentState == kmstypes.KeyStatePendingDeletion {
		return DeletionReport{
			Run:                 run,
			Vault:               vault,
			Revision:            revision,
			KeyID:               resolvedID,
			KeyARN:              resolvedARN,
			Status:              "pending_deletion",
			KeyState:            string(currentState),
			DeletionDate:        formatTimeUTC(meta.DeletionDate),
			PendingWindowInDays: pendingWindowDays,
			AlreadyScheduled:    true,
		}, nil
	}

	switch currentState {
	case kmstypes.KeyStateEnabled:
		if _, err := kmsClient.DisableKey(ctx, &kms.DisableKeyInput{KeyId: aws.String(resolvedARN)}); err != nil {
			return DeletionReport{}, err
		}
	case kmstypes.KeyStateDisabled:
	default:
		return DeletionReport{}, newVaultKeyErrorf("cannot schedule deletion for KMS key in state %s", currentState)
	}

	sched, err := kmsClient.ScheduleKeyDeletion(ctx, &kms.ScheduleKeyDeletionInput{
		KeyId:               aws.String(resolvedARN),
		PendingWindowInDays: aws.Int32(pendingWindowDays),
	})
	if err != nil {
		return DeletionReport{}, err
	}
	finalState := kmstypes.KeyStatePendingDeletion
	finalKeyID := resolvedID
	finalWindow := pendingWindowDays
	var deletionDate string
	if sched != nil {
		if sched.KeyState != "" {
			finalState = sched.KeyState
		}
		if sched.KeyId != nil && *sched.KeyId != "" {
			finalKeyID = *sched.KeyId
		}
		if sched.PendingWindowInDays != nil {
			finalWindow = *sched.PendingWindowInDays
		}
		deletionDate = formatTimeUTC(sched.DeletionDate)
	}
	if finalState != kmstypes.KeyStatePendingDeletion {
		return DeletionReport{}, newVaultKeyErrorf("unexpected KMS key state after ScheduleKeyDeletion: %s", finalState)
	}
	return DeletionReport{
		Run:                 run,
		Vault:               vault,
		Revision:            revision,
		KeyID:               finalKeyID,
		KeyARN:              resolvedARN,
		Status:              "pending_deletion",
		KeyState:            string(finalState),
		DeletionDate:        deletionDate,
		PendingWindowInDays: finalWindow,
		AlreadyScheduled:    false,
	}, nil
}

// FindRunKeys lists customer-managed KMS keys tagged with RunId == run in the caller's region.
func FindRunKeys(ctx context.Context, clients AWSClients, run, expectedAccountID string) ([]KeyInventoryItem, error) {
	if err := validateAWSClients(clients); err != nil {
		return nil, err
	}
	if err := ValidateRunID(run); err != nil {
		return nil, err
	}
	if _, _, err := verifySessionAccount(ctx, clients.STS, expectedAccountID, ""); err != nil {
		return nil, err
	}

	var items []KeyInventoryItem
	var marker *string
	for {
		page, err := clients.KMS.ListKeys(ctx, &kms.ListKeysInput{Marker: marker})
		if err != nil {
			return nil, err
		}
		if page == nil {
			break
		}
		for _, entry := range page.Keys {
			kid := aws.ToString(entry.KeyId)
			descOut, err := clients.KMS.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(kid)})
			if err != nil {
				if code, ok := apiErrorCode(err); ok && code == "AccessDeniedException" {
					continue
				}
				return nil, err
			}
			if descOut == nil || descOut.KeyMetadata == nil {
				continue
			}
			meta := descOut.KeyMetadata
			if meta.KeyManager != kmstypes.KeyManagerTypeCustomer {
				continue
			}
			tags, err := listKeyTags(ctx, clients.KMS, aws.ToString(meta.Arn))
			if err != nil {
				if code, ok := apiErrorCode(err); ok && code == "AccessDeniedException" {
					continue
				}
				return nil, err
			}
			if tags["RunId"] != run {
				continue
			}
			items = append(items, KeyInventoryItem{
				KeyID:        aws.ToString(meta.KeyId),
				KeyARN:       aws.ToString(meta.Arn),
				KeyState:     string(meta.KeyState),
				DeletionDate: formatTimeUTC(meta.DeletionDate),
				Tags:         tags,
			})
		}
		if !page.Truncated || page.NextMarker == nil || *page.NextMarker == "" {
			break
		}
		marker = page.NextMarker
	}
	return items, nil
}

// CleanupRun disables and schedules deletion for all customer-managed KMS keys tagged with RunId == run.
func CleanupRun(
	ctx context.Context,
	clients AWSClients,
	run, expectedAccountID string,
	pendingWindowDays int32,
) ([]DeletionReport, error) {
	if pendingWindowDays == 0 {
		pendingWindowDays = DefaultPendingWindowDays
	}
	if pendingWindowDays < MinPendingWindowDays || pendingWindowDays > MaxPendingWindowDays {
		return nil, errors.New("pending_window_in_days must be between 7 and 30")
	}
	owned, err := FindRunKeys(ctx, clients, run, expectedAccountID)
	if err != nil {
		return nil, err
	}
	reports := make([]DeletionReport, 0, len(owned))
	for _, item := range owned {
		report, err := disableAndScheduleKey(
			ctx,
			clients.KMS,
			item.KeyID,
			item.KeyARN,
			run,
			item.Tags["VaultId"],
			item.Tags["RevisionId"],
			pendingWindowDays,
		)
		if err != nil {
			return reports, err
		}
		reports = append(reports, report)
	}
	return reports, nil
}
