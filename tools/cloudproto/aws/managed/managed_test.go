package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"gopkg.in/yaml.v3"
)

type managedBackendContract interface {
	Create(context.Context) error
	Prepare(context.Context, string, string) (map[string]string, error)
	Start(context.Context, string) (string, error)
	Stop(context.Context, string) error
	Healthy(context.Context, string) (bool, error)
	Floor(context.Context, int) error
	Hosts(context.Context) ([]string, error)
	Close(context.Context) error
}

var _ managedBackendContract = (*Managed)(nil)

func noSleep(_ context.Context, _ time.Duration) error { return nil }

func TestBoundaryValidationRejectsBadInputs(t *testing.T) {
	a := newFakeAWS()
	net := testNetwork()

	for _, badRun := range []string{"rzm-0123456789AB", "rzm-123", "other-0123456789ab", ""} {
		if _, err := New(testAWSConfig(), badRun, testAccountID, testBucket, net, "", WithClients(a.clients())); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for run %q, got %v", badRun, err)
		}
	}
	for _, badAcct := range []string{"123", "11112222333a", ""} {
		if _, err := New(testAWSConfig(), testRunID, badAcct, testBucket, net, "", WithClients(a.clients())); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for account %q, got %v", badAcct, err)
		}
	}
	if _, err := New(aws.Config{}, testRunID, testAccountID, testBucket, net, "", WithClients(a.clients())); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for missing region, got %v", err)
	}
	if _, err := New(testAWSConfig(), testRunID, testAccountID, "192.168.1.1", net, "", WithClients(a.clients())); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for IP bucket, got %v", err)
	}
	sameNet := testNetwork()
	sameNet["TaskSubnet"] = sameNet["HostSubnet"]
	if _, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, sameNet, "", WithClients(a.clients())); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for identical subnets, got %v", err)
	}
	if _, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, map[string]string{"HostSubnet": net["HostSubnet"]}, "", WithClients(a.clients())); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for incomplete network, got %v", err)
	}
	if _, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, net, "", WithScaleInAfter(61), WithClients(a.clients())); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for scaleInAfter=61, got %v", err)
	}
	if _, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, net, "", WithTmpfsSizeMiB(64), WithClients(a.clients())); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for tmpfsSizeMiB=64, got %v", err)
	}
	if _, err := ValidateVaultID("../escape"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for traversal vault id, got %v", err)
	}
	if _, err := ValidateVaultID("vault/*"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for wildcard vault id, got %v", err)
	}
	if _, err := ValidateIssuerHex("abcd"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for short issuer hex, got %v", err)
	}
}

func TestAccountOwnershipMismatchAndRootRejected(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())

	a := newFakeAWS()
	a.accountID = "999988887777"
	m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts, WithClients(a.clients()), WithRunner(newFakeRunner(a)))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx); !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "does not match expected account") {
		t.Fatalf("expected account mismatch ErrPrerequisite, got %v", err)
	}

	a2 := newFakeAWS()
	a2.callerARN = fmt.Sprintf("arn:aws:iam::%s:root", testAccountID)
	m2, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts, WithClients(a2.clients()), WithRunner(newFakeRunner(a2)))
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Create(ctx); !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "root") {
		t.Fatalf("expected root rejection ErrPrerequisite, got %v", err)
	}
}

func TestArtifactValidationEnforcesStaticARM64AndPEM(t *testing.T) {
	base := t.TempDir()
	d := makeArtifactsDir(t, base)
	validated, err := ValidateArtifactsDir(d)
	if err != nil {
		t.Fatalf("expected valid artifacts dir, got %v", err)
	}
	if len(validated) != 4 {
		t.Fatalf("expected 4 artifacts, got %d", len(validated))
	}

	if err := os.WriteFile(filepath.Join(d, "relay"), makeELF64Bytes(EMAArch64, true), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateArtifactsDir(d); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "statically linked") {
		t.Fatalf("expected statically linked ErrValidation, got %v", err)
	}

	if err := os.WriteFile(filepath.Join(d, "relay"), makeELF64Bytes(EMX86_64, false), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateArtifactsDir(d); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "ARM64") {
		t.Fatalf("expected ARM64 ErrValidation, got %v", err)
	}

	d2 := makeArtifactsDir(t, filepath.Join(base, "case2"))
	if err := os.WriteFile(filepath.Join(d2, "ca-certificates.crt"), []byte("not a cert\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateArtifactsDir(d2); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "PEM") {
		t.Fatalf("expected PEM ErrValidation, got %v", err)
	}

	d3 := makeArtifactsDir(t, filepath.Join(base, "case3"))
	target := filepath.Join(base, "real-relay")
	if err := os.WriteFile(target, makeELF64Bytes(EMAArch64, false), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(d3, "relay"))
	if err := os.Symlink(target, filepath.Join(d3, "relay")); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateArtifactsDir(d3); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected symlink rejection ErrValidation, got %v", err)
	}
}

