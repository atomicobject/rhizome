package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
	"github.com/aws/smithy-go"
)

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := MarshalCanonicalJSON(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return raw
}

func TestPackagedLambdaExpiryExecutionAndCrossRunRejection(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	unowned := seedUnownedResources(f)
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := g.Create(ctx); err != nil {
		t.Fatalf("Create: %v", err)
	}
	info := g.Installation()
	var expiryPayload map[string]any
	_ = json.Unmarshal([]byte(aws.ToString(f.schedules[info.ScheduleName].Target.Input)), &expiryPayload)

	cloneWith := func(k string, v any) []byte {
		m := make(map[string]any, len(expiryPayload))
		for ek, ev := range expiryPayload {
			m[ek] = ev
		}
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
		return mustJSON(t, m)
	}

	if _, err := f.invokePackagedLambda(ctx, info.LambdaName, cloneWith("run", otherRun)); err == nil || !strings.Contains(err.Error(), "does not match pinned") {
		t.Fatalf("expected pinned run mismatch error, got %v", err)
	}
	if _, err := f.invokePackagedLambda(ctx, info.LambdaName, cloneWith("account", otherAccount)); !errors.Is(err, ErrAccountVerification) {
		t.Fatalf("expected ErrAccountVerification, got %v", err)
	}
	if _, err := f.invokePackagedLambda(ctx, info.LambdaName, cloneWith("auth_mac", nil)); !errors.Is(err, ErrGuardState) {
		t.Fatalf("expected ErrGuardState on missing auth_mac, got %v", err)
	}
	if _, err := f.invokePackagedLambda(ctx, info.LambdaName, mustJSON(t, expiryPayload)); err == nil || !strings.Contains(err.Error(), "premature expiry") {
		t.Fatalf("expected premature expiry rejection, got %v", err)
	}
	if f.stacks[testRun+"-network"] == nil || f.stacks[testRun+"-guard"] == nil {
		t.Fatalf("stacks should remain intact after rejected expiry")
	}

	f.now = fixedNow.Add(MaxTTL)
	res, err := f.invokePackagedLambda(ctx, info.LambdaName, mustJSON(t, expiryPayload))
	if err != nil {
		t.Fatalf("expiry Lambda execution failed: %v", err)
	}
	report := res.(*CleanupReport)
	if !report.IsClean() || report.GuardRemoved || f.stacks[testRun+"-network"] != nil || f.stacks[testRun+"-guard"] == nil {
		t.Fatalf("unexpected expiry result: %+v", report)
	}
	if err := g.Close(ctx); err != nil || !g.CloseReport().GuardRemoved || f.stacks[testRun+"-guard"] != nil || f.lambdas[info.LambdaName] != nil || f.schedules[info.ScheduleName] != nil {
		t.Fatalf("operator final Close failed: %v", err)
	}
	assertUnownedIntact(t, f, unowned)
}

