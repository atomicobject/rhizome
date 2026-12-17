package guard

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type seededUnowned struct {
	otherBucket    string
	untaggedBucket string
	otherInst      string
	untaggedInst   string
	awsManagedKey  string
	otherKey       string
	restrictedKey  string
	otherStack     string
	otherRepo      string
	otherCluster   string
}

func seedUnownedResources(f *fakeAWS) seededUnowned {
	otherBucket := fmtBucket(otherRun, testAccount, "work")
	f.buckets[otherBucket] = &fakeBucket{
		Name:       otherBucket,
		Owner:      testAccount,
		Versioning: s3types.BucketVersioningStatusSuspended,
		Tags:       []s3types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}},
		Versions:   []fakeS3Version{{Key: "keep.txt", VersionID: "v1", Body: []byte("keep")}},
	}
	untaggedBucket := testRun + "-unowned"
	f.buckets[untaggedBucket] = &fakeBucket{
		Name:       untaggedBucket,
		Owner:      testAccount,
		Versioning: s3types.BucketVersioningStatusSuspended,
		Versions:   []fakeS3Version{{Key: "untouched.txt", VersionID: "null", Body: []byte("keep")}},
	}
	otherInst := "i-other0001"
	f.instances[otherInst] = &ec2types.Instance{
		InstanceId: aws.String(otherInst),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String(RunTagKey), Value: aws.String(otherRun)},
			{Key: aws.String("Name"), Value: aws.String(otherRun + "-direct-0")},
		},
	}
	untaggedInst := "i-untagged01"
	f.instances[untaggedInst] = &ec2types.Instance{
		InstanceId: aws.String(untaggedInst),
		State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags:       []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(testRun + "-unowned-ec2")}},
	}
	awsKey := "key-aws-s3"
	f.kmsKeys[awsKey] = &fakeKMSKey{
		KeyID:      awsKey,
		ARN:        "arn:aws:kms:" + Region + ":" + testAccount + ":key/" + awsKey,
		KeyManager: kmstypes.KeyManagerTypeAws,
		KeyState:   kmstypes.KeyStateEnabled,
	}
	otherKey := "key-other-run"
	f.kmsKeys[otherKey] = &fakeKMSKey{
		KeyID:      otherKey,
		ARN:        "arn:aws:kms:" + Region + ":" + testAccount + ":key/" + otherKey,
		KeyManager: kmstypes.KeyManagerTypeCustomer,
		KeyState:   kmstypes.KeyStateEnabled,
		Tags:       []kmstypes.Tag{{TagKey: aws.String(RunTagKey), TagValue: aws.String(otherRun)}},
	}
	restrictedKey := "key-restricted"
	f.kmsKeys[restrictedKey] = &fakeKMSKey{
		KeyID:       restrictedKey,
		ARN:         "arn:aws:kms:" + Region + ":" + testAccount + ":key/" + restrictedKey,
		KeyManager:  kmstypes.KeyManagerTypeCustomer,
		KeyState:    kmstypes.KeyStateEnabled,
		DenyTagRead: true,
	}
	otherStack := otherRun + "-identity"
	f.stacks[otherStack] = &fakeStack{
		Name:   otherStack,
		Status: cfntypes.StackStatusCreateComplete,
		Tags:   []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}},
	}
	otherRepo := otherRun + "-guest"
	f.ecrRepos[otherRepo] = &fakeECRRepo{
		Name:   otherRepo,
		ARN:    "arn:aws:ecr:" + Region + ":" + testAccount + ":repository/" + otherRepo,
		Tags:   []ecrtypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}},
		Images: []ecrtypes.ImageIdentifier{{ImageDigest: aws.String("sha256:other")}},
	}
	otherCluster := otherRun
	f.ecsClusters[otherCluster] = &ecstypes.Cluster{
		ClusterName: aws.String(otherCluster),
		ClusterArn:  aws.String("arn:aws:ecs:" + Region + ":" + testAccount + ":cluster/" + otherCluster),
		Status:      aws.String("ACTIVE"),
		Tags:        []ecstypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(otherRun)}},
	}
	return seededUnowned{
		otherBucket:    otherBucket,
		untaggedBucket: untaggedBucket,
		otherInst:      otherInst,
		untaggedInst:   untaggedInst,
		awsManagedKey:  awsKey,
		otherKey:       otherKey,
		restrictedKey:  restrictedKey,
		otherStack:     otherStack,
		otherRepo:      otherRepo,
		otherCluster:   otherCluster,
	}
}

func fmtBucket(run, acct, suffix string) string { return run + "-" + acct + "-" + suffix }