func decodeCFNYAMLNode(node *yaml.Node) any {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) > 0 {
			return decodeCFNYAMLNode(node.Content[0])
		}
		return nil
	case yaml.MappingNode:
		m := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			m[node.Content[i].Value] = decodeCFNYAMLNode(node.Content[i+1])
		}
		return m
	case yaml.SequenceNode:
		s := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			s = append(s, decodeCFNYAMLNode(child))
		}
		return s
	case yaml.ScalarNode:
		if node.Tag == "!Ref" || node.Tag == "!Sub" || node.Tag == "!GetAtt" {
			return map[string]any{node.Tag: node.Value}
		}
		var out any
		_ = node.Decode(&out)
		return out
	default:
		return node.Value
	}
}

func resolveCFNValue(v any) any {
	net := testNetwork()
	switch x := v.(type) {
	case map[string]any:
		if ref, ok := x["!Ref"].(string); ok {
			refs := map[string]string{
				"RunId":          testRunID,
				"AWS::Region":    testRegion,
				"AWS::AccountId": testAccountID,
				"AWS::Partition": "aws",
				"HostSubnet":     net["HostSubnet"],
				"SecurityGroup":  net["SecurityGroup"],
			}
			if val, exists := refs[ref]; exists {
				return val
			}
			return ref
		}
		if sub, ok := x["!Sub"].(string); ok {
			r := strings.NewReplacer(
				"${RunId}", testRunID,
				"${AWS::Region}", testRegion,
				"${AWS::AccountId}", testAccountID,
				"${AWS::Partition}", "aws",
				"${HostSubnet}", net["HostSubnet"],
				"${SecurityGroup}", net["SecurityGroup"],
			)
			return r.Replace(sub)
		}
		if ga, ok := x["!GetAtt"].(string); ok {
			switch ga {
			case "Repository.Arn":
				return fmt.Sprintf("arn:aws:ecr:%s:%s:repository/%s", testRegion, testAccountID, testRunID)
			case "InstanceRole.Arn":
				return fmt.Sprintf("arn:aws:iam::%s:role/%s-ecs-instance-role", testAccountID, testRunID)
			default:
				return ga
			}
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = resolveCFNValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = resolveCFNValue(val)
		}
		return out
	default:
		return v
	}
}

func stringSetFromStatements(doc map[string]any, field string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, raw := range doc["Statement"].([]any) {
		stmt := raw.(map[string]any)
		switch val := stmt[field].(type) {
		case string:
			out[val] = struct{}{}
		case []any:
			for _, item := range val {
				out[item.(string)] = struct{}{}
			}
		}
	}
	return out
}

