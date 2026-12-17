package guard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
)

func (g *Guard) Rehearse(ctx context.Context) error {
	_, err := g.RehearseWithTimeout(ctx, 0)
	return err
}

func (g *Guard) RehearseWithTimeout(ctx context.Context, timeout time.Duration) (*RehearsalReport, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	info, err := g.requireInstalledGuard(ctx)
	if err != nil {
		return nil, err
	}
	authSecret, err := ValidateEventAuthSecret(g.eventAuthSecret)
	if err != nil {
		return nil, err
	}

	rsched := RehearsalScheduleName(g.run)
	cleaner := g.Cleaner()
	rschedStatus, _, rschedReason, err := cleaner.InspectScheduleOwnership(ctx, rsched, ScheduleOwnershipOptions{
		ExpectedReason:      "rehearsal",
		LambdaStatus:        OwnershipOwned,
		SchedulerRoleStatus: OwnershipOwned,
	})
	if err != nil {
		return nil, err
	}
	if rschedStatus != OwnershipMissing && rschedStatus != OwnershipOwned {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("refusing to rehearse over conflicting or ambiguous schedule %s: %s", rsched, rschedReason))
	}

	preInv, err := g.InventoryWithOptions(ctx, true)
	if err != nil {
		return nil, err
	}
	if !preInv.IsClean() {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("cannot rehearse while non-guard resources exist for %s: %d found", g.run, len(preInv.Residual)))
	}

	az, err := g.resolveAvailabilityZone(ctx)
	if err != nil {
		return nil, err
	}
	expiresAt := info.DeadlineUTC
	if expiresAt == "" {
		expiresAt = FormatUTC(g.clock().UTC().Add(g.ttl))
	}
	rehHex, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	rehearsalID := "reh-" + rehHex
	rstack := RehearsalStackName(g.run)
	rbucket := RehearsalBucketName(g.run, g.account)
	ralias := RehearsalAliasName(g.run)

	rehearsalTimeout := timeout
	if rehearsalTimeout <= 0 {
		rehearsalTimeout = max(g.rehearsalDelay+300*time.Second, g.waitTimeout)
	}

	report, runErr := g.runRehearsalBody(ctx, info, authSecret, az, expiresAt, rehearsalID, rstack, rbucket, ralias, rsched, rehearsalTimeout)
	if runErr != nil {
		// Caller cancellation skips in-flight recovery so abrupt interruption leaves discoverable tagged resources.
		if errors.Is(runErr, context.Canceled) {
			return nil, runErr
		}
		if _, cleanupErr := g.Cleaner().CleanupRehearsal(context.WithoutCancel(ctx), rehearsalID, false); cleanupErr != nil {
			return nil, wrapGuardError(ErrRehearsal, "rehearsal and recovery both failed", cleanupErr)
		}
		if errors.Is(runErr, ErrRehearsal) || errors.Is(runErr, ErrGuardState) {
			return nil, runErr
		}
		return nil, wrapGuardError(ErrRehearsal, "guard rehearsal failed", runErr)
	}
	g.rehearsed = true
	g.rehearsalReport = report
	return report, nil
}