func assertUnownedIntact(t *testing.T, f *fakeAWS, u seededUnowned) {
	t.Helper()
	if b := f.buckets[u.otherBucket]; b == nil || len(b.Versions) != 1 {
		t.Fatalf("other-run bucket was modified: %+v", b)
	}
	if b := f.buckets[u.untaggedBucket]; b == nil || len(b.Versions) != 1 {
		t.Fatalf("untagged bucket was modified: %+v", b)
	}
	if f.instances[u.otherInst].State.Name != ec2types.InstanceStateNameRunning {
		t.Fatalf("other-run EC2 instance was touched")
	}
	if f.instances[u.untaggedInst].State.Name != ec2types.InstanceStateNameRunning {
		t.Fatalf("untagged EC2 instance was touched")
	}
	if slices.Contains(f.terminatedEC2IDs, u.otherInst) || slices.Contains(f.terminatedEC2IDs, u.untaggedInst) {
		t.Fatalf("terminate called on unowned EC2 instance: %v", f.terminatedEC2IDs)
	}
	for _, kid := range []string{u.awsManagedKey, u.otherKey, u.restrictedKey} {
		if f.kmsKeys[kid].KeyState != kmstypes.KeyStateEnabled {
			t.Fatalf("unowned KMS key %s changed state to %s", kid, f.kmsKeys[kid].KeyState)
		}
	}
	if f.stacks[u.otherStack] == nil {
		t.Fatalf("other-run stack deleted")
	}
	if r := f.ecrRepos[u.otherRepo]; r == nil || len(r.Images) != 1 {
		t.Fatalf("other-run ECR repo modified")
	}
	if f.ecsClusters[u.otherCluster] == nil {
		t.Fatalf("other-run ECS cluster deleted")
	}
	if f.iamRoles["AWSServiceRoleForECS"] == nil {
		t.Fatalf("shared AWSServiceRoleForECS deleted")
	}
}

func TestBoundaryValidationAndSTSAccountComparison(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()

	if _, err := New(aws.Config{Region: "us-west-2"}, testRun, testAccount); !errors.Is(err, ErrAccountVerification) {
		t.Fatalf("expected ErrAccountVerification for us-west-2, got %v", err)
	}
	if _, err := NewWithClients(Clients{Region: Region}, testRun, testAccount); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for missing clients, got %v", err)
	}
	for _, badRun := range []string{
		"rzm-0123456789AB",
		"rzm-0123456789a",
		"rzm-0123456789abc",
		"other-0123456789ab",
		"rzm-0123456789ag",
		"rzm-0123456789ab\n",
	} {
		if _, err := NewWithClients(f.clients(Region), badRun, testAccount); !errors.Is(err, ErrGuard) {
			t.Fatalf("expected ErrGuard for run %q, got %v", badRun, err)
		}
	}
	for _, badAcct := range []string{"11112222333", "1111222233334", "11112222333a"} {
		if _, err := NewWithClients(f.clients(Region), testRun, badAcct); !errors.Is(err, ErrGuard) {
			t.Fatalf("expected ErrGuard for account %q, got %v", badAcct, err)
		}
	}
	if _, err := NewWithClients(f.clients(Region), testRun, testAccount, WithTTL(MaxTTL+time.Second)); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for TTL > MaxTTL, got %v", err)
	}
	if _, err := NewWithClients(f.clients(Region), testRun, testAccount, WithTTL(30*time.Second)); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for TTL < MinTTL, got %v", err)
	}
	if _, err := NewWithClients(f.clients(Region), testRun, testAccount, WithAvailabilityZone("us-west-2a")); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for bad AZ, got %v", err)
	}
	if _, err := NewWithClients(f.clients(Region), testRun, testAccount, WithRehearsalDelay(-time.Second)); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for negative rehearsal delay, got %v", err)
	}

	wrongGuard := f.newGuard(t, testRun, otherAccount)
	if _, err := wrongGuard.VerifyAccount(ctx); !errors.Is(err, ErrAccountVerification) {
		t.Fatalf("expected ErrAccountVerification for wrong account, got %v", err)
	}
	for _, call := range f.calls {
		if call.Service != "sts" {
			t.Fatalf("unexpected non-STS call on account mismatch: %+v", call)
		}
	}

	g := f.newGuard(t, testRun, testAccount)
	caller, err := g.VerifyAccount(ctx)
	if err != nil {
		t.Fatalf("VerifyAccount failed: %v", err)
	}
	if caller.Account != testAccount || g.Region() != Region || g.Caller().Account != testAccount {
		t.Fatalf("unexpected caller/region: %+v %q", caller, g.Region())
	}

	f.account = otherAccount
	if err := g.Close(ctx); !errors.Is(err, ErrAccountVerification) {
		t.Fatalf("expected ErrAccountVerification on account drift during Close, got %v", err)
	}
}

func resolveCFN(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 1 {
			if ref, ok := x["Ref"].(string); ok {
				switch ref {
				case "RunId":
					return testRun
				case "AWS::AccountId":
					return testAccount
				default:
					return ref
				}
			}
			if sub, ok := x["Fn::Sub"].(string); ok {
				s := strings.ReplaceAll(sub, "${RunId}", testRun)
				return strings.ReplaceAll(s, "${AWS::AccountId}", testAccount)
			}
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = resolveCFN(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = resolveCFN(item)
		}
		return out
	default:
		return v
	}
}

func asStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func TestTemplatesEnforceLeastPrivilegeAndNetworkContract(t *testing.T) {
	var guardTpl, netTpl, rehTpl map[string]any
	for _, pair := range []struct {
		name string
		raw  string
		dst  *map[string]any
	}{
		{"guard_stack.json", GuardStackTemplate, &guardTpl},
		{"network_stack.json", NetworkStackTemplate, &netTpl},
		{"rehearsal_stack.json", RehearsalStackTemplate, &rehTpl},
	} {
		if len(pair.raw) > 51200 {
			t.Fatalf("%s exceeds 51200 bytes: %d", pair.name, len(pair.raw))
		}
		if err := json.Unmarshal([]byte(pair.raw), pair.dst); err != nil {
			t.Fatalf("unmarshal %s: %v", pair.name, err)
		}
		params := (*pair.dst)["Parameters"].(map[string]any)
		runParam := params["RunId"].(map[string]any)
		if runParam["AllowedPattern"] != `^rzm-[0-9a-f]{12}$` {
			t.Fatalf("%s unexpected RunId AllowedPattern: %v", pair.name, runParam["AllowedPattern"])
		}
	}

	resources := guardTpl["Resources"].(map[string]any)
	boundaryDoc := resolveCFN(resources["GuardPermissionsBoundary"].(map[string]any)["Properties"].(map[string]any)["PolicyDocument"]).(map[string]any)
	cleanupRole := resources["CleanupLambdaRole"].(map[string]any)
	schedRole := resources["SchedulerExecutionRole"].(map[string]any)
	inlineDoc := resolveCFN(cleanupRole["Properties"].(map[string]any)["Policies"].([]any)[0].(map[string]any)["PolicyDocument"]).(map[string]any)
	schedInlineDoc := resolveCFN(schedRole["Properties"].(map[string]any)["Policies"].([]any)[0].(map[string]any)["PolicyDocument"]).(map[string]any)

	bBytes, _ := json.Marshal(boundaryDoc)
	if len(bBytes) > 6144 {
		t.Fatalf("GuardPermissionsBoundary exceeds 6144 bytes: %d", len(bBytes))
	}
	for label, doc := range map[string]map[string]any{"CleanupLambdaRole": inlineDoc, "SchedulerExecutionRole": schedInlineDoc} {
		dBytes, _ := json.Marshal(doc)
		if len(dBytes) > 10240 {
			t.Fatalf("%s inline policy exceeds 10240 bytes: %d", label, len(dBytes))
		}
	}

	findSid := func(doc map[string]any, sid string) map[string]any {
		for _, raw := range doc["Statement"].([]any) {
			st := raw.(map[string]any)
			if st["Sid"] == sid {
				return st
			}
		}
		t.Fatalf("missing statement Sid %s", sid)
		return nil
	}

	denyShared := findSid(boundaryDoc, "DenyAccountAndSharedChanges")
	if denyShared["Effect"] != "Deny" {
		t.Fatalf("DenyAccountAndSharedChanges must be Deny")
	}
	denyActions := asStrings(denyShared["Action"])
	for _, forbidden := range []string{
		"iam:CreateServiceLinkedRole",
		"iam:DeleteServiceLinkedRole",
		"organizations:*",
		"account:*",
		"budgets:*",
		"s3:PutAccountPublicAccessBlock",
	} {
		if !slices.Contains(denyActions, forbidden) {
			t.Fatalf("missing forbidden action %s in DenyAccountAndSharedChanges", forbidden)
		}
	}

	termStmt := findSid(boundaryDoc, "AllowScopedDirectEc2Terminate")
	termCond := termStmt["Condition"].(map[string]any)
	if termCond["StringEquals"].(map[string]any)["ec2:ResourceTag/RunId"] != testRun {
		t.Fatalf("unexpected direct EC2 terminate RunId condition")
	}
	nullCond := termCond["Null"].(map[string]any)
	if nullCond["ec2:ResourceTag/aws:ecs:clusterName"] != "true" || nullCond["ec2:ResourceTag/AmazonECSManaged"] != "true" {
		t.Fatalf("missing ECS-managed Null guards on ec2:TerminateInstances")
	}

	if schedRole["DependsOn"] != "CleanupLambdaRole" || resources["CleanupLogGroup"].(map[string]any)["DependsOn"] != "CleanupLambdaRole" {
		t.Fatalf("missing DependsOn CleanupLambdaRole on SchedulerExecutionRole/CleanupLogGroup")
	}
	schedTrust := resolveCFN(schedRole["Properties"].(map[string]any)["AssumeRolePolicyDocument"].(map[string]any)["Statement"].([]any)[0]).(map[string]any)
	schedTrustCond := schedTrust["Condition"].(map[string]any)
	if _, hasArnLike := schedTrustCond["ArnLike"]; hasArnLike {
		t.Fatalf("SchedulerExecutionRole trust policy must not use ArnLike")
	}
	if schedTrustCond["StringEquals"].(map[string]any)["aws:SourceArn"] != ExpectedDefaultScheduleGroupARN(testAccount) {
		t.Fatalf("SchedulerExecutionRole trust policy SourceArn mismatch: %v", schedTrustCond["StringEquals"])
	}

	for label, doc := range map[string]map[string]any{"boundary": boundaryDoc, "cleanup_role": inlineDoc} {
		rawDoc, _ := json.Marshal(doc)
		if strings.Contains(string(rawDoc), "lambda:ListFunctions") {
			t.Fatalf("%s must never grant lambda:ListFunctions", label)
		}
		protect := findSid(doc, "ProtectGuardIAM")
		if protect["Effect"] != "Deny" {
			t.Fatalf("%s ProtectGuardIAM must be Deny", label)
		}
		var hasAliasDel, hasTaggedKeyDel, hasAVPDelID, hasS3GetPolicy, hasLambdaGet bool
		for _, raw := range doc["Statement"].([]any) {
			st := raw.(map[string]any)
			if st["Effect"] != "Allow" {
				continue
			}
			acts := asStrings(st["Action"])
			resList := asStrings(st["Resource"])
			if slices.Contains(acts, "s3:GetObject") {
				t.Fatalf("%s must never grant s3:GetObject", label)
			}
			if slices.Contains(acts, "ecs:DeregisterTaskDefinition") {
				t.Fatalf("%s must never grant ecs:DeregisterTaskDefinition", label)
			}
			if slices.Contains(resList, "*") {
				for _, wide := range []string{"lambda:Get*", "lambda:GetFunction", "lambda:GetFunctionConfiguration", "lambda:List*", "lambda:ListTags", "scheduler:Get*", "scheduler:GetSchedule"} {
					if slices.Contains(acts, wide) {
						t.Fatalf("%s grants account-wide %s", label, wide)
					}
				}
			}
			condTag := ""
			if cond, ok := st["Condition"].(map[string]any); ok {
				if eq, ok := cond["StringEquals"].(map[string]any); ok {
					condTag, _ = eq["aws:ResourceTag/RunId"].(string)
				}
			}
			if slices.Contains(acts, "kms:DeleteAlias") {
				if slices.Contains(resList, "arn:aws:kms:us-east-1:"+testAccount+":alias/"+testRun+"*") {
					hasAliasDel = true
				}
				if slices.Contains(resList, "arn:aws:kms:us-east-1:"+testAccount+":key/*") && condTag == testRun {
					hasTaggedKeyDel = true
				}
			}
			if slices.Contains(acts, "verifiedpermissions:DeleteIdentitySource") &&
				slices.Contains(resList, "arn:aws:verifiedpermissions::"+testAccount+":policy-store/*") && condTag == testRun {
				hasAVPDelID = true
			}
			if slices.Contains(acts, "s3:GetBucketPolicy") && slices.Contains(resList, "arn:aws:s3:::"+testRun+"*") {
				hasS3GetPolicy = true
			}
			if slices.Contains(acts, "lambda:GetFunction") && slices.Contains(resList, "arn:aws:lambda:us-east-1:"+testAccount+":function:"+testRun+"-*") {
				hasLambdaGet = true
			}
			if slices.Contains(acts, "ecs:DeleteTaskDefinitions") {
				if !slices.Contains(resList, "arn:aws:ecs:us-east-1:"+testAccount+":task-definition/"+testRun+":*") ||
					!slices.Contains(resList, "arn:aws:ecs:us-east-1:"+testAccount+":task-definition/"+testRun+"-*:*") ||
					slices.Contains(resList, "arn:aws:ecs:us-east-1:"+testAccount+":task-definition/"+testRun+"*") ||
					condTag != testRun {
					t.Fatalf("%s has improperly scoped ecs:DeleteTaskDefinitions: %v", label, resList)
				}
			}
		}
		if !hasAliasDel || !hasTaggedKeyDel || !hasAVPDelID || !hasS3GetPolicy || !hasLambdaGet {
			t.Fatalf("%s missing required scoped statement: alias=%v key=%v avp=%v s3=%v lam=%v", label, hasAliasDel, hasTaggedKeyDel, hasAVPDelID, hasS3GetPolicy, hasLambdaGet)
		}
	}

	denyGuardStack := findSid(boundaryDoc, "DenyGuardStackDeletion")
	if denyGuardStack["Effect"] != "Deny" || denyGuardStack["Resource"] != "arn:aws:cloudformation:us-east-1:"+testAccount+":stack/"+testRun+"-guard/*" {
		t.Fatalf("unexpected DenyGuardStackDeletion: %+v", denyGuardStack)
	}
	allowedCFN := findSid(inlineDoc, "AllowScopedCloudFormationDelete")
	cfnRes := asStrings(allowedCFN["Resource"])
	if len(cfnRes) != 6 {
		t.Fatalf("expected 6 allowed CFN stacks, got %v", cfnRes)
	}
	discovery := findSid(inlineDoc, "AllowReadOnlyDiscovery")
	discActs := asStrings(discovery["Action"])
	for _, req := range []string{
		"ecs:ListTaskDefinitionFamilies",
		"ecs:ListTaskDefinitions",
		"verifiedpermissions:GetIdentitySource",
		"verifiedpermissions:ListIdentitySources",
		"ec2:DescribeVpcAttribute",
		"ec2:DescribeSecurityGroupRules",
		"ec2:DescribeLaunchTemplateVersions",
	} {
		if !slices.Contains(discActs, req) {
			t.Fatalf("missing required discovery action %s", req)
		}
	}

	netRes := netTpl["Resources"].(map[string]any)
	eniCount := 0
	for k := range netRes {
		if strings.HasPrefix(k, "HostReserveEni") {
			eniCount++
		}
	}
	if eniCount != HostSubnetReservedIPs {
		t.Fatalf("expected %d reservation ENIs, got %d", HostSubnetReservedIPs, eniCount)
	}
	if netRes["HostSubnet"].(map[string]any)["Properties"].(map[string]any)["CidrBlock"] != HostSubnetCIDR {
		t.Fatalf("HostSubnet CIDR mismatch")
	}
	if len(netRes["SecurityGroup"].(map[string]any)["Properties"].(map[string]any)["SecurityGroupIngress"].([]any)) != 0 {
		t.Fatalf("SecurityGroupIngress must be empty")
	}
	if netRes["S3GatewayEndpoint"].(map[string]any)["Properties"].(map[string]any)["VpcEndpointType"] != "Gateway" {
		t.Fatalf("S3GatewayEndpoint must be Gateway")
	}
}