func TestSignedReservationEventAndScopedRetirement(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	info := g.Installation()
	prefix := "arn:aws:ecs:" + Region + ":" + testAccount + ":"
	arn := prefix + "task/" + testRun + "/" + strings.Repeat("b", 32)
	makeTask := func() ecstypes.Task {
		return ecstypes.Task{
			TaskArn:           aws.String(arn),
			ClusterArn:        aws.String(prefix + "cluster/" + testRun),
			TaskDefinitionArn: aws.String(prefix + "task-definition/" + testRun + "-reserve:1"),
			Group:             aws.String(testRun + ":reserve"),
			StartedBy:         aws.String(testRun),
			DesiredStatus:     aws.String("RUNNING"),
			LastStatus:        aws.String("RUNNING"),
			Tags: []ecstypes.Tag{
				{Key: aws.String("Role"), Value: aws.String("reservation")},
				{Key: aws.String(RunTagKey), Value: aws.String(testRun)},
			},
		}
	}

	for _, mutator := range []func(*ecstypes.Task){
		func(tk *ecstypes.Task) { tk.TaskArn = aws.String("foreign") },
		func(tk *ecstypes.Task) { tk.ClusterArn = aws.String("foreign") },
		func(tk *ecstypes.Task) { tk.TaskDefinitionArn = aws.String("foreign") },
		func(tk *ecstypes.Task) { tk.Group = aws.String("foreign") },
		func(tk *ecstypes.Task) { tk.StartedBy = aws.String("foreign") },
		func(tk *ecstypes.Task) { tk.Tags = nil },
	} {
		tk := makeTask()
		mutator(&tk)
		f.ecsTasks[testRun] = map[string]*fakeECSTask{arn: {Task: tk}}
		if _, err := RetireReservation(ctx, f, testRun, testAccount, arn); !errors.Is(err, ErrGuard) {
			t.Fatalf("expected ErrGuard for mutated reservation task, got %v", err)
		}
	}

	tk := makeTask()
	f.ecsTasks[testRun] = map[string]*fakeECSTask{arn: {Task: tk}}
	ev, err := g.ReservationEvent(ctx, arn)
	if err != nil {
		t.Fatalf("ReservationEvent: %v", err)
	}
	tampered := make(map[string]any, len(ev))
	for k, v := range ev {
		tampered[k] = v
	}
	tampered["task"] = arn + "1"
	if _, err := f.invokePackagedLambda(ctx, info.LambdaName, mustJSON(t, tampered)); !errors.Is(err, ErrGuardState) {
		t.Fatalf("expected ErrGuardState on tampered task ARN, got %v", err)
	}
	if aws.ToString(f.ecsTasks[testRun][arn].Task.LastStatus) != "RUNNING" {
		t.Fatalf("tampered event stopped task")
	}

	res, err := f.invokePackagedLambda(ctx, info.LambdaName, mustJSON(t, ev))
	if err != nil {
		t.Fatalf("valid reservation event failed: %v", err)
	}
	if res.(ReservationResult).Retired != arn || aws.ToString(f.ecsTasks[testRun][arn].Task.LastStatus) != "STOPPED" {
		t.Fatalf("reservation task was not stopped: %+v", res)
	}
	callsBefore := len(f.calls)
	if _, err := RetireReservation(ctx, f, testRun, testAccount, arn); err != nil {
		t.Fatalf("idempotent RetireReservation failed: %v", err)
	}
	for _, c := range f.calls[callsBefore:] {
		if c.Op == "stop_task" {
			t.Fatalf("StopTask should not be called on already STOPPED reservation")
		}
	}
	if f.schedules[info.ScheduleName] == nil {
		t.Fatalf("reservation retirement must keep expiry schedule armed")
	}

	f.now = f.now.Add(3 * time.Minute)
	if _, err := f.invokePackagedLambda(ctx, info.LambdaName, mustJSON(t, ev)); err == nil || !strings.Contains(err.Error(), "expired reservation") {
		t.Fatalf("expected expired reservation rejection, got %v", err)
	}
}