func (g *Guard) runRehearsalBody(
	ctx context.Context,
	info *GuardInstallation,
	authSecret, az, expiresAt, rehearsalID, rstack, rbucket, ralias, rsched string,
	rehearsalTimeout time.Duration,
) (*RehearsalReport, error) {
	rOutputs, err := g.ensureStack(
		ctx,
		rstack,
		"rehearsal_stack.json",
		map[string]string{
			"RunId":            g.run,
			"AvailabilityZone": az,
			"ExpiresAt":        expiresAt,
		},
		baseCFNTags(g.run, rstack, expiresAt, RehearsalPurpose, rehearsalID),
		nil,
	)
	if err != nil {
		return nil, err
	}
	rSubnet := rOutputs["RehearsalSubnetId"]
	rSG := rOutputs["RehearsalSecurityGroupId"]

	// Detached ENI outside CloudFormation blocks naive stack deletion on partial failures.
	eniResp, err := g.clients.EC2.CreateNetworkInterface(ctx, &ec2.CreateNetworkInterfaceInput{
		SubnetId:    aws.String(rSubnet),
		Groups:      []string{rSG},
		Description: aws.String("Orphaned partial-creation rehearsal ENI for " + g.run),
		TagSpecifications: []ec2types.TagSpecification{
			{
				ResourceType: ec2types.ResourceTypeNetworkInterface,
				Tags:         baseEC2Tags(g.run, g.run+"-rehearsal-orphan-eni", expiresAt, RehearsalPurpose, rehearsalID),
			},
		},
	})
	if err != nil {
		return nil, err
	}
	rehearsalENIID := aws.ToString(eniResp.NetworkInterface.NetworkInterfaceId)

	if err := g.seedRehearsalBucket(ctx, rbucket, expiresAt, rehearsalID); err != nil {
		return nil, err
	}

	keyResp, err := g.clients.KMS.CreateKey(ctx, &kms.CreateKeyInput{
		Description: aws.String("Disposable rehearsal key for " + g.run),
		Tags: []kmstypes.Tag{
			{TagKey: aws.String(RunTagKey), TagValue: aws.String(g.run)},
			{TagKey: aws.String("Name"), TagValue: aws.String(g.run + "-rehearsal-key")},
			{TagKey: aws.String(PurposeTagKey), TagValue: aws.String(RehearsalPurpose)},
			{TagKey: aws.String(RehearsalIDTagKey), TagValue: aws.String(rehearsalID)},
			{TagKey: aws.String(ManagedByTagKey), TagValue: aws.String(ManagedByTagValue)},
		},
	})
	if err != nil {
		return nil, err
	}
	rehearsalKeyID := aws.ToString(keyResp.KeyMetadata.KeyId)
	if _, err := g.clients.KMS.CreateAlias(ctx, &kms.CreateAliasInput{
		AliasName:   aws.String(ralias),
		TargetKeyId: aws.String(rehearsalKeyID),
	}); err != nil {
		return nil, err
	}

	seededInv, err := g.InventoryWithOptions(ctx, true)
	if err != nil {
		return nil, err
	}
	seededIDs := make(map[string]struct{}, len(seededInv.Residual))
	for _, item := range seededInv.Residual {
		seededIDs[item.Identifier] = struct{}{}
	}
	for _, expectedID := range []string{rstack, rbucket, rehearsalENIID, rehearsalKeyID, ralias} {
		if _, ok := seededIDs[expectedID]; !ok {
			return nil, newTypedError(ErrRehearsal, fmt.Sprintf("inventory failed to detect seeded rehearsal resource %s", expectedID))
		}
	}

	fireAt := g.clock().UTC().Add(g.rehearsalDelay)
	notAfterWindow := min(max(300*time.Second, rehearsalTimeout.Truncate(time.Second)), 900*time.Second)
	notAfter := fireAt.Add(notAfterWindow)
	signedPayload, err := SignEventPayload(authSecret, map[string]any{
		"run":           g.run,
		"account":       g.account,
		"region":        Region,
		"keep_guard":    true,
		"reason":        "rehearsal",
		"rehearsal_id":  rehearsalID,
		"not_after_utc": FormatUTC(notAfter),
	})
	if err != nil {
		return nil, err
	}
	payloadBytes, err := MarshalCanonicalJSON(signedPayload)
	if err != nil {
		return nil, wrapGuardError(ErrRehearsal, "marshal rehearsal payload", err)
	}
	target := &schedtypes.Target{
		Arn:     aws.String(info.LambdaARN),
		RoleArn: aws.String(info.SchedulerRoleARN),
		Input:   aws.String(string(payloadBytes)),
		RetryPolicy: &schedtypes.RetryPolicy{
			MaximumEventAgeInSeconds: aws.Int32(300),
			MaximumRetryAttempts:     aws.Int32(2),
		},
	}
	if err := g.upsertRehearsalSchedule(ctx, rsched, fireAt, target); err != nil {
		return nil, err
	}

	var observedFirst *InventoryReport
	cleaned, err := g.waitUntil(ctx, func() (bool, error) {
		inv, err := g.InventoryWithOptions(ctx, true)
		if err != nil {
			return false, err
		}
		observedFirst = inv
		nonScheduleResidual := 0
		for _, r := range inv.Residual {
			if !(r.Service == "scheduler" && r.Identifier == rsched) {
				nonScheduleResidual++
			}
		}
		keyPending := false
		for _, p := range inv.PendingDeletions {
			if p.Identifier == rehearsalKeyID {
				keyPending = true
				break
			}
		}
		return nonScheduleResidual == 0 && keyPending, nil
	}, rehearsalTimeout)
	if err != nil {
		return nil, err
	}
	if !cleaned {
		rem := "unknown"
		if observedFirst != nil {
			rem = fmt.Sprintf("%d", len(observedFirst.Residual))
		}
		return nil, newTypedError(ErrRehearsal, fmt.Sprintf("independent expiry cleanup Lambda did not clean rehearsal resources within %.0fs (remaining=%s)", rehearsalTimeout.Seconds(), rem))
	}

	delStatus, _, delReason, err := g.Cleaner().InspectScheduleOwnership(ctx, rsched, ScheduleOwnershipOptions{
		ExpectedReason:      "rehearsal",
		ExpectedRehearsalID: rehearsalID,
		LambdaStatus:        OwnershipOwned,
		SchedulerRoleStatus: OwnershipOwned,
	})
	if err != nil {
		return nil, err
	}
	if delStatus == OwnershipOwned {
		if _, err := g.clients.Sched.DeleteSchedule(ctx, &scheduler.DeleteScheduleInput{
			Name:      aws.String(rsched),
			GroupName: aws.String(DefaultScheduleGroup),
		}); err != nil && !IsNotFound(err) {
			return nil, err
		}
	} else if delStatus != OwnershipMissing {
		return nil, newTypedError(ErrRehearsal, fmt.Sprintf("refusing to delete rehearsal schedule %s with unexpected ownership: %s", rsched, delReason))
	}

	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	repeatReport, err := g.Cleaner().CleanupRehearsal(ctx, rehearsalID, false)
	if err != nil {
		return nil, err
	}
	var matchedPending *PendingDeletion
	for i := range repeatReport.Inventory.PendingDeletions {
		if repeatReport.Inventory.PendingDeletions[i].Identifier == rehearsalKeyID {
			matchedPending = &repeatReport.Inventory.PendingDeletions[i]
			break
		}
	}
	if matchedPending == nil {
		return nil, newTypedError(ErrRehearsal, fmt.Sprintf("rehearsal KMS key %s missing from pending_deletions after repeat cleanup", rehearsalKeyID))
	}
	if matchedPending.DeletionDate == "" {
		return nil, newTypedError(ErrRehearsal, fmt.Sprintf("rehearsal KMS key %s is missing its scheduled deletion date", rehearsalKeyID))
	}

	postInv, err := g.InventoryWithOptions(ctx, true)
	if err != nil {
		return nil, err
	}
	if !postInv.IsClean() {
		return nil, newTypedError(ErrRehearsal, fmt.Sprintf("non-guard residue remained after rehearsal cleanup: %d found", len(postInv.Residual)))
	}
	if _, err := g.requireInstalledGuard(ctx); err != nil {
		return nil, err
	}

	return &RehearsalReport{
		Run:               g.run,
		Account:           g.account,
		Region:            Region,
		RehearsalStack:    rstack,
		RehearsalBucket:   rbucket,
		RehearsalKeyID:    rehearsalKeyID,
		RehearsalENIID:    rehearsalENIID,
		RehearsalSchedule: rsched,
		FirstInventory:    *observedFirst,
		RepeatCleanup:     *repeatReport,
		GuardStillArmed:   true,
	}, nil
}