func TestVerifyServiceLinkedRolesIsReadOnly(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	roles, err := g.VerifyServiceLinkedRoles(ctx)
	if err != nil {
		t.Fatalf("VerifyServiceLinkedRoles failed: %v", err)
	}
	if roles["AWSServiceRoleForECS"] == "" {
		t.Fatalf("missing AWSServiceRoleForECS ARN")
	}
	delete(f.iamRoles, "AWSServiceRoleForECS")
	if _, err := g.VerifyServiceLinkedRoles(ctx); !errors.Is(err, ErrPrerequisite) {
		t.Fatalf("expected ErrPrerequisite when SLR missing, got %v", err)
	}
	if f.iamRoles["AWSServiceRoleForECS"] != nil {
		t.Fatalf("VerifyServiceLinkedRoles must never create shared roles")
	}
	for _, call := range f.calls {
		if call.Service == "iam" && call.Op != "get_role" {
			t.Fatalf("unexpected IAM call in read-only check: %+v", call)
		}
	}
}

func TestInstallRetriesRolePropagationBootstrapPackagingAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	f.rolePropagationFailures = 2
	g := f.newGuard(t, testRun, testAccount)
	bootstrapPath := writeFakeBootstrap(t)

	if err := g.Create(ctx); !errors.Is(err, ErrGuardState) {
		t.Fatalf("expected ErrGuardState before Install, got %v", err)
	}
	if err := g.Rehearse(ctx); !errors.Is(err, ErrGuardState) {
		t.Fatalf("expected ErrGuardState before Install, got %v", err)
	}

	badDir := t.TempDir()
	badFile := filepath.Join(badDir, "not-elf")
	_ = os.WriteFile(badFile, []byte("not an elf binary at all!!"), 0o755)
	if err := g.Install(ctx, badFile); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for non-ELF bootstrap, got %v", err)
	}
	x86Header := make([]byte, 64)
	copy(x86Header[0:4], []byte{0x7f, 'E', 'L', 'F'})
	x86Header[4], x86Header[5], x86Header[18], x86Header[19] = 2, 1, 0x3e, 0x00
	x86File := filepath.Join(badDir, "x86-elf")
	_ = os.WriteFile(x86File, x86Header, 0o755)
	if err := g.Install(ctx, x86File); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for x86_64 ELF bootstrap, got %v", err)
	}
	emptyFile := filepath.Join(badDir, "empty")
	_ = os.WriteFile(emptyFile, nil, 0o755)
	if err := g.Install(ctx, emptyFile); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for empty bootstrap, got %v", err)
	}
	if err := g.Install(ctx, badDir); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for directory bootstrap path, got %v", err)
	}
	symPath := filepath.Join(badDir, "sym")
	_ = os.Symlink(bootstrapPath, symPath)
	if err := g.Install(ctx, symPath); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for symlink bootstrap, got %v", err)
	}

	if err := g.Install(ctx, bootstrapPath); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	info1 := g.Installation()
	if info1 == nil || info1.StackName != testRun+"-guard" || info1.LambdaName != testRun+"-expiry-cleanup" ||
		info1.ScheduleName != testRun+"-expiry-cleanup" || info1.ScheduleExpression != ExpiryScheduleExpression ||
		info1.DeadlineUTC != "2026-12-16T23:30:00Z" {
		t.Fatalf("unexpected GuardInstallation: %+v", info1)
	}
	sched := f.schedules[info1.ScheduleName]
	if sched == nil || sched.StartDate == nil || !sched.StartDate.Equal(fixedNow.Add(MaxTTL)) {
		t.Fatalf("unexpected expiry schedule StartDate: %+v", sched)
	}
	fn := f.lambdas[info1.LambdaName]
	if fn.Runtime != lambdatypes.RuntimeProvidedal2023 || fn.Handler != "bootstrap" ||
		!slices.Equal(fn.Architectures, []lambdatypes.Architecture{lambdatypes.ArchitectureArm64}) {
		t.Fatalf("unexpected Lambda runtime/arch/handler: %s %v %s", fn.Runtime, fn.Architectures, fn.Handler)
	}

	z1, err := PackageCleanupLambda(bootstrapPath)
	if err != nil {
		t.Fatalf("PackageCleanupLambda failed: %v", err)
	}
	z2, err := PackageCleanupLambda(bootstrapPath)
	if err != nil {
		t.Fatalf("PackageCleanupLambda repeat failed: %v", err)
	}
	if !bytes.Equal(z1, z2) {
		t.Fatalf("PackageCleanupLambda output is not deterministic")
	}
	zr, err := zip.NewReader(bytes.NewReader(z1), int64(len(z1)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "bootstrap" || zr.File[0].Mode()&0o755 != 0o755 {
		t.Fatalf("unexpected zip entry: err=%v files=%d", err, len(zr.File))
	}

	if err := g.Install(ctx, bootstrapPath); err != nil {
		t.Fatalf("idempotent re-Install failed: %v", err)
	}
	if g.Installation().LambdaARN != info1.LambdaARN {
		t.Fatalf("LambdaARN changed on re-Install")
	}

	if _, err := g.InstallWithDeadline(ctx, bootstrapPath, fixedNow.Add(MaxTTL+time.Second)); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for deadline > MaxTTL, got %v", err)
	}
	if _, err := g.InstallWithDeadline(ctx, bootstrapPath, fixedNow.Add(-time.Second)); !errors.Is(err, ErrGuard) {
		t.Fatalf("expected ErrGuard for past deadline, got %v", err)
	}
}

