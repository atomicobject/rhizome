package guard

import (
	"bytes"
	"context"
	"errors"
	"slices"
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
)

func TestFullMultiWorkerDependencyOrderedCloseAndIdempotency(t *testing.T) {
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

	_, _ = f.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(g.Bucket()), Key: aws.String("mailbox/req-1"), Body: bytes.NewReader([]byte("cipher-1"))})
	_, _ = f.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(g.Bucket()), Key: aws.String("mailbox/req-1"), Body: bytes.NewReader([]byte("cipher-2"))})
	_, _ = f.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(g.Bucket()), Key: aws.String("mailbox/old"), Body: bytes.NewReader([]byte("gone"))})
	_, _ = f.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(g.Bucket()), Key: aws.String("mailbox/old")})
	_, _ = f.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(g.Bucket()), Key: aws.String("mailbox/part")})

	for _, suffix := range []string{"issuer", "managed", "direct", "identity"} {
		sname := testRun + "-" + suffix
		f.stacks[sname] = &fakeStack{
			Name:   sname,
			Status: cfntypes.StackStatusCreateComplete,
			Tags:   []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
		}
		f.stackResources[sname] = &fakeStackResources{}
	}

	f.ecsClusters[testRun] = &ecstypes.Cluster{
		ClusterName: aws.String(testRun),
		ClusterArn:  aws.String("arn:aws:ecs:" + Region + ":" + testAccount + ":cluster/" + testRun),
		Status:      aws.String("ACTIVE"),
		Tags:        []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	svcARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":service/" + testRun + "/" + testRun + "-pause"
	f.ecsServices[testRun] = map[string]*fakeECSService{svcARN: {ARN: svcARN, DesiredCount: 1}}
	taskARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task/" + testRun + "/task-1"
	f.ecsTasks[testRun] = map[string]*fakeECSTask{taskARN: {Task: ecstypes.Task{TaskArn: aws.String(taskARN), LastStatus: aws.String("RUNNING")}}}
	ciARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":container-instance/" + testRun + "/ci-1"
	managedEC2 := "i-ecsmanaged1"
	f.ecsContainerInstances[testRun] = map[string]*fakeECSCI{ciARN: {ARN: ciARN, EC2InstanceID: managedEC2, Status: "ACTIVE"}}
	f.instances[managedEC2] = &ec2types.Instance{
		InstanceId: aws.String(managedEC2),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String(RunTagKey), Value: aws.String(testRun)},
			{Key: aws.String("Name"), Value: aws.String(testRun + "-managed-host-0")},
			{Key: aws.String("aws:ecs:clusterName"), Value: aws.String(testRun)},
			{Key: aws.String("AmazonECSManaged"), Value: aws.String("true")},
		},
	}
	f.ecsCapacityProviders[testRun+"-cp"] = &ecstypes.CapacityProvider{
		Name:                     aws.String(testRun + "-cp"),
		Cluster:                  aws.String(testRun),
		Type:                     ecstypes.CapacityProviderTypeManagedInstances,
		ManagedInstancesProvider: &ecstypes.ManagedInstancesProvider{},
		Status:                   ecstypes.CapacityProviderStatusActive,
		Tags:                     []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	tdARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "-reader:1"
	f.ecsTaskDefs[tdARN] = &fakeTaskDef{
		Family: testRun + "-reader",
		Status: ecstypes.TaskDefinitionStatusActive,
		Tags:   []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	f.stackResources[testRun+"-managed"] = &fakeStackResources{ECSClusters: []string{testRun}}

	directEC2 := "i-direct0001"
	f.instances[directEC2] = &ec2types.Instance{
		InstanceId: aws.String(directEC2),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String(RunTagKey), Value: aws.String(testRun)},
			{Key: aws.String("Name"), Value: aws.String(testRun + "-direct-0")},
		},
	}
	repoName := testRun + "-guest"
	f.ecrRepos[repoName] = &fakeECRRepo{
		Name:   repoName,
		ARN:    "arn:aws:ecr:" + Region + ":" + testAccount + ":repository/" + repoName,
		Tags:   []ecrtypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
		Images: []ecrtypes.ImageIdentifier{{ImageDigest: aws.String("sha256:aaa111")}, {ImageDigest: aws.String("sha256:bbb222")}},
	}
	keyOut, _ := f.CreateKey(ctx, &kms.CreateKeyInput{
		Description: aws.String("Vault key for " + testRun),
		Tags:        []kmstypes.Tag{{TagKey: aws.String(RunTagKey), TagValue: aws.String(testRun)}},
	})
	vaultKeyID := aws.ToString(keyOut.KeyMetadata.KeyId)
	_, _ = f.CreateAlias(ctx, &kms.CreateAliasInput{AliasName: aws.String("alias/" + testRun + "-vault-a"), TargetKeyId: aws.String(vaultKeyID)})

	authFn := testRun + "-authorizer"
	f.lambdas[authFn] = &fakeLambda{
		Name:  authFn,
		ARN:   "arn:aws:lambda:" + Region + ":" + testAccount + ":function:" + authFn,
		Role:  "arn:aws:iam::" + testAccount + ":role/" + testRun + "-authorizer-role",
		Tags:  map[string]string{RunTagKey: testRun},
		State: lambdatypes.StateActive,
		Env:   map[string]string{},
	}
	f.logGroups["/ecs/"+testRun] = &fakeLogGroup{
		Name: "/ecs/" + testRun,
		ARN:  "arn:aws:logs:" + Region + ":" + testAccount + ":log-group:/ecs/" + testRun + ":*",
		Tags: map[string]string{RunTagKey: testRun},
	}
	f.cognitoPools["us-east-1_runpool"] = &fakeCognitoPool{
		ID:   "us-east-1_runpool",
		Name: testRun + "-users",
		Tags: map[string]string{RunTagKey: testRun},
	}
	f.avpStores["ps-run1"] = &fakeAVPStore{
		ID:   "ps-run1",
		ARN:  "arn:aws:verifiedpermissions::" + testAccount + ":policy-store/ps-run1",
		Tags: map[string]string{RunTagKey: testRun},
	}

	f.calls = nil
	freshGuard := f.newGuard(t, testRun, testAccount)
	if err := freshGuard.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	report := freshGuard.CloseReport()
	if report == nil || !report.IsClean() || !report.GuardRemoved || len(report.Residual()) != 0 {
		t.Fatalf("unexpected close report: %+v", report)
	}
	if len(report.PendingDeletions()) != 1 || report.PendingDeletions()[0].Identifier != vaultKeyID ||
		report.PendingDeletions()[0].DeletionDate != "2026-12-23T21:30:00Z" ||
		f.kmsKeys[vaultKeyID].PendingWindowInDays != KMSPendingWindowDays {
		t.Fatalf("unexpected pending KMS deletion: %+v", report.PendingDeletions())
	}
	if f.instances[directEC2].State.Name != ec2types.InstanceStateNameTerminated ||
		f.instances[managedEC2].State.Name != ec2types.InstanceStateNameTerminated {
		t.Fatalf("expected direct and managed EC2 terminated")
	}
	if !slices.Contains(f.terminatedEC2IDs, directEC2) || slices.Contains(f.terminatedEC2IDs, managedEC2) {
		t.Fatalf("EC2 TerminateInstances must target direct only, got %v", f.terminatedEC2IDs)
	}

	idxOf := func(prefix string) int {
		for i, act := range report.Actions {
			if strings.HasPrefix(act, prefix) {
				return i
			}
		}
		t.Fatalf("missing action starting with %q in %v", prefix, report.Actions)
		return -1
	}
	orderedPairs := [][2]string{
		{"ecs:stop_task", "ecs:delete_service"},
		{"ecs:delete_service", "ecs:delete_capacity_provider"},
		{"ecs:delete_capacity_provider", "ecs:delete_cluster"},
		{"ecs:delete_cluster", "cloudformation:delete_stack " + testRun + "-managed"},
		{"cloudformation:delete_stack " + testRun + "-managed", "cloudformation:delete_stack " + testRun + "-identity"},
		{"cloudformation:delete_stack " + testRun + "-identity", "cloudformation:delete_stack " + testRun + "-network"},
		{"cloudformation:delete_stack " + testRun + "-network", "scheduler:delete_schedule " + testRun + "-expiry-cleanup"},
		{"cloudformation:delete_stack " + testRun + "-network", "cloudformation:delete_stack " + testRun + "-guard"},
	}
	for _, p := range orderedPairs {
		if idxOf(p[0]) >= idxOf(p[1]) {
			t.Fatalf("dependency order violated: %q should precede %q", p[0], p[1])
		}
	}
	assertUnownedIntact(t, f, unowned)

	repeat, err := freshGuard.CloseWithReport(ctx)
	if err != nil || !repeat.IsClean() || len(repeat.PendingDeletions()) != 1 || repeat.PendingDeletions()[0].Identifier != vaultKeyID {
		t.Fatalf("repeat Close failed: err=%v rep=%+v", err, repeat)
	}
}