func (g *Guard) seedRehearsalBucket(ctx context.Context, rbucket, expiresAt, rehearsalID string) error {
	if _, err := g.clients.S3.CreateBucket(ctx, &s3.CreateBucketInput{
		Bucket:          aws.String(rbucket),
		ObjectOwnership: s3types.ObjectOwnershipBucketOwnerEnforced,
		CreateBucketConfiguration: &s3types.CreateBucketConfiguration{
			Tags: baseS3Tags(g.run, g.run+"-rehearsal", expiresAt, RehearsalPurpose, rehearsalID),
		},
	}); err != nil {
		return err
	}
	if _, err := g.clients.S3.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{
		Bucket:              aws.String(rbucket),
		ExpectedBucketOwner: aws.String(g.account),
		PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(true),
			BlockPublicPolicy:     aws.Bool(true),
			RestrictPublicBuckets: aws.Bool(true),
		},
	}); err != nil {
		return err
	}
	if _, err := g.clients.S3.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
		Bucket:                  aws.String(rbucket),
		ExpectedBucketOwner:     aws.String(g.account),
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusEnabled},
	}); err != nil {
		return err
	}
	for _, obj := range []struct{ key, body string }{
		{"rehearsal/object.bin", "v1-synthetic-rehearsal-payload"},
		{"rehearsal/object.bin", "v2-synthetic-rehearsal-payload"},
		{"rehearsal/deleted.bin", "to-become-delete-marker"},
	} {
		if _, err := g.clients.S3.PutObject(ctx, &s3.PutObjectInput{
			Bucket:              aws.String(rbucket),
			Key:                 aws.String(obj.key),
			Body:                bytes.NewReader([]byte(obj.body)),
			ExpectedBucketOwner: aws.String(g.account),
		}); err != nil {
			return err
		}
	}
	if _, err := g.clients.S3.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket:              aws.String(rbucket),
		Key:                 aws.String("rehearsal/deleted.bin"),
		ExpectedBucketOwner: aws.String(g.account),
	}); err != nil {
		return err
	}
	_, err := g.clients.S3.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:              aws.String(rbucket),
		Key:                 aws.String("rehearsal/partial-multipart.bin"),
		ExpectedBucketOwner: aws.String(g.account),
	})
	return err
}