func TestStackTemplateAndOfficialPubKeyStructure(t *testing.T) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(StackTemplate()), &root); err != nil {
		t.Fatalf("parse embedded stack.yaml: %v", err)
	}
	tpl := decodeCFNYAMLNode(&root).(map[string]any)
	resources := tpl["Resources"].(map[string]any)

	for _, raw := range resources {
		res := raw.(map[string]any)
		if res["Type"] == "AWS::ECS::ClusterCapacityProviderAssociations" {
			t.Fatal("stack must not use AWS::ECS::ClusterCapacityProviderAssociations")
		}
	}

	cp := resources["CapacityProvider"].(map[string]any)["Properties"].(map[string]any)
	if !reflect.DeepEqual(cp["ClusterName"], map[string]any{"!Ref": "Cluster"}) {
		t.Fatalf("unexpected ClusterName: %#v", cp["ClusterName"])
	}
	mip := cp["ManagedInstancesProvider"].(map[string]any)
	if mip["PropagateTags"] != "CAPACITY_PROVIDER" {
		t.Fatalf("unexpected PropagateTags: %#v", mip["PropagateTags"])
	}
	lt := mip["InstanceLaunchTemplate"].(map[string]any)
	if lt["NitroEnclavesEnabled"] != true {
		t.Fatalf("expected NitroEnclavesEnabled=true")
	}
	if !reflect.DeepEqual(lt["NetworkConfiguration"].(map[string]any)["Subnets"], []any{map[string]any{"!Ref": "HostSubnet"}}) {
		t.Fatalf("unexpected capacity provider Subnets")
	}
	req := lt["InstanceRequirements"].(map[string]any)
	if !reflect.DeepEqual(req["CpuManufacturers"], []any{"amazon-web-services"}) || req["LocalStorage"] != "excluded" {
		t.Fatalf("unexpected InstanceRequirements: %#v", req)
	}

	repo := resources["Repository"].(map[string]any)["Properties"].(map[string]any)
	if repo["ImageTagMutability"] != "IMMUTABLE" || repo["EmptyOnDelete"] != true {
		t.Fatalf("unexpected Repository config: %#v", repo)
	}

	managedPolicies := make(map[string]map[string]any)
	for logical, raw := range resources {
		res := raw.(map[string]any)
		if res["Type"] == "AWS::IAM::ManagedPolicy" {
			managedPolicies[logical] = res
		}
	}
	expectedBoundaries := map[string]bool{
		"InstancePermissionsBoundary":       true,
		"InfrastructurePermissionsBoundary": true,
		"TaskExecutionPermissionsBoundary":  true,
	}
	if len(managedPolicies) != len(expectedBoundaries) {
		t.Fatalf("unexpected managed policy set: %v", managedPolicies)
	}
	for logical, polRes := range managedPolicies {
		if !expectedBoundaries[logical] {
			t.Fatalf("unexpected managed policy %s", logical)
		}
		props := polRes["Properties"].(map[string]any)
		name := resolveCFNValue(props["ManagedPolicyName"]).(string)
		if !strings.HasPrefix(name, testRunID+"-") {
			t.Fatalf("%s missing run prefix: %q", logical, name)
		}
		resolved := resolveCFNValue(props["PolicyDocument"])
		rawJSON, err := json.Marshal(resolved)
		if err != nil {
			t.Fatal(err)
		}
		if len(rawJSON) > IAMManagedPolicyMaxChars {
			t.Fatalf("%s exceeds %d chars: %d", logical, IAMManagedPolicyMaxChars, len(rawJSON))
		}
	}

	for logical, raw := range resources {
		res := raw.(map[string]any)
		if res["Type"] == "AWS::IAM::Role" {
			pb, ok := res["Properties"].(map[string]any)["PermissionsBoundary"].(map[string]any)
			if !ok || managedPolicies[pb["!Ref"].(string)] == nil {
				t.Fatalf("IAM role %s missing run-scoped PermissionsBoundary", logical)
			}
		}
	}

	instBoundary := resolveCFNValue(managedPolicies["InstancePermissionsBoundary"]["Properties"].(map[string]any)["PolicyDocument"]).(map[string]any)
	instActions := stringSetFromStatements(instBoundary, "Action")
	wantInst := map[string]struct{}{
		"ecs:DiscoverPollEndpoint":         {},
		"ecs:RegisterContainerInstance":    {},
		"ecs:Poll":                         {},
		"ecs:StartTelemetrySession":        {},
		"ecs:PutSystemLogEvents":           {},
		"ecs:SubmitAttachmentStateChanges": {},
		"ecs:SubmitTaskStateChange":        {},
	}
	if !reflect.DeepEqual(instActions, wantInst) {
		t.Fatalf("instance boundary actions mismatch: got %v want %v", instActions, wantInst)
	}
	instResources := stringSetFromStatements(instBoundary, "Resource")
	for res := range instResources {
		if strings.HasSuffix(res, ":cluster/*") || strings.HasSuffix(res, ":container-instance/*") {
			t.Fatalf("overbroad instance resource %q", res)
		}
	}

	infraBoundary := resolveCFNValue(managedPolicies["InfrastructurePermissionsBoundary"]["Properties"].(map[string]any)["PolicyDocument"]).(map[string]any)
	infraActions := stringSetFromStatements(infraBoundary, "Action")
	if _, forbidden := infraActions["iam:CreateServiceLinkedRole"]; forbidden {
		t.Fatal("infra boundary must exclude iam:CreateServiceLinkedRole")
	}
	for a := range infraActions {
		for _, prefix := range []string{"kms:", "s3:", "logs:", "verifiedpermissions:", "cognito-idp:"} {
			if strings.HasPrefix(a, prefix) {
				t.Fatalf("unexpected infra action %q", a)
			}
		}
	}

	execBoundary := resolveCFNValue(managedPolicies["TaskExecutionPermissionsBoundary"]["Properties"].(map[string]any)["PolicyDocument"]).(map[string]any)
	execActions := stringSetFromStatements(execBoundary, "Action")
	wantExec := map[string]struct{}{
		"ecr:GetAuthorizationToken":       {},
		"ecr:BatchCheckLayerAvailability": {},
		"ecr:GetDownloadUrlForLayer":      {},
		"ecr:BatchGetImage":               {},
	}
	if !reflect.DeepEqual(execActions, wantExec) {
		t.Fatalf("exec boundary actions mismatch: got %v want %v", execActions, wantExec)
	}

	if _, err := parseP384PublicKey(GenpolicyPubKey()); err != nil {
		t.Fatalf("embedded official pubkey failed P-384 verification: %v", err)
	}
}