func TestRehearseProvesIndependentLambdaPartialCleanupAndKeepsGuardArmed(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	unowned := seedUnownedResources(f)
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := g.Rehearse(ctx); err != nil {
		t.Fatalf("Rehearse: %v", err)
	}
	rep := g.RehearsalReport()
	if rep == nil || !rep.GuardStillArmed || !rep.RepeatCleanup.IsClean() || len(rep.RepeatCleanup.Residual()) != 0 {
		t.Fatalf("unexpected rehearsal report: %+v", rep)
	}
	if len(f.deployedEC2Discovery) == 0 {
		t.Fatalf("expected Lambda rehearsal to exercise EC2 DescribeInstances")
	}
	for _, included := range f.deployedEC2Discovery {
		if !included {
			t.Fatalf("expected IncludeManagedResources=true on deployed EC2 discovery")
		}
	}
	if len(rep.PendingDeletions()) != 1 {
		t.Fatalf("expected 1 pending KMS deletion, got %+v", rep.PendingDeletions())
	}
	pk := rep.PendingDeletions()[0]
	if pk.Identifier != rep.RehearsalKeyID || pk.State != "PendingDeletion" || pk.DeletionDate != "2026-12-23T21:30:00Z" {
		t.Fatalf("unexpected pending KMS key: %+v", pk)
	}
	if f.stacks[testRun+"-guard"] == nil || f.lambdas[testRun+"-expiry-cleanup"] == nil || f.schedules[testRun+"-expiry-cleanup"] == nil {
		t.Fatalf("main expiry guard must stay armed after rehearsal")
	}
	if f.stacks[testRun+"-rehearsal"] != nil || f.buckets[RehearsalBucketName(testRun, testAccount)] != nil || f.schedules[testRun+"-expiry-rehearsal"] != nil {
		t.Fatalf("rehearsal artifacts were not removed")
	}
	assertUnownedIntact(t, f, unowned)
}