func TestG02KMSAliasVerificationRejectsUnownedTargetKeys(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	unowned := seedUnownedResources(f)
	g := f.newGuard(t, testRun, testAccount)
	_ = g.Install(ctx, writeFakeBootstrap(t))

	untaggedKey := "key-untagged-customer"
	f.kmsKeys[untaggedKey] = &fakeKMSKey{
		KeyID:      untaggedKey,
		ARN:        "arn:aws:kms:" + Region + ":" + testAccount + ":key/" + untaggedKey,
		KeyManager: kmstypes.KeyManagerTypeCustomer,
		KeyState:   kmstypes.KeyStateEnabled,
	}
	ownedOut, _ := f.CreateKey(ctx, &kms.CreateKeyInput{
		Description: aws.String("Owned"),
		Tags:        []kmstypes.Tag{{TagKey: aws.String(RunTagKey), TagValue: aws.String(testRun)}},
	})
	ownedKey := aws.ToString(ownedOut.KeyMetadata.KeyId)
	ownedAlias := "alias/" + testRun + "-owned"
	unrelatedAlias := "alias/unrelated-custom-alias"
	foreignAliases := map[string]string{
		"alias/" + testRun + "-foreign-other":      unowned.otherKey,
		"alias/" + testRun + "-foreign-aws":        unowned.awsManagedKey,
		"alias/" + testRun + "-foreign-restricted": unowned.restrictedKey,
		"alias/" + testRun + "-foreign-untagged":   untaggedKey,
	}
	_, _ = f.CreateAlias(ctx, &kms.CreateAliasInput{AliasName: aws.String(ownedAlias), TargetKeyId: aws.String(ownedKey)})
	_, _ = f.CreateAlias(ctx, &kms.CreateAliasInput{AliasName: aws.String(unrelatedAlias), TargetKeyId: aws.String(ownedKey)})
	for aname, kid := range foreignAliases {
		_, _ = f.CreateAlias(ctx, &kms.CreateAliasInput{AliasName: aws.String(aname), TargetKeyId: aws.String(kid)})
	}
	dangling := "alias/" + testRun + "-dangling"
	f.kmsAliases[dangling] = kmstypes.AliasListEntry{AliasName: aws.String(dangling)}

	inv, err := g.InventoryWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	var invAliases []string
	for _, r := range inv.Residual {
		if r.Service == "kms" && r.Kind == "alias" {
			invAliases = append(invAliases, r.Identifier)
		}
	}
	if len(invAliases) != 1 || invAliases[0] != ownedAlias {
		t.Fatalf("expected only %s in inventory, got %v", ownedAlias, invAliases)
	}

	if err := g.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, exists := f.kmsAliases[ownedAlias]; exists || f.kmsKeys[ownedKey].KeyState != kmstypes.KeyStatePendingDeletion {
		t.Fatalf("owned KMS alias/key not cleaned properly")
	}
	for _, keep := range append([]string{unrelatedAlias, dangling}, mapKeys(foreignAliases)...) {
		if _, exists := f.kmsAliases[keep]; !exists {
			t.Fatalf("foreign/unverified alias %s was deleted", keep)
		}
	}
	if f.kmsKeys[untaggedKey].KeyState != kmstypes.KeyStateEnabled {
		t.Fatalf("untagged KMS key was touched")
	}
	assertUnownedIntact(t, f, unowned)
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestG03DuplicateAndDelayedRehearsalNeverTouchesActiveWorkload(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	unowned := seedUnownedResources(f)
	g := f.newGuard(t, testRun, testAccount)
	_ = g.Install(ctx, writeFakeBootstrap(t))

	if err := g.Rehearse(ctx); err != nil {
		t.Fatalf("Rehearse: %v", err)
	}
	capturedRehearsalPayload := f.lastScheduleInput[RehearsalScheduleName(testRun)]
	if capturedRehearsalPayload == "" {
		t.Fatalf("rehearsal schedule payload was not captured")
	}

	if err := g.Create(ctx); err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, _ = f.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(g.Bucket()), Key: aws.String("mailbox/active"), Body: bytes.NewReader([]byte("live"))})
	for _, s := range []string{"issuer", "managed", "direct", "identity"} {
		sname := testRun + "-" + s
		f.stacks[sname] = &fakeStack{Name: sname, Status: cfntypes.StackStatusCreateComplete, Tags: []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}}}
	}
	f.instances["i-activedirect1"] = &ec2types.Instance{
		InstanceId: aws.String("i-activedirect1"),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags:       []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-direct-0")}},
	}
	newerBucket := RehearsalBucketName(testRun, testAccount)
	f.buckets[newerBucket] = &fakeBucket{
		Name:       newerBucket,
		Owner:      testAccount,
		Versioning: s3types.BucketVersioningStatusEnabled,
		Tags: []s3types.Tag{
			{Key: aws.String(RunTagKey), Value: aws.String(testRun)},
			{Key: aws.String(PurposeTagKey), Value: aws.String(RehearsalPurpose)},
			{Key: aws.String(RehearsalIDTagKey), Value: aws.String("reh-ffffffffffffffff")},
		},
		Versions: []fakeS3Version{{Key: "fresh.bin", VersionID: "v1", Body: []byte("new")}},
	}

	f.now = fixedNow.Add(90 * time.Second)
	f.calls = nil
	res, err := f.invokePackagedLambda(ctx, testRun+"-expiry-cleanup", []byte(capturedRehearsalPayload))
	if err != nil {
		t.Fatalf("duplicate rehearsal replay failed: %v", err)
	}
	dupRep := res.(*CleanupReport)
	if !dupRep.IsClean() || dupRep.GuardRemoved || !dupRep.KeepGuard || len(dupRep.Actions) != 0 {
		t.Fatalf("duplicate rehearsal mutated state: %+v", dupRep)
	}
	for _, c := range f.calls {
		for _, mut := range []string{"delete_", "terminate_", "stop_", "disable_", "schedule_", "abort_", "batch_delete_", "deregister_", "update_"} {
			if strings.HasPrefix(c.Op, mut) {
				t.Fatalf("duplicate rehearsal executed mutating op: %+v", c)
			}
		}
	}
	if f.buckets[g.Bucket()] == nil || len(f.buckets[g.Bucket()].Versions) != 1 || f.buckets[newerBucket] == nil || len(f.buckets[newerBucket].Versions) != 1 {
		t.Fatalf("active or newer rehearsal bucket touched by delayed replay")
	}
	assertUnownedIntact(t, f, unowned)
}