func TestFullLifecycleCreatePrepareStartFloorHealthyStopClose(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	a := newFakeAWS()
	runner := newFakeRunner(a)
	artifacts := makeArtifactsDir(t, tmp)
	bundleDir, pubKey := makeSignedGenpolicyBundle(t, tmp, bundleOpts{})

	m, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts,
		WithGenpolicyBundleDir(bundleDir),
		WithGenpolicyPubKey(pubKey),
		WithRunner(runner),
		WithClock(time.Now, noSleep),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := m.Create(ctx); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	info := m.CreateInfo()
	if info == nil || info.InstanceType != "m6g.xlarge" || len(info.ReservationENIs) != 9 {
		t.Fatalf("unexpected CreateInfo: %+v", info)
	}
	expectedPrefix := fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com/%s@sha256:", testAccountID, testRegion, testRunID)
	if !strings.HasPrefix(info.ReaderImage, expectedPrefix) || !strings.HasPrefix(info.PauseImage, expectedPrefix) {
		t.Fatalf("images not digest-pinned: reader=%q pause=%q", info.ReaderImage, info.PauseImage)
	}
	if aws.ToInt32(a.subnets[testNetwork()["HostSubnet"]].AvailableIpAddressCount) != 2 {
		t.Fatalf("expected 2 available IPs in host subnet")
	}

	if err := m.Create(ctx); err != nil {
		t.Fatalf("idempotent Create failed: %v", err)
	}
	info2 := m.CreateInfo()
	if info2.ReaderImage != info.ReaderImage || info2.PauseImage != info.PauseImage {
		t.Fatalf("idempotent Create changed images")
	}
	createStackCalls := 0
	for _, c := range a.calls {
		if c.service == "cloudformation" && c.op == "CreateStack" {
			createStackCalls++
		}
	}
	if createStackCalls != 1 {
		t.Fatalf("expected exactly 1 CreateStack call, got %d", createStackCalls)
	}

	prep, err := m.Prepare(ctx, "vault-alpha", testIssuerHex)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}
	wantPrep := map[string]string{"pcr17": testSamplePCR17, "pcr8_service_name": "ecs.amazonaws.com"}
	if !reflect.DeepEqual(prep, wantPrep) {
		t.Fatalf("unexpected Prepare result: got %v want %v", prep, wantPrep)
	}

	var taskRoles []string
	for name := range a.roles {
		if strings.HasPrefix(name, testRunID+"-task-") {
			taskRoles = append(taskRoles, name)
		}
	}
	if len(taskRoles) != 1 {
		t.Fatalf("expected 1 vault task role, got %v", taskRoles)
	}
	var inlineDoc map[string]any
	if err := json.Unmarshal([]byte(a.roleInline[taskRoles[0]]["VaultMailboxReadOnly"]), &inlineDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inlineDoc, BuildVaultTaskPolicy(testBucket, "vault-alpha")) {
		t.Fatalf("unexpected vault task inline policy: %#v", inlineDoc)
	}

	var readerTD *ecstypes.TaskDefinition
	for _, rec := range a.taskDefs {
		if strings.HasPrefix(aws.ToString(rec.td.Family), testRunID+"-reader-") {
			cp := rec.td
			readerTD = &cp
		}
	}
	if readerTD == nil || readerTD.TrustedExecutionConfiguration.IsolationMode != ExpectedIsolationMode ||
		aws.ToString(readerTD.TrustedExecutionConfiguration.AttestationPolicy) != testSampleEnvelope {
		t.Fatalf("unexpected reader task definition: %+v", readerTD)
	}
	if err := VerifyReaderTaskDefinition(readerTD, "vault-alpha", strings.ToLower(testIssuerHex), testBucket, testRegion, MinTmpfsMiB, true); err != nil {
		t.Fatalf("registered reader task definition failed verification: %v", err)
	}

	a.addManagedHost("i-0aaa1111111111111", false)
	hosts, err := m.Hosts(ctx)
	if err != nil || !reflect.DeepEqual(hosts, []string{"i-0aaa1111111111111"}) {
		t.Fatalf("unexpected Hosts: %v err=%v", hosts, err)
	}

	if err := m.Floor(ctx, 1); err != nil {
		t.Fatalf("Floor(1) failed: %v", err)
	}
	if len(m.ReservationTasks()) != 1 {
		t.Fatalf("expected 1 reservation task, got %v", m.ReservationTasks())
	}
	var reserveTD *ecstypes.TaskDefinition
	for _, rec := range a.taskDefs {
		if aws.ToString(rec.td.Family) == testRunID+"-reserve" {
			cp := rec.td
			reserveTD = &cp
		}
	}
	if reserveTD == nil || aws.ToString(reserveTD.TaskRoleArn) != "" ||
		reserveTD.TrustedExecutionConfiguration.IsolationMode != ExpectedIsolationMode {
		t.Fatalf("reservation task definition must be data-free CONFIDENTIAL_SANDBOX")
	}

	a.addManagedHost("i-0bbb2222222222222", false)
	if err := m.Floor(ctx, 2); err != nil {
		t.Fatalf("Floor(2) failed: %v", err)
	}
	if len(m.ReservationTasks()) != 2 {
		t.Fatalf("expected 2 reservation tasks, got %v", m.ReservationTasks())
	}
	hosts, err = m.Hosts(ctx)
	if err != nil || !reflect.DeepEqual(hosts, []string{"i-0aaa1111111111111", "i-0bbb2222222222222"}) {
		t.Fatalf("unexpected Hosts: %v err=%v", hosts, err)
	}

	if err := m.Floor(ctx, 1); err != nil {
		t.Fatalf("Floor(1) scale-down failed: %v", err)
	}
	if len(m.ReservationTasks()) != 1 {
		t.Fatalf("expected 1 reservation task after scale-down, got %v", m.ReservationTasks())
	}

	handle, err := m.Start(ctx, "vault-alpha")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if !strings.HasPrefix(handle, fmt.Sprintf("arn:aws:ecs:%s:%s:task/%s/", testRegion, testAccountID, testRunID)) {
		t.Fatalf("unexpected task handle %q", handle)
	}
	ok, err := m.Healthy(ctx, handle)
	if err != nil || !ok {
		t.Fatalf("expected healthy=true, got ok=%v err=%v", ok, err)
	}
	var lastRunTask *ecs.RunTaskInput
	for _, c := range a.calls {
		if c.service == "ecs" && c.op == "RunTask" {
			lastRunTask = c.payload.(*ecs.RunTaskInput)
		}
	}
	if lastRunTask.LaunchType != "" || lastRunTask.Overrides != nil {
		t.Fatalf("RunTask must omit launchType and overrides")
	}
	if len(lastRunTask.CapacityProviderStrategy) != 1 || aws.ToString(lastRunTask.CapacityProviderStrategy[0].CapacityProvider) != testRunID+"-managed-cp" {
		t.Fatalf("unexpected capacityProviderStrategy: %+v", lastRunTask.CapacityProviderStrategy)
	}
	awsvpc := lastRunTask.NetworkConfiguration.AwsvpcConfiguration
	if !reflect.DeepEqual(awsvpc.Subnets, []string{testNetwork()["TaskSubnet"]}) || awsvpc.AssignPublicIp != ecstypes.AssignPublicIpDisabled {
		t.Fatalf("unexpected awsvpc config: %+v", awsvpc)
	}

	if err := m.Stop(ctx, handle); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if ok, _ := m.Healthy(ctx, handle); ok {
		t.Fatal("expected healthy=false after Stop")
	}
	if err := m.Stop(ctx, handle); err != nil {
		t.Fatalf("idempotent Stop failed: %v", err)
	}

	if err := m.Floor(ctx, 0); err != nil {
		t.Fatalf("Floor(0) failed: %v", err)
	}
	if len(m.ReservationTasks()) != 0 {
		t.Fatalf("expected 0 reservation tasks after Floor(0)")
	}

	reattached, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts,
		WithGenpolicyBundleDir(bundleDir),
		WithGenpolicyPubKey(pubKey),
		WithRunner(runner),
		WithClock(time.Now, noSleep),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}
	prepBeta, err := reattached.Prepare(ctx, "vault-beta", testIssuerHex)
	if err != nil || !reflect.DeepEqual(prepBeta, wantPrep) {
		t.Fatalf("reattached Prepare failed: %v err=%v", prepBeta, err)
	}
	if err := reattached.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if len(a.stacks) != 0 || len(a.taskDefs) != 0 || len(a.roles) != 0 || len(a.policies) != 0 || len(a.enis) != 9 || len(a.ecrImages[testRunID]) != 0 {
		t.Fatalf("residual resources after Close: stacks=%d tds=%d roles=%d policies=%d enis=%d images=%d",
			len(a.stacks), len(a.taskDefs), len(a.roles), len(a.policies), len(a.enis), len(a.ecrImages[testRunID]))
	}
	if err := reattached.Close(ctx); err != nil {
		t.Fatalf("idempotent Close failed: %v", err)
	}
}