func TestRehearseFailsAndCleansUpIfIndependentLambdaNeverRuns(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	f.autoFireRehearsalSchedule = false
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := g.RehearseWithTimeout(ctx, time.Second); !errors.Is(err, ErrRehearsal) {
		t.Fatalf("expected ErrRehearsal on timeout, got %v", err)
	}
	inv, err := g.InventoryWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	if !inv.IsClean() || len(inv.PendingDeletions) != 1 || f.lambdas[testRun+"-expiry-cleanup"] == nil {
		t.Fatalf("rehearsal recovery did not restore clean state: %+v", inv)
	}
}

func TestCreateEnforcesAWS01BucketAndNoInboundInvariants(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := g.Create(ctx); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if g.Bucket() != WorkBucketName(testRun, testAccount) {
		t.Fatalf("unexpected bucket %q", g.Bucket())
	}
	netMap := g.Network()
	for _, k := range NetworkKeys {
		if netMap[k] == "" {
			t.Fatalf("missing network key %s", k)
		}
	}
	if len(netMap) != len(NetworkKeys) || netMap["HostSubnet"] == netMap["TaskSubnet"] {
		t.Fatalf("unexpected network map: %+v", netMap)
	}
	netMap["HostSubnet"] = "mutated"
	if g.Network()["HostSubnet"] == "mutated" {
		t.Fatalf("Network() did not return a defensive copy")
	}

	details := g.NetworkDetails()
	if details == nil || len(details.ReservedENIIDs) != HostSubnetReservedIPs || details.HostSubnetFreeIPs != HostSubnetFreeIPs {
		t.Fatalf("unexpected NetworkDetails: %+v", details)
	}
	if err := g.Create(ctx); err != nil {
		t.Fatalf("idempotent re-Create: %v", err)
	}
	if err := g.Rehearse(ctx); !errors.Is(err, ErrGuardState) {
		t.Fatalf("expected ErrGuardState rehearsing after Create, got %v", err)
	}

	removedID := details.ReservedENIIDs[0]
	savedENI := f.enis[removedID]
	delete(f.enis, removedID)
	if err := g.Create(ctx); !errors.Is(err, ErrNetworkInvariant) {
		t.Fatalf("expected ErrNetworkInvariant for missing reservation ENI, got %v", err)
	}
	f.enis[removedID] = savedENI

	sg := f.securityGroups[g.Network()["SecurityGroup"]]
	sg.IpPermissions = []ec2types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443)}}
	if err := g.Create(ctx); !errors.Is(err, ErrNetworkInvariant) {
		t.Fatalf("expected ErrNetworkInvariant for ingress rule, got %v", err)
	}
	sg.IpPermissions = nil

	extraSub := f.nextIDLocked("subnet")
	f.subnets[extraSub] = &ec2types.Subnet{
		SubnetId:         aws.String(extraSub),
		VpcId:            aws.String(g.Network()["VpcId"]),
		CidrBlock:        aws.String("10.99.3.0/28"),
		AvailabilityZone: aws.String("us-east-1b"),
		State:            ec2types.SubnetStateAvailable,
	}
	if err := g.Create(ctx); !errors.Is(err, ErrNetworkInvariant) {
		t.Fatalf("expected ErrNetworkInvariant for extra subnet, got %v", err)
	}
	delete(f.subnets, extraSub)

	f.buckets[g.Bucket()].PublicAccessBlock.RestrictPublicBuckets = aws.Bool(false)
	if err := g.Create(ctx); !errors.Is(err, ErrNetworkInvariant) {
		t.Fatalf("expected ErrNetworkInvariant for open PublicAccessBlock, got %v", err)
	}
	f.buckets[g.Bucket()].PublicAccessBlock.RestrictPublicBuckets = aws.Bool(true)

	ep := f.vpcEndpoints[details.S3EndpointID]
	savedRTs := append([]string(nil), ep.RouteTableIds...)
	ep.RouteTableIds = nil
	if err := g.Create(ctx); !errors.Is(err, ErrNetworkInvariant) {
		t.Fatalf("expected ErrNetworkInvariant for detached S3 endpoint, got %v", err)
	}
	ep.RouteTableIds = savedRTs

	privRT := f.routeTables[savedRTs[0]]
	savedRoutes := append([]ec2types.Route(nil), privRT.Routes...)
	privRT.Routes = nil
	if err := g.Create(ctx); !errors.Is(err, ErrNetworkInvariant) {
		t.Fatalf("expected ErrNetworkInvariant for missing NAT route, got %v", err)
	}
	privRT.Routes = savedRoutes
}