func TestG03LambdaAuthenticatesEventsAndRejectsPrematureOrStaleTriggers(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	_ = g.Install(ctx, writeFakeBootstrap(t))
	_ = g.Create(ctx)
	info := g.Installation()
	fnName := info.LambdaName
	authSecret := f.lambdas[fnName].Env[EventAuthSecretEnv]
	var expiryPayload map[string]any
	_ = json.Unmarshal([]byte(aws.ToString(f.schedules[info.ScheduleName].Target.Input)), &expiryPayload)

	sign := func(m map[string]any) []byte {
		s, err := SignEventPayload(authSecret, m)
		if err != nil {
			t.Fatalf("SignEventPayload: %v", err)
		}
		return mustJSON(t, s)
	}

	badCases := []struct {
		raw  []byte
		want string
	}{
		{[]byte("null"), "JSON object"},
		{[]byte("{}"), "does not match pinned"},
		{sign(map[string]any{"run": testRun, "account": testAccount, "region": Region, "keep_guard": true, "deadline_utc": info.DeadlineUTC, "reason": "expiry"}), "keep_guard=false"},
		{sign(map[string]any{"run": testRun, "account": testAccount, "region": Region, "keep_guard": false, "reason": "rehearsal", "rehearsal_id": "reh-0123456789abcdef", "not_after_utc": FormatUTC(fixedNow.Add(300 * time.Second))}), "keep_guard=true"},
		{sign(map[string]any{"run": testRun, "account": testAccount, "region": Region, "keep_guard": false, "reason": "manual"}), "unsupported cleanup event reason"},
		{sign(map[string]any{"run": testRun, "account": testAccount, "region": Region, "keep_guard": false, "deadline_utc": FormatUTC(fixedNow), "reason": "expiry"}), "does not match pinned DEADLINE_UTC"},
	}

	f.calls = nil
	for _, tc := range badCases {
		if _, err := f.invokePackagedLambda(ctx, fnName, tc.raw); err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
			t.Fatalf("expected error containing %q for %s, got %v", tc.want, tc.raw, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("rejected events must make zero AWS calls, got %+v", f.calls)
	}

	deadlineDT := fixedNow.Add(MaxTTL)
	f.now = deadlineDT.Add(-time.Second)
	if _, err := f.invokePackagedLambda(ctx, fnName, mustJSON(t, expiryPayload)); err == nil || !strings.Contains(err.Error(), "premature expiry") {
		t.Fatalf("expected premature expiry rejection, got %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("premature expiry made AWS calls: %+v", f.calls)
	}

	staleReh := sign(map[string]any{
		"run":           testRun,
		"account":       testAccount,
		"region":        Region,
		"keep_guard":    true,
		"reason":        "rehearsal",
		"rehearsal_id":  "reh-0123456789abcdef",
		"not_after_utc": FormatUTC(fixedNow.Add(300 * time.Second)),
	})
	f.now = fixedNow.Add(301 * time.Second)
	if _, err := f.invokePackagedLambda(ctx, fnName, staleReh); err == nil || !strings.Contains(err.Error(), "expired rehearsal") {
		t.Fatalf("expected expired rehearsal rejection, got %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("expired rehearsal made AWS calls")
	}

	savedSecret := f.lambdas[fnName].Env[EventAuthSecretEnv]
	delete(f.lambdas[fnName].Env, EventAuthSecretEnv)
	f.now = deadlineDT
	if _, err := f.invokePackagedLambda(ctx, fnName, mustJSON(t, expiryPayload)); err == nil || !strings.Contains(err.Error(), EventAuthSecretEnv) {
		t.Fatalf("expected EVENT_AUTH_SECRET failure, got %v", err)
	}
	f.lambdas[fnName].Env[EventAuthSecretEnv] = savedSecret

	if _, err := f.invokePackagedLambda(ctx, fnName, mustJSON(t, expiryPayload)); err != nil {
		t.Fatalf("valid expiry failed: %v", err)
	}
	if err := g.Close(ctx); err != nil || !g.CloseReport().GuardRemoved {
		t.Fatalf("operator Close after expiry failed: %v", err)
	}
}

func TestGuardRoleBoundaryAndForeignRoleOwnershipBlocks(t *testing.T) {
	ctx := context.Background()
	for _, suffix := range []string{"expiry-cleanup-role", "expiry-scheduler-role"} {
		f := newFakeAWS()
		g := f.newGuard(t, testRun, testAccount)
		_ = g.Install(ctx, writeFakeBootstrap(t))
		role := testRun + "-" + suffix
		f.iamRoles[role].PermissionsBoundary = nil
		if err := g.Close(ctx); !errors.Is(err, ErrResidualResources) {
			t.Fatalf("missing boundary on %s must block Close, got %v", role, err)
		}
		if f.iamRoles[role] == nil || f.schedules[testRun+"-expiry-cleanup"] == nil || f.lambdas[testRun+"-expiry-cleanup"] == nil || f.stacks[testRun+"-guard"] == nil {
			t.Fatalf("guard resources must stay untouched when boundary missing on %s", role)
		}
	}

	for _, suffix := range []string{"expiry-cleanup-role", "expiry-scheduler-role"} {
		f := newFakeAWS()
		g := f.newGuard(t, testRun, testAccount)
		_ = g.Install(ctx, writeFakeBootstrap(t))
		delete(f.schedules, testRun+"-expiry-cleanup")
		delete(f.lambdas, testRun+"-expiry-cleanup")
		role := testRun + "-" + suffix
		f.iamRoles[role].Tags = []iamtypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}}
		if err := g.Close(ctx); !errors.Is(err, ErrResidualResources) {
			t.Fatalf("foreign tag on %s must block guard stack delete, got %v", role, err)
		}
		if f.iamRoles[role] == nil || f.stacks[testRun+"-guard"] == nil {
			t.Fatalf("guard stack deleted despite foreign guard role %s", role)
		}
	}
}

func TestG04ConflictingInstallAndAmbiguousOwnershipFailClosed(t *testing.T) {
	ctx := context.Background()
	boot := writeFakeBootstrap(t)

	f1 := newFakeAWS()
	conflictRole := testRun + "-expiry-cleanup-role"
	f1.iamRoles[conflictRole] = &fakeRole{
		RoleName:       conflictRole,
		ARN:            "arn:aws:iam::" + testAccount + ":role/" + conflictRole,
		Tags:           []iamtypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}},
		InlinePolicies: map[string]struct{}{},
	}
	if err := f1.newGuard(t, testRun, testAccount).Install(ctx, boot); !errors.Is(err, ErrGuardState) || f1.stacks[testRun+"-guard"] != nil {
		t.Fatalf("expected conflicting role to block Install, got %v", err)
	}

	f2 := newFakeAWS()
	fnName := testRun + "-expiry-cleanup"
	f2.lambdas[fnName] = &fakeLambda{
		Name:    fnName,
		ARN:     ExpectedCleanupLambdaARN(testAccount, testRun),
		Role:    "arn:aws:iam::" + testAccount + ":role/foreign-admin-role",
		ZipFile: []byte("foreign-code"),
		Env:     map[string]string{"RUN_ID": testRun, "EXPECTED_ACCOUNT": testAccount, "EXPECTED_REGION": Region},
		Tags:    map[string]string{RunTagKey: testRun, ManagedByTagKey: ManagedByTagValue},
		State:   lambdatypes.StateActive,
	}
	if err := f2.newGuard(t, testRun, testAccount).Install(ctx, boot); !errors.Is(err, ErrGuardState) || string(f2.lambdas[fnName].ZipFile) != "foreign-code" {
		t.Fatalf("expected conflicting Lambda to block Install, got %v", err)
	}

	f3 := newFakeAWS()
	schedName := ExpiryScheduleName(testRun)
	f3.schedules[schedName] = &fakeSchedule{
		Name:      schedName,
		GroupName: DefaultScheduleGroup,
		State:     schedtypes.ScheduleStateEnabled,
		Target: &schedtypes.Target{
			Arn:     aws.String("arn:aws:lambda:" + Region + ":" + testAccount + ":function:other-fn"),
			RoleArn: aws.String("arn:aws:iam::" + testAccount + ":role/other-role"),
			Input:   aws.String(`{"other":true}`),
		},
	}
	if err := f3.newGuard(t, testRun, testAccount).Install(ctx, boot); !errors.Is(err, ErrGuardState) {
		t.Fatalf("expected conflicting expiry schedule to block Install, got %v", err)
	}

	f4 := newFakeAWS()
	g4 := f4.newGuard(t, testRun, testAccount)
	_ = g4.Install(ctx, boot)
	info4 := g4.Installation()
	rsched := RehearsalScheduleName(testRun)
	f4.schedules[rsched] = &fakeSchedule{
		Name:      rsched,
		GroupName: DefaultScheduleGroup,
		State:     schedtypes.ScheduleStateEnabled,
		Target: &schedtypes.Target{
			Arn:     aws.String(info4.LambdaARN),
			RoleArn: aws.String("arn:aws:iam::" + testAccount + ":role/foreign-scheduler-role"),
			Input:   aws.String(`{"run":"` + testRun + `","account":"` + testAccount + `","region":"us-east-1","reason":"rehearsal","keep_guard":true}`),
		},
	}
	if err := g4.Rehearse(ctx); !errors.Is(err, ErrGuardState) || f4.stacks[testRun+"-rehearsal"] != nil {
		t.Fatalf("expected conflicting rehearsal schedule to block Rehearse before seeding, got %v", err)
	}
	delete(f4.schedules, rsched)

	injected := false
	f4.onCreateAlias = func(string, string) {
		if !injected {
			injected = true
			f4.mu.Lock()
			f4.schedules[rsched] = &fakeSchedule{
				Name:      rsched,
				GroupName: DefaultScheduleGroup,
				State:     schedtypes.ScheduleStateEnabled,
				Target: &schedtypes.Target{
					Arn:     aws.String("arn:aws:lambda:" + Region + ":" + testAccount + ":function:raced-foreign-fn"),
					RoleArn: aws.String("arn:aws:iam::" + testAccount + ":role/raced-foreign-role"),
					Input:   aws.String(`{"other":true}`),
				},
			}
			f4.mu.Unlock()
		}
	}
	if err := g4.Rehearse(ctx); !errors.Is(err, ErrGuardState) || f4.schedules[rsched] == nil || f4.stacks[testRun+"-rehearsal"] != nil {
		t.Fatalf("raced foreign schedule must fail closed and clean only seeded rehearsal, got %v", err)
	}
	f4.onCreateAlias = nil
	delete(f4.schedules, rsched)

	origInput := aws.ToString(f4.schedules[info4.ScheduleName].Target.Input)
	var tampered map[string]any
	_ = json.Unmarshal([]byte(origInput), &tampered)
	tampered["auth_mac"] = strings.Repeat("f", 64)
	f4.schedules[info4.ScheduleName].Target.Input = aws.String(string(mustJSON(t, tampered)))
	if err := g4.Create(ctx); !errors.Is(err, ErrGuardState) {
		t.Fatalf("tampered expiry MAC must fail Create, got %v", err)
	}
	f4.schedules[info4.ScheduleName].Target.Input = aws.String(origInput)

	f5 := newFakeAWS()
	g5 := f5.newGuard(t, testRun, testAccount)
	_ = g5.Install(ctx, boot)
	delete(f5.lambdas, fnName)
	if err := g5.Close(ctx); !errors.Is(err, ErrResidualResources) || f5.schedules[schedName] == nil {
		t.Fatalf("missing target Lambda must block schedule delete, got %v", err)
	}

	f6 := newFakeAWS()
	g6 := f6.newGuard(t, testRun, testAccount)
	_ = g6.Install(ctx, boot)
	f6.iamRoles[SchedulerRoleName(testRun)].Tags = nil
	if err := g6.Close(ctx); !errors.Is(err, ErrResidualResources) || f6.schedules[schedName] == nil {
		t.Fatalf("untagged scheduler role must block schedule delete, got %v", err)
	}

	f7 := newFakeAWS()
	g7 := f7.newGuard(t, testRun, testAccount)
	_ = g7.Install(ctx, boot)
	f7.lambdas[fnName].Role = "arn:aws:iam::" + testAccount + ":role/foreign-role"
	if err := g7.Close(ctx); !errors.Is(err, ErrResidualResources) || f7.schedules[schedName] == nil || f7.lambdas[fnName] == nil {
		t.Fatalf("ambiguous cleanup Lambda role must preserve schedule and Lambda, got %v", err)
	}

	f8 := newFakeAWS()
	g8 := f8.newGuard(t, testRun, testAccount)
	_ = g8.Install(ctx, boot)
	badFn := testRun + "-authorizer-always-allow"
	f8.lambdas[badFn] = &fakeLambda{
		Name:  badFn,
		ARN:   "arn:aws:lambda:" + Region + ":" + testAccount + ":function:" + badFn,
		Role:  "arn:aws:iam::" + testAccount + ":role/shared-prod-role",
		Tags:  map[string]string{RunTagKey: testRun},
		State: lambdatypes.StateActive,
		Env:   map[string]string{},
	}
	if err := g8.Close(ctx); !errors.Is(err, ErrResidualResources) || f8.lambdas[badFn] == nil || f8.schedules[schedName] == nil {
		t.Fatalf("non-guard Lambda with foreign role must fail closed, got %v", err)
	}

	f9 := newFakeAWS()
	g9 := f9.newGuard(t, testRun, testAccount)
	_ = g9.Install(ctx, boot)
	foreignSched := testRun + "-other-team"
	f9.schedules[foreignSched] = &fakeSchedule{
		Name:      foreignSched,
		GroupName: DefaultScheduleGroup,
		State:     schedtypes.ScheduleStateEnabled,
		Target: &schedtypes.Target{
			Arn:     aws.String("arn:aws:lambda:" + Region + ":" + testAccount + ":function:other-team-fn"),
			RoleArn: aws.String("arn:aws:iam::" + testAccount + ":role/other-team-role"),
			Input:   aws.String(`{"team":"other"}`),
		},
	}
	if err := g9.Close(ctx); err != nil || !g9.CloseReport().GuardRemoved || f9.schedules[foreignSched] == nil || f9.schedules[schedName] != nil {
		t.Fatalf("foreign run-prefixed schedule must remain untouched and not block Close: %v", err)
	}
}