func TestComputeRoleOptInKeepsBaseRoleMandatory(t *testing.T) {
	ctx := context.Background()
	a := newFakeAWS()
	delete(a.slrs, "AWSServiceRoleForECSCompute")
	m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), "", WithAllowECSComputeRole(true), WithClients(a.clients()))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.VerifyServiceLinkedRoles(ctx); err != nil {
		t.Fatalf("expected opt-in to allow missing compute role, got %v", err)
	}
	delete(a.slrs, "AWSServiceRoleForECS")
	if err := m.VerifyServiceLinkedRoles(ctx); !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "AWSServiceRoleForECS") {
		t.Fatalf("expected mandatory base SLR ErrPrerequisite, got %v", err)
	}
}

func TestCreateFailsClosedWhenSLRMissingOrWrongPath(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())

	a := newFakeAWS()
	delete(a.slrs, "AWSServiceRoleForECSCompute")
	m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts, WithRunner(newFakeRunner(a)), WithClients(a.clients()))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx); !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "AWSServiceRoleForECSCompute") {
		t.Fatalf("expected missing SLR ErrPrerequisite, got %v", err)
	}
	if len(a.enis) != 9 || len(a.stacks) != 0 {
		t.Fatalf("Create mutated state after SLR failure")
	}

	a2 := newFakeAWS()
	a2.slrs["AWSServiceRoleForECS"] = "/custom/"
	m2, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts, WithRunner(newFakeRunner(a2)), WithClients(a2.clients()))
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Create(ctx); !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "unexpected path") {
		t.Fatalf("expected wrong SLR path ErrPrerequisite, got %v", err)
	}
}