func TestInstallAndCreateRecoverFromRollbackCompleteStacks(t *testing.T) {
	ctx := context.Background()
	f := newFakeAWS()
	f.stacks[testRun+"-guard"] = &fakeStack{
		Name:   testRun + "-guard",
		Status: cfntypes.StackStatusRollbackComplete,
		Tags:   []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, writeFakeBootstrap(t)); err != nil {
		t.Fatalf("Install recovery failed: %v", err)
	}
	if f.stacks[testRun+"-guard"].Status != cfntypes.StackStatusCreateComplete {
		t.Fatalf("expected CREATE_COMPLETE after rollback recovery")
	}

	f.stacks[testRun+"-network"] = &fakeStack{
		Name:   testRun + "-network",
		Status: cfntypes.StackStatusRollbackComplete,
		Tags:   []cfntypes.Tag{{Key: aws.String(RunTagKey), Value: aws.String(testRun)}},
	}
	if err := g.Create(ctx); err != nil {
		t.Fatalf("Create recovery failed: %v", err)
	}
	if g.Bucket() != WorkBucketName(testRun, testAccount) || f.stacks[testRun+"-network"].Status != cfntypes.StackStatusCreateComplete {
		t.Fatalf("network stack did not recover cleanly")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestRealAWSConfigOfflineSTSVerification(t *testing.T) {
	ctx := context.Background()
	xmlResp := `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <GetCallerIdentityResult>
    <Arn>arn:aws:sts::` + testAccount + `:assumed-role/driver/session</Arn>
    <UserId>AROAEXAMPLE:driver</UserId>
    <Account>` + testAccount + `</Account>
  </GetCallerIdentityResult>
</GetCallerIdentityResponse>`
	cfg := aws.Config{
		Region:      Region,
		Credentials: aws.AnonymousCredentials{},
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "sts.us-east-1.amazonaws.com" {
					t.Fatalf("unexpected host %q", req.URL.Host)
				}
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"text/xml"}},
					Body:       io.NopCloser(strings.NewReader(xmlResp)),
				}, nil
			}),
		},
	}
	g, err := New(cfg, testRun, testAccount)
	if err != nil {
		t.Fatalf("New with real aws.Config failed: %v", err)
	}
	caller, err := g.VerifyAccount(ctx)
	if err != nil {
		t.Fatalf("VerifyAccount via offline HTTP transport failed: %v", err)
	}
	if caller.Account != testAccount || caller.UserID != "AROAEXAMPLE:driver" || g.Region() != Region {
		t.Fatalf("unexpected caller: %+v", caller)
	}
}