func TestG05FailClosedDiscoveryPartialErrorsAndDeletionOrder(t *testing.T) {
	ctx := context.Background()
	boot := writeFakeBootstrap(t)

	f1 := newFakeAWS()
	g1 := f1.newGuard(t, testRun, testAccount)
	var apiError smithy.APIError

	f1.denyCognitoList = true
	if _, err := g1.Inventory(ctx); !errors.As(err, &apiError) {
		t.Fatalf("expected APIError on Cognito AccessDenied, got %v", err)
	}
	f1.denyCognitoList = false

	f1.denyAVPList = true
	if _, err := g1.Inventory(ctx); !errors.As(err, &apiError) {
		t.Fatalf("expected APIError on AVP AccessDenied, got %v", err)
	}
	f1.denyAVPList = false

	blockedBucket := testRun + "-blocked-tags"
	f1.buckets[blockedBucket] = &fakeBucket{
		Name:       blockedBucket,
		Owner:      testAccount,
		Versioning: s3types.BucketVersioningStatusSuspended,
		Tags:       []s3types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	f1.denyBucketTagging[blockedBucket] = true
	if _, err := g1.Inventory(ctx); !errors.As(err, &apiError) {
		t.Fatalf("expected APIError on S3 GetBucketTagging AccessDenied, got %v", err)
	}

	f2 := newFakeAWS()
	g2 := f2.newGuard(t, testRun, testAccount)
	_ = g2.Install(ctx, boot)
	unver := testRun + "-unversioned"
	f2.buckets[unver] = &fakeBucket{
		Name:       unver,
		Owner:      testAccount,
		Versioning: s3types.BucketVersioningStatusSuspended,
		Tags:       []s3types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
		Versions:   []fakeS3Version{{Key: "stuck.bin", VersionID: "null", Body: []byte("x")}},
	}
	f2.failS3DeleteKeys["stuck.bin"] = true
	err2 := g2.Close(ctx)
	var resErr2 *ResidualResourcesError
	if !errors.As(err2, &resErr2) || resErr2.Report.GuardRemoved || f2.schedules[ExpiryScheduleName(testRun)] == nil {
		t.Fatalf("expected S3 partial delete failure to keep guard armed, got %v", err2)
	}
	if !strings.Contains(strings.Join(resErr2.Report.Errors, "\n"), "s3:delete_objects") {
		t.Fatalf("expected s3:delete_objects error recorded, got %v", resErr2.Report.Errors)
	}

	f3 := newFakeAWS()
	g3 := f3.newGuard(t, testRun, testAccount)
	_ = g3.Install(ctx, boot)
	f3.ecrRepos[testRun+"-repo"] = &fakeECRRepo{
		Name:   testRun + "-repo",
		ARN:    "arn:aws:ecr:" + Region + ":" + testAccount + ":repository/" + testRun + "-repo",
		Tags:   []ecrtypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
		Images: []ecrtypes.ImageIdentifier{{ImageDigest: aws.String("sha256:stuck")}},
	}
	f3.failECRDeleteDigests["sha256:stuck"] = true
	err3 := g3.Close(ctx)
	var resErr3 *ResidualResourcesError
	if !errors.As(err3, &resErr3) || resErr3.Report.GuardRemoved {
		t.Fatalf("expected ECR partial delete failure to keep guard armed, got %v", err3)
	}
	if !strings.Contains(strings.Join(resErr3.Report.Errors, "\n"), "ecr:batch_delete_image") {
		t.Fatalf("expected ecr:batch_delete_image error recorded, got %v", resErr3.Report.Errors)
	}

	f4 := newFakeAWS()
	g4 := f4.newGuard(t, testRun, testAccount)
	_ = g4.Install(ctx, boot)
	f4.cognitoPools["us-east-1_dompool"] = &fakeCognitoPool{
		ID:     "us-east-1_dompool",
		Name:   testRun + "-users",
		Domain: testRun + "-auth",
		Tags:   map[string]string{RunTagKey: testRun},
	}
	vpcID := f4.nextIDLocked("vpc")
	f4.vpcs[vpcID] = &ec2types.Vpc{VpcId: aws.String(vpcID), CidrBlock: aws.String(VPCCIDR), State: ec2types.VpcStateAvailable, Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-vpc")}}}
	sgA := f4.nextIDLocked("sg")
	sgB := f4.nextIDLocked("sg")
	f4.securityGroups[sgA] = &ec2types.SecurityGroup{
		GroupId:             aws.String(sgA),
		GroupName:           aws.String(testRun + "-sg-a"),
		VpcId:               aws.String(vpcID),
		IpPermissions:       []ec2types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String(sgB)}}}},
		IpPermissionsEgress: []ec2types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String(sgB)}}}},
		Tags:                []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-sg-a")}},
	}
	f4.securityGroups[sgB] = &ec2types.SecurityGroup{
		GroupId:             aws.String(sgB),
		GroupName:           aws.String(testRun + "-sg-b"),
		VpcId:               aws.String(vpcID),
		IpPermissions:       []ec2types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String(sgA)}}}},
		IpPermissionsEgress: []ec2types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String(sgA)}}}},
		Tags:                []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-sg-b")}},
	}
	f4.calls = nil
	rep4, err := g4.CloseWithReport(ctx)
	if err != nil || !rep4.IsClean() || !rep4.GuardRemoved || len(f4.cognitoPools) != 0 || len(f4.securityGroups) != 0 || len(f4.vpcs) != 0 {
		t.Fatalf("Cognito domain + cross-SG cleanup failed: err=%v rep=%+v", err, rep4)
	}
	domIdx, poolIdx, maxRevokeIdx, minSGDelIdx := -1, -1, -1, len(f4.calls)
	for i, c := range f4.calls {
		switch c.Op {
		case "delete_user_pool_domain":
			domIdx = i
		case "delete_user_pool":
			poolIdx = i
		case "revoke_security_group_ingress", "revoke_security_group_egress":
			maxRevokeIdx = i
		case "delete_security_group":
			if i < minSGDelIdx {
				minSGDelIdx = i
			}
		}
	}
	if domIdx < 0 || poolIdx < 0 || domIdx >= poolIdx {
		t.Fatalf("expected delete_user_pool_domain before delete_user_pool (dom=%d pool=%d)", domIdx, poolIdx)
	}
	if maxRevokeIdx < 0 || minSGDelIdx == len(f4.calls) || maxRevokeIdx >= minSGDelIdx {
		t.Fatalf("expected SG rule revocations before delete_security_group (revoke=%d del=%d)", maxRevokeIdx, minSGDelIdx)
	}
}