func TestR2HostSubnetCapFailuresStopBeforeStackCreation(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())
	net := testNetwork()

	cases := []struct {
		name   string
		mutate func(*fakeAWS)
		want   string
	}{
		{
			name: "wrong prefixlen",
			mutate: func(a *fakeAWS) {
				a.subnets[net["HostSubnet"]].CidrBlock = aws.String("10.99.0.0/27")
			},
			want: "/28",
		},
		{
			name: "ipv6 enabled",
			mutate: func(a *fakeAWS) {
				a.subnets[net["HostSubnet"]].Ipv6CidrBlockAssociationSet = []ec2types.SubnetIpv6CidrBlockAssociation{
					{Ipv6CidrBlock: aws.String("2001:db8::/64")},
				}
			},
			want: "IPv4-only",
		},
		{
			name: "az mismatch",
			mutate: func(a *fakeAWS) {
				a.subnets[net["TaskSubnet"]].AvailabilityZone = aws.String("us-east-1b")
			},
			want: "AZ",
		},
		{
			name: "foreign ENI",
			mutate: func(a *fakeAWS) {
				a.enis["eni-foreign"] = &ec2types.NetworkInterface{
					NetworkInterfaceId: aws.String("eni-foreign"),
					SubnetId:           aws.String(net["HostSubnet"]),
					Status:             ec2types.NetworkInterfaceStatusInUse,
					TagSet:             []ec2types.Tag{{Key: aws.String("RunId"), Value: aws.String("rzm-ffffffffffff")}},
				}
			},
			want: "unexpected ENI",
		},
		{
			name: "available ip mismatch",
			mutate: func(a *fakeAWS) {
				v := int32(3)
				a.availableIPOverride = &v
			},
			want: "cap invariant unmet",
		},
		{
			name: "attached reservation ENI",
			mutate: func(a *fakeAWS) {
				a.enis["eni-res-0000"].Status = ec2types.NetworkInterfaceStatusInUse
				a.enis["eni-res-0000"].Attachment = &ec2types.NetworkInterfaceAttachment{InstanceId: aws.String("i-other")}
			},
			want: "detached/available",
		},
		{
			name: "too few task subnet IPs",
			mutate: func(a *fakeAWS) {
				a.subnets[net["TaskSubnet"]].AvailableIpAddressCount = aws.Int32(3)
			},
			want: "free IPs",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newFakeAWS()
			tc.mutate(a)
			m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, net, artifacts, WithRunner(newFakeRunner(a)), WithClients(a.clients()))
			if err != nil {
				t.Fatal(err)
			}
			err = m.Create(ctx)
			if !errors.Is(err, ErrHostCap) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected ErrHostCap containing %q, got %v", tc.want, err)
			}
			if len(a.stacks) != 0 {
				t.Fatal("stack should not be created on host-cap failure")
			}
		})
	}
}