func TestInterruptedPartialCreationCleanupAndRetry(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	unowned := seedUnownedResources(f)
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	f.stacks[testRun+"-network"] = &fakeStack{
		Name:   testRun + "-network",
		Status: cfntypes.StackStatusRollbackComplete,
		Tags:   []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	f.stacks[testRun+"-direct"] = &fakeStack{
		Name:   testRun + "-direct",
		Status: cfntypes.StackStatusCreateFailed,
		Tags:   []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	f.failDeleteStackOnce[testRun+"-direct"] = true

	vpcID := f.nextIDLocked("vpc")
	f.vpcs[vpcID] = &ec2types.Vpc{VpcId: aws.String(vpcID), State: ec2types.VpcStateAvailable, Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-vpc")}}}
	subID := f.nextIDLocked("subnet")
	f.subnets[subID] = &ec2types.Subnet{SubnetId: aws.String(subID), VpcId: aws.String(vpcID), CidrBlock: aws.String(HostSubnetCIDR), AvailabilityZone: aws.String("us-east-1a"), State: ec2types.SubnetStateAvailable, Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-host-subnet")}}}
	eniID := f.nextIDLocked("eni")
	f.enis[eniID] = &ec2types.NetworkInterface{NetworkInterfaceId: aws.String(eniID), SubnetId: aws.String(subID), VpcId: aws.String(vpcID), Status: ec2types.NetworkInterfaceStatusAvailable, TagSet: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-host-ip-reserve-0")}, {Key: aws.String(PurposeTagKey), Value: aws.String(HostReservePurpose)}}}
	igwID := f.nextIDLocked("igw")
	f.igws[igwID] = &ec2types.InternetGateway{InternetGatewayId: aws.String(igwID), Attachments: []ec2types.InternetGatewayAttachment{{VpcId: aws.String(vpcID)}}, Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-igw")}}}
	eipID := f.nextIDLocked("eipalloc")
	f.eips[eipID] = &ec2types.Address{AllocationId: aws.String(eipID), Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-nat-eip")}}}
	natID := f.nextIDLocked("nat")
	f.natGateways[natID] = &ec2types.NatGateway{NatGatewayId: aws.String(natID), VpcId: aws.String(vpcID), SubnetId: aws.String(subID), NatGatewayAddresses: []ec2types.NatGatewayAddress{{AllocationId: aws.String(eipID)}}, State: ec2types.NatGatewayStateAvailable, Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}, {Key: aws.String("Name"), Value: aws.String(testRun + "-nat-gw")}}}

	report, err := f.newGuard(t, testRun, testAccount).CloseWithReport(ctx)
	if err != nil || !report.IsClean() || len(f.vpcs) != 0 || len(f.subnets) != 0 || len(f.enis) != 0 || len(f.eips) != 0 || len(f.igws) != 0 {
		t.Fatalf("partial cleanup failed: err=%v rep=%+v", err, report)
	}
	assertUnownedIntact(t, f, unowned)
}

func seedManagedCleanup(f *fakeAWS) (stack, infraRole string) {
	stack = testRun + "-managed"
	f.stacks[stack] = &fakeStack{Name: stack, Status: cfntypes.StackStatusCreateComplete, Tags: []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}}}
	f.stackResources[stack] = &fakeStackResources{}
	infraRole = testRun + "-ecs-infra-role"
	f.iamRoles[infraRole] = &fakeRole{
		RoleName:       infraRole,
		ARN:            "arn:aws:iam::" + testAccount + ":role/" + infraRole,
		Tags:           []iamtypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
		InlinePolicies: map[string]struct{}{},
	}
	f.ecsClusters[testRun] = &ecstypes.Cluster{
		ClusterName: aws.String(testRun),
		ClusterArn:  aws.String("arn:aws:ecs:" + Region + ":" + testAccount + ":cluster/" + testRun),
		Status:      aws.String("ACTIVE"),
		Tags:        []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	f.ecsCapacityProviders[testRun+"-cp"] = &ecstypes.CapacityProvider{
		Name:                     aws.String(testRun + "-cp"),
		Cluster:                  aws.String(testRun),
		Type:                     ecstypes.CapacityProviderTypeManagedInstances,
		ManagedInstancesProvider: &ecstypes.ManagedInstancesProvider{},
		Status:                   ecstypes.CapacityProviderStatusActive,
		Tags:                     []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	return stack, infraRole
}

func TestStopFailureBeforeFirstHostRetainsProviderForRetry(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount, WithWaitTimeout(500*time.Millisecond))
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	stack, infra := seedManagedCleanup(f)
	taskARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task/" + testRun + "/pending"
	f.ecsTasks[testRun] = map[string]*fakeECSTask{taskARN: {Task: ecstypes.Task{TaskArn: aws.String(taskARN), LastStatus: aws.String("PROVISIONING")}}}

	f.failStopTaskErr = apiErr("AccessDeniedException", "denied", "StopTask")
	if err := g.Close(ctx); !errors.Is(err, ErrResidualResources) {
		t.Fatalf("expected ErrResidualResources on StopTask failure, got %v", err)
	}
	if f.ecsCapacityProviders[testRun+"-cp"] == nil || f.ecsClusters[testRun] == nil || f.stacks[stack] == nil || f.iamRoles[infra] == nil {
		t.Fatalf("managed stack, cluster, capacity provider, and infra role must be retained for retry")
	}

	f.failStopTaskErr = nil
	if err := g.Close(ctx); err != nil || !g.CloseReport().IsClean() {
		t.Fatalf("retry Close failed: %v", err)
	}
}

func TestInstantFleetOutlivesTerminatedHosts(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	f.fleets["fleet-owned"] = &ec2types.FleetData{
		FleetId:    aws.String("fleet-owned"),
		Type:       ec2types.FleetTypeInstant,
		FleetState: ec2types.FleetStateCodeActive,
		Tags:       []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	f.fleets["fleet-foreign"] = &ec2types.FleetData{
		FleetId:    aws.String("fleet-foreign"),
		Type:       ec2types.FleetTypeInstant,
		FleetState: ec2types.FleetStateCodeActive,
		Tags:       []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String("other")}},
	}
	for _, st := range []ec2types.FleetStateCode{ec2types.FleetStateCodeActive, ec2types.FleetStateCodeDeletedTerminatingInstances} {
		f.fleets["fleet-owned"].FleetState = st
		err := g.Close(ctx)
		var resErr *ResidualResourcesError
		if !errors.As(err, &resErr) || resErr.Report.GuardRemoved {
			t.Fatalf("expected ResidualResourcesError keeping guard armed for fleet state %s, got %v", st, err)
		}
		if len(resErr.Report.Residual()) != 1 || resErr.Report.Residual()[0].Identifier != "fleet-owned" || resErr.Report.Residual()[0].State != string(st) {
			t.Fatalf("unexpected fleet residual: %+v", resErr.Report.Residual())
		}
	}
	f.fleets["fleet-owned"].FleetState = ec2types.FleetStateCodeDeleted
	if err := g.Close(ctx); err != nil || !g.CloseReport().IsClean() {
		t.Fatalf("Close after fleet deleted failed: %v", err)
	}
	if f.fleets["fleet-foreign"].FleetState != ec2types.FleetStateCodeActive {
		t.Fatalf("foreign fleet was modified")
	}
}

func TestUncleanResidueFailsAndKeepsExpiryGuardArmed(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	stack, infra := seedManagedCleanup(f)
	f.stuckECSManagedRetirement = true
	stuckHost := "i-stuckmanaged"
	f.instances[stuckHost] = &ec2types.Instance{
		InstanceId: aws.String(stuckHost),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String(RunTagKey), Value: aws.String(testRun)},
			{Key: aws.String("Name"), Value: aws.String(testRun + "-managed-0")},
			{Key: aws.String("aws:ecs:clusterName"), Value: aws.String(testRun)},
		},
	}

	err := g.Close(ctx)
	var resErr *ResidualResourcesError
	if !errors.As(err, &resErr) || resErr.Report.GuardRemoved {
		t.Fatalf("expected ResidualResourcesError keeping guard armed, got %v", err)
	}
	if f.stacks[stack] == nil || f.iamRoles[infra] == nil || f.ecsCapacityProviders[testRun+"-cp"] == nil {
		t.Fatalf("managed resources should stay intact while host is stuck")
	}
	if slices.Contains(f.terminatedEC2IDs, stuckHost) {
		t.Fatalf("must not directly terminate ECS-managed host")
	}
	if f.lambdas[testRun+"-expiry-cleanup"] == nil || f.schedules[testRun+"-expiry-cleanup"] == nil || f.stacks[testRun+"-guard"] == nil {
		t.Fatalf("expiry guard must stay armed")
	}

	f.instances[stuckHost].State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated}
	rep, err := g.CloseWithReport(ctx)
	if err != nil || !rep.IsClean() || !rep.GuardRemoved || f.lambdas[testRun+"-expiry-cleanup"] != nil || f.stacks[testRun+"-guard"] != nil {
		t.Fatalf("Close after host retirement failed: err=%v rep=%+v", err, rep)
	}
}