func TestHMACCrossLanguageParityVector(t *testing.T) {
	secret := strings.Repeat("a", 64)
	payload := map[string]any{
		"run":          testRun,
		"account":      testAccount,
		"region":       Region,
		"deadline_utc": "2026-12-16T23:30:00Z",
		"keep_guard":   false,
		"reason":       "expiry",
	}
	canonical, err := MarshalCanonicalJSON(payload)
	if err != nil {
		t.Fatalf("MarshalCanonicalJSON: %v", err)
	}
	wantCanonical := `{"account":"111122223333","deadline_utc":"2026-12-16T23:30:00Z","keep_guard":false,"reason":"expiry","region":"us-east-1","run":"rzm-0123456789ab"}`
	if string(canonical) != wantCanonical {
		t.Fatalf("canonical JSON mismatch:\n got: %s\nwant: %s", canonical, wantCanonical)
	}
	signed, err := SignEventPayload(secret, payload)
	if err != nil {
		t.Fatalf("SignEventPayload: %v", err)
	}
	const wantMAC = "f632ddcba39a97fc6b7215961274e70adb3e1d93af74818358a662a1a60c666a"
	if signed["auth_mac"] != wantMAC {
		t.Fatalf("auth_mac mismatch:\n got: %v\nwant: %s", signed["auth_mac"], wantMAC)
	}
	ok, err := VerifyEventAuthMAC(secret, signed)
	if err != nil || !ok {
		t.Fatalf("VerifyEventAuthMAC failed: ok=%v err=%v", ok, err)
	}
}

func TestInstallAcceptsRealStaticLinuxArm64Bootstrap(t *testing.T) {
	ctx := context.Background()
	binPath := filepath.Join(t.TempDir(), "bootstrap")
	cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath", "-tags", "lambda.norpc", "-ldflags=-s -w", "-o", binPath, "./cmd/cleanup-lambda")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("static linux/arm64 build failed: %v\n%s", err, out)
	}
	rawBin, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("read compiled bootstrap: %v", err)
	}

	f := newFakeAWS()
	g := f.newGuard(t, testRun, testAccount)
	if err := g.Install(ctx, binPath); err != nil {
		t.Fatalf("Install with real compiled bootstrap failed: %v", err)
	}
	fn := f.lambdas[CleanupLambdaName(testRun)]
	zr, err := zip.NewReader(bytes.NewReader(fn.ZipFile), int64(len(fn.ZipFile)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "bootstrap" || zr.File[0].Mode()&0o755 != 0o755 {
		t.Fatalf("invalid uploaded Lambda zip: err=%v count=%d", err, len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatalf("open zip bootstrap: %v", err)
	}
	defer rc.Close()
	gotBin, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read zip bootstrap: %v", err)
	}
	if !bytes.Equal(gotBin, rawBin) {
		t.Fatalf("zipped bootstrap bytes differ from compiled binary (%d vs %d)", len(gotBin), len(rawBin))
	}
}