func TestCreateFailsClosedWhenNoEligibleGravitonNitroInstanceType(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())
	a := newFakeAWS()
	info := a.instanceTypes["m6g.xlarge"]
	info.NitroEnclavesSupport = ec2types.NitroEnclavesSupportUnsupported
	a.instanceTypes["m6g.xlarge"] = info

	m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts, WithRunner(newFakeRunner(a)), WithClients(a.clients()))
	if err != nil {
		t.Fatal(err)
	}
	err = m.Create(ctx)
	if !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "Nitro Enclaves") {
		t.Fatalf("expected ErrPrerequisite for Nitro Enclaves, got %v", err)
	}
	if len(a.stacks) != 0 {
		t.Fatal("stack should not be created when no eligible instance type exists")
	}
}

func TestEmbeddedPauseGoCrossBuildsToStaticARM64ELF(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "pause.go")
	if err := os.WriteFile(srcPath, PauseSource(), 0o444); err != nil {
		t.Fatal(err)
	}
	outBin := filepath.Join(tmp, "pause")
	res, err := (ExecRunner{}).Run(ctx, CommandSpec{
		Argv: []string{"go", "build", "-trimpath", "-ldflags=-s -w", "-o", outBin, srcPath},
		Dir:  tmp,
		Env:  map[string]string{"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "arm64"},
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("pause.go cross-build failed: err=%v rc=%d stderr=%s", err, res.ExitCode, res.Stderr)
	}
	eMachine, isStatic, err := InspectELFHeader(outBin)
	if err != nil {
		t.Fatalf("InspectELFHeader failed: %v", err)
	}
	if eMachine != EMAArch64 || !isStatic {
		t.Fatalf("expected static ARM64 ELF, got e_machine=%d isStatic=%v", eMachine, isStatic)
	}
}

func TestCapacityProviderAndStackStateReconciliationFailures(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())
	net := testNetwork()

	t.Run("unhealthy existing stack fails Create", func(t *testing.T) {
		a := newFakeAWS()
		a.stacks[testRunID+"-managed"] = &cfntypes.Stack{
			StackName:   aws.String(testRunID + "-managed"),
			StackStatus: cfntypes.StackStatusRollbackComplete,
			Tags:        []cfntypes.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}},
		}
		m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, net, artifacts, WithRunner(newFakeRunner(a)), WithClients(a.clients()))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Create(ctx); !errors.Is(err, ErrManaged) || !strings.Contains(err.Error(), "unhealthy state") {
			t.Fatalf("expected unhealthy stack ErrManaged, got %v", err)
		}
	})

	cpCases := []struct {
		name   string
		mutate func(*ecstypes.CapacityProvider)
		want   string
	}{
		{"inactive", func(cp *ecstypes.CapacityProvider) { cp.Status = ecstypes.CapacityProviderStatusInactive }, "status is"},
		{"nitro disabled", func(cp *ecstypes.CapacityProvider) {
			cp.ManagedInstancesProvider.InstanceLaunchTemplate.NitroEnclavesEnabled = aws.Bool(false)
		}, "nitroEnclavesEnabled"},
		{"extra subnet", func(cp *ecstypes.CapacityProvider) {
			cp.ManagedInstancesProvider.InstanceLaunchTemplate.NetworkConfiguration.Subnets = []string{net["HostSubnet"], net["TaskSubnet"]}
		}, "subnets must be exactly"},
		{"local storage enabled", func(cp *ecstypes.CapacityProvider) {
			cp.ManagedInstancesProvider.InstanceLaunchTemplate.LocalStorageConfiguration = &ecstypes.ManagedInstancesLocalStorageConfiguration{UseLocalStorage: true}
		}, "useLocalStorage"},
	}

	for _, tc := range cpCases {
		t.Run(tc.name, func(t *testing.T) {
			a := newFakeAWS()
			m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, net, artifacts, WithRunner(newFakeRunner(a)), WithClients(a.clients()))
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Create(ctx); err != nil {
				t.Fatal(err)
			}
			tc.mutate(a.capacityProviders[testRunID+"-managed-cp"])
			if err := m.Create(ctx); !errors.Is(err, ErrHostCap) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected ErrHostCap containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestHostSubnetENIOwnershipFallbackViaEC2InstanceTags(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())
	net := testNetwork()
	a := newFakeAWS()
	m, err := New(testAWSConfig(), testRunID, testAccountID, testBucket, net, artifacts, WithRunner(newFakeRunner(a)), WithClients(a.clients()))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx); err != nil {
		t.Fatal(err)
	}

	a.ec2Instances["i-owned-booting"] = &ec2types.Instance{
		InstanceId: aws.String("i-owned-booting"),
		Tags:       []ec2types.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}},
	}
	a.enis["eni-booting"] = &ec2types.NetworkInterface{
		NetworkInterfaceId: aws.String("eni-booting"),
		SubnetId:           aws.String(net["HostSubnet"]),
		Status:             ec2types.NetworkInterfaceStatusInUse,
		Attachment:         &ec2types.NetworkInterfaceAttachment{InstanceId: aws.String("i-owned-booting")},
	}
	if err := m.Create(ctx); err != nil {
		t.Fatalf("expected booting run-owned EC2 ENI to pass reconciliation, got %v", err)
	}

	a.ec2Instances["i-foreign"] = &ec2types.Instance{
		InstanceId: aws.String("i-foreign"),
		Tags:       []ec2types.Tag{{Key: aws.String("RunId"), Value: aws.String("rzm-ffffffffffff")}},
	}
	a.enis["eni-booting"].Attachment.InstanceId = aws.String("i-foreign")
	if err := m.Create(ctx); !errors.Is(err, ErrHostCap) || !strings.Contains(err.Error(), "non-run instance") {
		t.Fatalf("expected non-run instance ErrHostCap, got %v", err)
	}
}

func TestConcurrentHealthyAndHostsAreRaceFree(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	a := newFakeAWS()
	bundleDir, pubKey := makeSignedGenpolicyBundle(t, tmp, bundleOpts{})
	m, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, tmp),
		WithGenpolicyBundleDir(bundleDir),
		WithGenpolicyPubKey(pubKey),
		WithRunner(newFakeRunner(a)),
		WithClock(time.Now, noSleep),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, "vault-race", testIssuerHex); err != nil {
		t.Fatal(err)
	}
	handle, err := m.Start(ctx, "vault-race")
	if err != nil {
		t.Fatal(err)
	}
	a.addManagedHost("i-race-01", false)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if ok, err := m.Healthy(ctx, handle); err != nil || !ok {
				t.Errorf("concurrent Healthy failed: ok=%v err=%v", ok, err)
			}
		}()
		go func() {
			defer wg.Done()
			if hosts, err := m.Hosts(ctx); err != nil || len(hosts) != 1 {
				t.Errorf("concurrent Hosts failed: hosts=%v err=%v", hosts, err)
			}
		}()
	}
	wg.Wait()
}