func TestKMSActiveKeyFailureIsReportedAsResidualNotPending(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	keyOut, _ := f.CreateKey(ctx, &kms.CreateKeyInput{
		Description: aws.String("Key for " + testRun),
		Tags:        []kmstypes.Tag{{TagKey: aws.String(RunTagKey), TagValue: aws.String(testRun)}},
	})
	kid := aws.ToString(keyOut.KeyMetadata.KeyId)
	f.failKMSScheduleKeys[kid] = true

	err := g.Close(ctx)
	var resErr *ResidualResourcesError
	if !errors.As(err, &resErr) || resErr.Report.GuardRemoved || len(resErr.Report.PendingDeletions()) != 0 {
		t.Fatalf("expected active key failure as residual not pending, got %v", err)
	}
	found := false
	for _, r := range resErr.Report.Residual() {
		if r.Identifier == kid {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing key %s from residual: %+v", kid, resErr.Report.Residual())
	}

	delete(f.failKMSScheduleKeys, kid)
	rep, err := g.CloseWithReport(ctx)
	if err != nil || !rep.IsClean() || len(rep.PendingDeletions()) != 1 || rep.PendingDeletions()[0].Identifier != kid {
		t.Fatalf("Close after clearing KMS failure failed: err=%v rep=%+v", err, rep)
	}
}

func TestExpiryRemovesNetworkButReportsActiveDefinitionsUntilOperatorCleanup(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := g.Create(ctx); err != nil {
		t.Fatalf("Create: %v", err)
	}
	family := testRun + "-reader"
	arn := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + family + ":1"
	f.ecsTaskDefs[arn] = &fakeTaskDef{
		Family: family,
		Status: ecstypes.TaskDefinitionStatusActive,
		Tags:   []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}

	_, err := g.Cleaner().Cleanup(ctx, false, true)
	var resErr *ResidualResourcesError
	if !errors.As(err, &resErr) {
		t.Fatalf("expected ResidualResourcesError in lambda expiry with active TD, got %v", err)
	}
	if f.stacks[testRun+"-network"] != nil || f.schedules[testRun+"-expiry-cleanup"] == nil {
		t.Fatalf("network must be removed while expiry schedule stays armed")
	}
	if len(resErr.Report.Residual()) != 1 || resErr.Report.Residual()[0].Identifier != arn {
		t.Fatalf("unexpected residual: %+v", resErr.Report.Residual())
	}
	for _, c := range f.ecsTDCalls {
		if c.Op == "deregister_task_definition" {
			t.Fatalf("lambda expiry must never call DeregisterTaskDefinition")
		}
	}

	if err := g.Close(ctx); err != nil || !g.CloseReport().IsClean() || f.ecsTaskDefs[arn] != nil {
		t.Fatalf("operator Close did not clean active TD: %v", err)
	}
	if err := g.Close(ctx); err != nil || !g.CloseReport().IsClean() {
		t.Fatalf("repeat Close failed: %v", err)
	}
}

func TestTaskDefinitionExactFamilyReconciliationAndOwnership(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := g.Create(ctx); err != nil {
		t.Fatalf("Create: %v", err)
	}

	ownedActive := map[string]bool{}
	ownedInactive := map[string]bool{}
	for _, family := range []string{testRun, testRun + "-reader-a", testRun + "-reserve"} {
		for rev := 1; rev <= 4; rev++ {
			arn := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + family + ":" + string(rune('0'+rev))
			st := ecstypes.TaskDefinitionStatusActive
			if rev <= 2 {
				st = ecstypes.TaskDefinitionStatusInactive
				ownedInactive[arn] = true
			} else {
				ownedActive[arn] = true
			}
			f.ecsTaskDefs[arn] = &fakeTaskDef{
				Family: family,
				Status: st,
				Tags:   []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
			}
		}
	}

	confusableARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "extra:1"
	f.ecsTaskDefs[confusableARN] = &fakeTaskDef{Family: testRun + "extra", Status: ecstypes.TaskDefinitionStatusActive, Tags: []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}}}
	foreignActive := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/prod-service:1"
	f.ecsTaskDefs[foreignActive] = &fakeTaskDef{Family: "prod-service", Status: ecstypes.TaskDefinitionStatusActive, Tags: []ecstypes.Tag{{Key: aws.String("Env"), Value: aws.String("prod")}}}
	foreignDIP := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/prod-service:2"
	f.ecsTaskDefs[foreignDIP] = &fakeTaskDef{Family: "prod-service", Status: ecstypes.TaskDefinitionStatusDeleteInProgress, Tags: []ecstypes.Tag{{Key: aws.String("Env"), Value: aws.String("prod")}}}
	untaggedARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "-untagged:1"
	f.ecsTaskDefs[untaggedARN] = &fakeTaskDef{Family: testRun + "-untagged", Status: ecstypes.TaskDefinitionStatusActive}
	otherRunARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "-other:1"
	f.ecsTaskDefs[otherRunARN] = &fakeTaskDef{Family: testRun + "-other", Status: ecstypes.TaskDefinitionStatusInactive, Tags: []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}}}

	f.ecsTDPageSize = 2
	f.ecsTDCalls = nil
	f.ecsTDTagCalls = nil

	inv, err := g.InventoryWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	tdSeen := map[string]string{}
	for _, r := range inv.Residual {
		if r.Service == "ecs" && r.Kind == "task-definition" {
			tdSeen[r.Identifier] = r.State
		}
	}
	if len(tdSeen) != 12 {
		t.Fatalf("expected 12 owned TDs in inventory, got %d: %v", len(tdSeen), tdSeen)
	}
	for _, forbidden := range []string{confusableARN, foreignActive, foreignDIP} {
		if slices.Contains(f.ecsTDTagCalls, forbidden) {
			t.Fatalf("must never tag-probe foreign/confusable TD %s", forbidden)
		}
	}
	for _, c := range f.ecsTDCalls {
		if c.Op == "list_task_definitions" && c.Detail != "" {
			if c.Detail == testRun+"extra" || c.Detail == "prod-service" {
				t.Fatalf("must never list task definitions for foreign/confusable family %q", c.Detail)
			}
		}
	}

	f.ecsTDCalls = nil
	rep, err := g.CloseWithReport(ctx)
	if err != nil || !rep.IsClean() || !rep.GuardRemoved {
		t.Fatalf("Close failed: err=%v rep=%+v", err, rep)
	}
	if len(f.ecsTaskDefs) != 5 {
		t.Fatalf("expected 5 non-owned TDs untouched, got %d", len(f.ecsTaskDefs))
	}
	if f.ecsTaskDefs[untaggedARN].Status != ecstypes.TaskDefinitionStatusActive || f.ecsTaskDefs[otherRunARN].Status != ecstypes.TaskDefinitionStatusInactive {
		t.Fatalf("non-owned TD state mutated")
	}

	var delBatchSizes []int
	deregCount := 0
	for _, c := range f.ecsTDCalls {
		if c.Op == "deregister_task_definition" {
			deregCount++
		}
		if c.Op == "delete_task_definitions" {
			delBatchSizes = append(delBatchSizes, len(strings.Split(c.Detail, ",")))
		}
	}
	if deregCount != 6 || !slices.Equal(delBatchSizes, []int{10, 2}) {
		t.Fatalf("unexpected TD dereg/delete calls: dereg=%d batches=%v", deregCount, delBatchSizes)
	}
}

func TestTaskDefinitionDeleteFailuresAndDIPTracking(t *testing.T) {
	ctx := context.Background()

	f1 := newFakeAWS()
	g1 := f1.newGuard(t, testRun, testAccount)
	_ = g1.Install(ctx, writeFakeBootstrap(t))
	_ = g1.Create(ctx)
	tdARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "-reader:1"
	f1.ecsTaskDefs[tdARN] = &fakeTaskDef{Family: testRun + "-reader", Status: ecstypes.TaskDefinitionStatusInactive, Tags: []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}}}
	f1.ecsTDDeleteFailures[tdARN] = ecstypes.Failure{Arn: aws.String(tdARN), Reason: aws.String("CLIENT"), Detail: aws.String("IN_USE")}
	err := g1.Close(ctx)
	var resErr *ResidualResourcesError
	if !errors.As(err, &resErr) || resErr.Report.GuardRemoved {
		t.Fatalf("expected ResidualResourcesError keeping guard armed, got %v", err)
	}

	f2 := newFakeAWS()
	g2 := f2.newGuard(t, testRun, testAccount)
	_ = g2.Install(ctx, writeFakeBootstrap(t))
	_ = g2.Create(ctx)
	transARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "-transient:1"
	f2.ecsTaskDefs[transARN] = &fakeTaskDef{Family: testRun + "-transient", Status: ecstypes.TaskDefinitionStatusActive, Tags: []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}}}
	f2.ecsTDDeleteInProgress[transARN] = 2
	rep2, err := g2.CloseWithReport(ctx)
	if err != nil || !rep2.IsClean() || !rep2.GuardRemoved || !slices.Contains(rep2.Actions, "ecs:task_definition_delete_in_progress "+transARN) {
		t.Fatalf("transient DIP close failed: err=%v rep=%+v", err, rep2)
	}

	f3 := newFakeAWS()
	g3 := f3.newGuard(t, testRun, testAccount, WithWaitTimeout(500*time.Millisecond))
	_ = g3.Install(ctx, writeFakeBootstrap(t))
	_ = g3.Create(ctx)
	stuckARN := "arn:aws:ecs:" + Region + ":" + testAccount + ":task-definition/" + testRun + "-stuck:1"
	f3.ecsTaskDefs[stuckARN] = &fakeTaskDef{Family: testRun + "-stuck", Status: ecstypes.TaskDefinitionStatusDeleteInProgress, Tags: []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}}}
	f3.ecsTDDeleteInProgress[stuckARN] = 99
	f3.ecsTDOmitDIPOnlyFamilies = true

	err3 := g3.Close(ctx)
	var resErr3 *ResidualResourcesError
	if !errors.As(err3, &resErr3) || resErr3.Report.GuardRemoved {
		t.Fatalf("expected ResidualResourcesError for stuck DIP, got %v", err3)
	}
	if f3.stacks[testRun+"-network"] != nil || len(f3.natGateways) != 0 || f3.buckets[g3.Bucket()] != nil {
		t.Fatalf("network and NAT gateway must be removed even when TD is stuck DELETE_IN_PROGRESS")
	}
	if !slices.Contains(resErr3.Report.Actions, "ecs:task_definition_delete_in_progress "+stuckARN) {
		t.Fatalf("missing DIP evidence in actions: %v", resErr3.Report.Actions)
	}
	if len(resErr3.Report.Residual()) != 1 || resErr3.Report.Residual()[0].State != "DELETE_IN_PROGRESS" || resErr3.Report.Residual()[0].Detail != "delete-in-progress" {
		t.Fatalf("unexpected DIP residual: %+v", resErr3.Report.Residual())
	}
}

func TestCreateBucketInterruptionPreservesDiscoverableOwnership(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	f.onPutPublicAccessBlock = func(string) error {
		cancel()
		return context.Canceled
	}
	err := g.Rehearse(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on interruption, got %v", err)
	}
	f.onPutPublicAccessBlock = nil
	rbucket := RehearsalBucketName(testRun, testAccount)
	if f.buckets[rbucket] == nil {
		t.Fatalf("expected rehearsal bucket to remain after cancellation before recovery")
	}
	inv, err := f.newGuard(t, testRun, testAccount).Inventory(context.Background())
	if err != nil {
		t.Fatalf("Inventory after interruption: %v", err)
	}
	found := false
	for _, item := range inv.Residual {
		if item.Identifier == rbucket {
			found = true
		}
	}
	if !found {
		t.Fatalf("interrupted rehearsal bucket %s was not discoverable via CreateBucket tags", rbucket)
	}
	if err := f.newGuard(t, testRun, testAccount).Close(context.Background()); err != nil {
		t.Fatalf("Close after interruption failed: %v", err)
	}
	if f.buckets[rbucket] != nil {
		t.Fatalf("bucket not removed by recovery Close")
	}
}
