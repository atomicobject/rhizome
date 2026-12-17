package managed

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

func TestGenpolicyVerificationRejectsTamperingAndBadOutputs(t *testing.T) {
	tmp := t.TempDir()

	badSigBundle, pubKey := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "sig"), bundleOpts{tamperSig: true})
	if _, _, err := VerifyGenpolicyBundle(badSigBundle, pubKey); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "signature verification failed") {
		t.Fatalf("expected signature verification ErrGenpolicy, got %v", err)
	}

	badTarBundle, pubKey2 := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "tar"), bundleOpts{tamperArchive: true})
	if _, _, err := VerifyGenpolicyBundle(badTarBundle, pubKey2); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch ErrGenpolicy, got %v", err)
	}

	badPathBundle, pubKey3 := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "trav"), bundleOpts{traversalEntry: "../evil"})
	if _, _, err := VerifyGenpolicyBundle(badPathBundle, pubKey3); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("expected unsafe path ErrGenpolicy, got %v", err)
	}

	nestedTravBundle, pubKey4 := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "nested"), bundleOpts{traversalEntry: "foo/../evil"})
	if _, _, err := VerifyGenpolicyBundle(nestedTravBundle, pubKey4); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("expected nested traversal unsafe path ErrGenpolicy, got %v", err)
	}

	symlinkBundle, pubKey5 := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "symlink"), bundleOpts{symlinkEntry: true})
	if _, _, err := VerifyGenpolicyBundle(symlinkBundle, pubKey5); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected regular-file ErrGenpolicy, got %v", err)
	}

	wrongPCR8 := fmt.Sprintf(`{"Condition":{"StringEqualsIgnoreCase":{"kms:RecipientAttestation:PCR17":%q,"kms:RecipientAttestation:PCR8:ServiceName":"eks.amazonaws.com"}}}`, testSamplePCR17)
	if _, err := ParseGenpolicyPCRs(wrongPCR8); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "PCR8 service name") {
		t.Fatalf("expected PCR8 service name ErrGenpolicy, got %v", err)
	}

	if _, err := ParseGenpolicyPCRs(`{"kms:RecipientAttestation:PCR17":"deadbeef"}`); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "PCR17") {
		t.Fatalf("expected invalid PCR17 ErrGenpolicy, got %v", err)
	}

	fragment := fmt.Sprintf("\"Condition\": {\n  \"StringEqualsIgnoreCase\": {\n    \"kms:RecipientAttestation:PCR17\": %q,\n    \"kms:RecipientAttestation:PCR8:ServiceName\": \"ecs.amazonaws.com\"\n  }\n}", strings.ToUpper(testSamplePCR17))
	if got, err := ParseGenpolicyPCRs(fragment); err != nil || got != testSamplePCR17 {
		t.Fatalf("expected valid fragment PCR17, got %q err=%v", got, err)
	}
	if got, err := ParseGenpolicyPCRs("--- KMS Key Policy Condition ---\n" + fragment + "\n"); err != nil || got != testSamplePCR17 {
		t.Fatalf("expected valid prefixed fragment PCR17, got %q err=%v", got, err)
	}
	if _, err := ParseGenpolicyPCRs("--- Unknown result ---\n" + fragment); !errors.Is(err, ErrGenpolicy) {
		t.Fatalf("expected unknown prefix ErrGenpolicy, got %v", err)
	}

	if _, err := exec.LookPath("openssl"); err == nil {
		goodBundle, goodPub := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "script-ok"), bundleOpts{})
		goodPubPath := filepath.Join(tmp, "good.pub")
		badPubPath := filepath.Join(tmp, "bad.pub")
		if err := os.WriteFile(goodPubPath, goodPub, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(badPubPath, pubKey, 0o644); err != nil {
			t.Fatal(err)
		}
		script, err := filepath.Abs("verify_genpolicy.sh")
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(script, "--bundle-dir", goodBundle, "--pubkey", goodPubPath).CombinedOutput()
		if err != nil {
			t.Fatalf("verify_genpolicy.sh failed on Go-signed bundle: %v (%s)", err, string(out))
		}
		if _, statErr := os.Stat(strings.TrimSpace(string(out))); statErr != nil {
			t.Fatalf("verify_genpolicy.sh output missing: %v", statErr)
		}
		if err := exec.Command(script, "--bundle-dir", badSigBundle, "--pubkey", badPubPath).Run(); err == nil {
			t.Fatal("verify_genpolicy.sh accepted tampered signature")
		}
	}
}

func TestReaderTaskDefinitionInvariantsRejectInsecureVariants(t *testing.T) {
	baseParams := ReaderTaskDefParams{
		Run:                  testRunID,
		Vault:                "v1",
		IssuerHex:            strings.ToLower(testIssuerHex),
		Bucket:               testBucket,
		Region:               testRegion,
		ImageRef:             fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com/%s@sha256:%s", testAccountID, testRegion, testRunID, strings.Repeat("0", 64)),
		ExecutionRoleARN:     fmt.Sprintf("arn:aws:iam::%s:role/%s-ecs-exec-role", testAccountID, testRunID),
		TaskRoleARN:          fmt.Sprintf("arn:aws:iam::%s:role/%s-task-v1", testAccountID, testRunID),
		CPU:                  "512",
		Memory:               "1024",
		TmpfsSizeMiB:         128,
		AttestationPolicyB64: testSampleEnvelope,
	}
	baseTD := registerInputAsTaskDefinition(BuildReaderTaskDefinition(baseParams))
	if err := VerifyReaderTaskDefinition(baseTD, "v1", strings.ToLower(testIssuerHex), testBucket, testRegion, MinTmpfsMiB, true); err != nil {
		t.Fatalf("base reader task definition failed verification: %v", err)
	}

	mutations := []struct {
		name   string
		mutate func(*ecstypes.TaskDefinition)
	}{
		{"extra launch arg", func(td *ecstypes.TaskDefinition) {
			td.ContainerDefinitions[0].Command = append(td.ContainerDefinitions[0].Command, "--launch", "abc")
		}},
		{"writable rootfs", func(td *ecstypes.TaskDefinition) {
			td.ContainerDefinitions[0].ReadonlyRootFilesystem = aws.Bool(false)
		}},
		{"missing noexec", func(td *ecstypes.TaskDefinition) {
			td.ContainerDefinitions[0].LinuxParameters.Tmpfs[0].MountOptions = []string{"rw", "nosuid", "nodev"}
		}},
		{"read-only tmpfs", func(td *ecstypes.TaskDefinition) {
			td.ContainerDefinitions[0].LinuxParameters.Tmpfs[0].MountOptions = []string{"ro", "noexec", "nosuid", "nodev"}
		}},
		{"isolated sandbox fallback", func(td *ecstypes.TaskDefinition) {
			td.TrustedExecutionConfiguration.IsolationMode = ecstypes.IsolationModeIsolatedSandbox
		}},
		{"unpinned latest image", func(td *ecstypes.TaskDefinition) {
			td.ContainerDefinitions[0].Image = aws.String(fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com/%s:latest", testAccountID, testRegion, testRunID))
		}},
		{"parent log configuration", func(td *ecstypes.TaskDefinition) {
			td.ContainerDefinitions[0].LogConfiguration = &ecstypes.LogConfiguration{LogDriver: ecstypes.LogDriverAwslogs}
		}},
		{"host volume mount", func(td *ecstypes.TaskDefinition) {
			td.Volumes = []ecstypes.Volume{{Name: aws.String("host-vol")}}
		}},
	}

	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			td := registerInputAsTaskDefinition(BuildReaderTaskDefinition(baseParams))
			tc.mutate(td)
			if err := VerifyReaderTaskDefinition(td, "v1", strings.ToLower(testIssuerHex), testBucket, testRegion, MinTmpfsMiB, true); !errors.Is(err, ErrLaunch) {
				t.Fatalf("expected ErrLaunch for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestPlaintextFallbackTmpfsHealthAndHostCapEnforcement(t *testing.T) {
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
		t.Fatal(err)
	}

	if _, err := m.Start(ctx, "vault-unprepared"); !errors.Is(err, ErrLaunch) || !strings.Contains(err.Error(), "must be prepared") {
		t.Fatalf("expected unprepared ErrLaunch, got %v", err)
	}

	a.mutateRegisteredTD = func(td *ecstypes.TaskDefinition) {
		td.ContainerDefinitions[0].LinuxParameters.Tmpfs[0].Size = 64
	}
	if _, err := m.Prepare(ctx, "vault-bad-tmpfs", testIssuerHex); !errors.Is(err, ErrLaunch) || !strings.Contains(err.Error(), ">= 128 MiB") {
		t.Fatalf("expected shrunk tmpfs ErrLaunch, got %v", err)
	}
	a.mutateRegisteredTD = nil

	if _, err := m.Prepare(ctx, "vault-a", testIssuerHex); err != nil {
		t.Fatal(err)
	}
	a.runTaskIsolationOverride = ecstypes.IsolationModeIsolatedSandbox
	if _, err := m.Start(ctx, "vault-a"); !errors.Is(err, ErrLaunch) || !strings.Contains(err.Error(), "non-confidential") {
		t.Fatalf("expected non-confidential ErrLaunch, got %v", err)
	}
	stopped := false
	for _, c := range a.calls {
		if c.service == "ecs" && c.op == "StopTask" {
			stopped = true
		}
	}
	if !stopped {
		t.Fatal("expected rollback StopTask after non-confidential launch")
	}
	a.runTaskIsolationOverride = ""

	handle, err := m.Start(ctx, "vault-a")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := m.Healthy(ctx, handle); !ok {
		t.Fatal("expected healthy=true")
	}
	a.tasks[handle].TrustedExecutionSummary.AttestationPolicyStatus = ecstypes.AttestationPolicyStatus("NOT_CONFIGURED")
	if ok, _ := m.Healthy(ctx, handle); ok {
		t.Fatal("expected healthy=false when attestationPolicyStatus != CONFIGURED")
	}
	a.tasks[handle].TrustedExecutionSummary.AttestationPolicyStatus = ExpectedAttestationStatus
	a.tasks[handle].Containers[0].ExitCode = aws.Int32(0)
	if ok, _ := m.Healthy(ctx, handle); ok {
		t.Fatal("expected healthy=false when container exited")
	}

	if err := m.Floor(ctx, 3); !errors.Is(err, ErrHostCap) {
		t.Fatalf("expected ErrHostCap for Floor(3), got %v", err)
	}
	if err := m.Floor(ctx, -1); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for Floor(-1), got %v", err)
	}

	a.addManagedHost("i-01", false)
	a.addManagedHost("i-02", false)
	a.addManagedHost("i-03", false)
	if _, err := m.Start(ctx, "vault-a"); !errors.Is(err, ErrHostCap) || !strings.Contains(err.Error(), "exceeding cap of 2") {
		t.Fatalf("expected ErrHostCap for 3 hosts, got %v", err)
	}

	foreignTask := fmt.Sprintf("arn:aws:ecs:%s:%s:task/other-cluster/00000000000000000000000000000001", testRegion, testAccountID)
	if err := m.Stop(ctx, foreignTask); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "does not belong to cluster") {
		t.Fatalf("expected ErrValidation for foreign task stop, got %v", err)
	}
	if ok, _ := m.Healthy(ctx, foreignTask); ok {
		t.Fatal("expected healthy=false for foreign task handle")
	}
}

func TestFloorReservationRollbackOnNonConfidentialLaunch(t *testing.T) {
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
		t.Fatal(err)
	}
	a.runTaskIsolationOverride = ecstypes.IsolationModeShared
	if err := m.Floor(ctx, 1); !errors.Is(err, ErrLaunch) {
		t.Fatalf("expected ErrLaunch on non-confidential reservation launch, got %v", err)
	}
	active, err := m.Reservations(ctx)
	if err != nil || len(active) != 0 {
		t.Fatalf("expected rolled-back reservation tasks to be stopped, got %v err=%v", active, err)
	}
}

func TestClosePreservesManagedStackUntilTasksAndPhysicalHostsAreGone(t *testing.T) {
	ctx := context.Background()
	artifacts := makeArtifactsDir(t, t.TempDir())

	for _, failure := range []string{"stop_tasks", "drain_hosts"} {
		t.Run(failure, func(t *testing.T) {
			a := newFakeAWS()
			runner := newFakeRunner(a)
			bundleDir, pubKey := makeSignedGenpolicyBundle(t, t.TempDir(), bundleOpts{})
			m, err := New(
				testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), artifacts,
				WithGenpolicyBundleDir(bundleDir),
				WithGenpolicyPubKey(pubKey),
				WithRunner(runner),
				WithTimeouts(10*time.Second, 0, time.Second),
				WithClock(time.Now, noSleep),
				WithClients(a.clients()),
			)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Create(ctx); err != nil {
				t.Fatal(err)
			}
			if failure == "drain_hosts" {
				a.addManagedHost("i-hidden", false)
				clear(a.containerInstances)
				if hosts, err := m.Hosts(ctx); err != nil || len(hosts) != 0 {
					t.Fatalf("expected empty ECS hosts, got %v err=%v", hosts, err)
				}
			} else {
				if _, err := m.Prepare(ctx, "vault-stuck", testIssuerHex); err != nil {
					t.Fatal(err)
				}
				if _, err := m.Start(ctx, "vault-stuck"); err != nil {
					t.Fatal(err)
				}
				a.stopTaskError = apiErr("ServerException", "simulated stop failure")
			}

			err = m.Close(ctx)
			if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), failure) {
				t.Fatalf("expected ErrCleanup containing %q, got %v", failure, err)
			}
			if _, exists := a.stacks[m.StackName()]; !exists {
				t.Fatal("managed stack must remain preserved when tasks or physical hosts remain")
			}

			clear(a.ec2Instances)
			a.stopTaskError = nil
			if err := m.Close(ctx); err != nil {
				t.Fatalf("retry Close after clearing blocker failed: %v", err)
			}
			if len(a.stacks) != 0 {
				t.Fatal("expected stack deleted after retry Close")
			}
		})
	}
}

func TestCloseKeepsReservationENIsIfStackDeleteFails(t *testing.T) {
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
	if _, err := m.Prepare(ctx, "vault-z", testIssuerHex); err != nil {
		t.Fatal(err)
	}
	a.stackDeleteFails = true
	if err := m.Close(ctx); !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "delete_stack") {
		t.Fatalf("expected delete_stack ErrCleanup, got %v", err)
	}
	if len(a.enis) != 9 {
		t.Fatalf("expected 9 reservation ENIs preserved, got %d", len(a.enis))
	}
}

func TestCloseFailsLoudlyOnTaskDefinitionOrECRDeleteErrors(t *testing.T) {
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
	if _, err := m.Prepare(ctx, "vault-e", testIssuerHex); err != nil {
		t.Fatal(err)
	}
	a.deleteTaskDefFailures = []ecstypes.Failure{{Arn: aws.String("td"), Reason: aws.String("IN_USE")}}
	a.ecrBatchDeleteFailures = []ecrtypes.ImageFailure{{ImageId: &ecrtypes.ImageIdentifier{ImageDigest: aws.String("sha256:x")}, FailureCode: ecrtypes.ImageFailureCodeImageReferencedByManifestList}}

	err = m.Close(ctx)
	if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "task_definitions") || !strings.Contains(err.Error(), "ecr_empty") {
		t.Fatalf("expected ErrCleanup reporting task_definitions and ecr_empty, got %v", err)
	}
}

func TestManagedCleanupRefusesUnownedStack(t *testing.T) {
	ctx := context.Background()
	a := newFakeAWS()
	m, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, t.TempDir()),
		WithRunner(newFakeRunner(a)),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx); err != nil {
		t.Fatal(err)
	}
	a.stacks[m.StackName()].Tags = nil
	if err := m.Close(ctx); !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("expected ownership ErrCleanup, got %v", err)
	}
	if _, exists := a.stacks[m.StackName()]; !exists || len(a.enis) != 9 {
		t.Fatal("unowned stack and ENIs must remain untouched")
	}
}

func TestManagedPermissionsBoundariesForStackAndVaultRoles(t *testing.T) {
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

	infraRole := testRunID + "-ecs-infra-role"
	savedPB := a.roles[infraRole].PermissionsBoundary
	a.roles[infraRole].PermissionsBoundary = nil
	if err := m.Create(ctx); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "permissions boundary mismatch") {
		t.Fatalf("expected permissions boundary mismatch ErrValidation, got %v", err)
	}
	a.roles[infraRole].PermissionsBoundary = savedPB

	if _, err := m.Prepare(ctx, "vault-alpha", testIssuerHex); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, "vault-beta", testIssuerHex); err != nil {
		t.Fatal(err)
	}

	for _, vault := range []string{"vault-alpha", "vault-beta"} {
		roleName := fmt.Sprintf("%s-task-%s", testRunID, VaultSlug(vault))
		boundaryARN := fmt.Sprintf("arn:aws:iam::%s:policy/%s-boundary", testAccountID, roleName)
		if aws.ToString(a.roles[roleName].PermissionsBoundary.PermissionsBoundaryArn) != boundaryARN {
			t.Fatalf("role %s missing boundary %s", roleName, boundaryARN)
		}
		pol := a.policies[boundaryARN]
		wantTags := map[string]string{"RunId": testRunID, "Vault": vault, "Role": "reader-task-boundary"}
		if !reflect.DeepEqual(iamTagsToMap(pol.tags), wantTags) {
			t.Fatalf("unexpected boundary tags: %v", iamTagsToMap(pol.tags))
		}
		docStr := pol.versions[pol.defaultID].document
		if len(strings.Join(strings.Fields(docStr), "")) > IAMManagedPolicyMaxChars {
			t.Fatalf("boundary policy exceeded 6144 chars")
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(docStr), &doc); err != nil {
			t.Fatal(err)
		}
		other := "vault-beta"
		if vault == "vault-beta" {
			other = "vault-alpha"
		}
		if strings.Contains(docStr, other) {
			t.Fatalf("boundary policy for %s leaked %s", vault, other)
		}
		if !reflect.DeepEqual(doc, BuildVaultTaskPermissionsBoundary(testBucket, vault)) {
			t.Fatalf("unexpected boundary doc for %s", vault)
		}
	}

	alphaRole := fmt.Sprintf("%s-task-%s", testRunID, VaultSlug("vault-alpha"))
	alphaBoundaryARN := fmt.Sprintf("arn:aws:iam::%s:policy/%s-boundary", testAccountID, alphaRole)
	pol := a.policies[alphaBoundaryARN]
	pol.versions["v1"].document = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"*","Resource":"*"}]}`
	for i := 2; i <= 5; i++ {
		vid := fmt.Sprintf("v%d", i)
		pol.versions[vid] = &fakePolicyVersion{
			versionID: vid,
			document:  `{"Version":"2012-10-17","Statement":[]}`,
			isDefault: false,
			created:   time.Date(2026, 12, 16, 0, 0, i, 0, time.UTC),
		}
	}
	pol.nextVer = 6
	a.roles[alphaRole].PermissionsBoundary = nil

	if _, err := m.Prepare(ctx, "vault-alpha", testIssuerHex); err != nil {
		t.Fatalf("reconcile Prepare failed: %v", err)
	}
	if aws.ToString(a.roles[alphaRole].PermissionsBoundary.PermissionsBoundaryArn) != alphaBoundaryARN {
		t.Fatal("role permissions boundary not re-attached")
	}
	if _, exists := pol.versions["v2"]; exists {
		t.Fatal("expected oldest non-default version v2 to be deleted during 5-version rotation")
	}
	var reconciled map[string]any
	if err := json.Unmarshal([]byte(pol.versions[pol.defaultID].document), &reconciled); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reconciled, BuildVaultTaskPermissionsBoundary(testBucket, "vault-alpha")) {
		t.Fatal("boundary policy document was not reconciled")
	}

	foreignARN := fmt.Sprintf("arn:aws:iam::%s:policy/%s-task-foreign-boundary", testAccountID, testRunID)
	a.policies[foreignARN] = &fakePolicy{
		name:      testRunID + "-task-foreign-boundary",
		arn:       foreignARN,
		defaultID: "v1",
		tags: []iamtypes.Tag{
			{Key: aws.String("RunId"), Value: aws.String("rzm-ffffffffffff")},
			{Key: aws.String("Role"), Value: aws.String("reader-task-boundary")},
		},
		versions: map[string]*fakePolicyVersion{"v1": {versionID: "v1", document: `{"Version":"2012-10-17","Statement":[]}`, isDefault: true}},
		nextVer:  2,
	}
	unownedName := fmt.Sprintf("%s-task-%s-boundary", testRunID, VaultSlug("vault-gamma"))
	unownedARN := fmt.Sprintf("arn:aws:iam::%s:policy/%s", testAccountID, unownedName)
	a.policies[unownedARN] = &fakePolicy{
		name:      unownedName,
		arn:       unownedARN,
		defaultID: "v1",
		tags:      []iamtypes.Tag{{Key: aws.String("RunId"), Value: aws.String("rzm-ffffffffffff")}},
		versions:  map[string]*fakePolicyVersion{"v1": {versionID: "v1", document: `{"Version":"2012-10-17","Statement":[]}`, isDefault: true}},
		nextVer:   2,
	}
	if _, err := m.Prepare(ctx, "vault-gamma", testIssuerHex); !errors.Is(err, ErrManaged) || !strings.Contains(err.Error(), "outside this run") {
		t.Fatalf("expected outside-this-run error, got %v", err)
	}

	a.iamPageSize = 2
	if err := m.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if len(a.roles) != 0 {
		t.Fatalf("expected all roles deleted, got %v", a.roles)
	}
	if len(a.policies) != 2 || a.policies[foreignARN] == nil || a.policies[unownedARN] == nil {
		t.Fatalf("expected only foreign/unowned policies spared, got %v", a.policies)
	}
}

func TestTaskDefinitionCleanupUsesFullFamilyPaginatesReconcilesAndEnforcesOwnership(t *testing.T) {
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

	addTD := func(family string, rev int32, status ecstypes.TaskDefinitionStatus, tags []ecstypes.Tag) string {
		arn := fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s:%d", testRegion, testAccountID, family, rev)
		a.taskDefs[arn] = &fakeTaskDefRecord{
			td:     ecstypes.TaskDefinition{Family: aws.String(family), Revision: rev, TaskDefinitionArn: aws.String(arn), Status: status},
			tags:   tags,
			status: status,
		}
		return arn
	}

	ownedARNs := make(map[string]struct{})
	for _, suffix := range []string{"reader-v1", "reader-v2", "reserve"} {
		fam := testRunID + "-" + suffix
		for rev := int32(1); rev <= 4; rev++ {
			st := ecstypes.TaskDefinitionStatusActive
			if rev <= 2 {
				st = ecstypes.TaskDefinitionStatusInactive
			}
			arn := addTD(fam, rev, st, []ecstypes.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}})
			ownedARNs[arn] = struct{}{}
		}
	}

	confusableARN := addTD(testRunID+"extra", 1, ecstypes.TaskDefinitionStatusActive, []ecstypes.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}})
	foreignActive := addTD("prod-app", 1, ecstypes.TaskDefinitionStatusActive, []ecstypes.Tag{{Key: aws.String("Env"), Value: aws.String("prod")}})
	foreignInactive := addTD("prod-app", 2, ecstypes.TaskDefinitionStatusInactive, []ecstypes.Tag{{Key: aws.String("Env"), Value: aws.String("prod")}})
	foreignDIP := addTD("prod-app", 3, ecstypes.TaskDefinitionStatusDeleteInProgress, []ecstypes.Tag{{Key: aws.String("Env"), Value: aws.String("prod")}})
	untaggedARN := addTD(testRunID+"-untagged", 1, ecstypes.TaskDefinitionStatusActive, nil)
	otherRunARN := addTD(testRunID+"-other", 1, ecstypes.TaskDefinitionStatusInactive, []ecstypes.Tag{{Key: aws.String("RunId"), Value: aws.String("rzm-ffffffffffff")}})

	a.ecsPageSize = 2
	a.calls = nil
	if err := m.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	wantRemaining := map[string]struct{}{
		confusableARN: {}, foreignActive: {}, foreignInactive: {}, foreignDIP: {}, untaggedARN: {}, otherRunARN: {},
	}
	if len(a.taskDefs) != len(wantRemaining) {
		t.Fatalf("unexpected remaining taskDefs: %v", a.taskDefs)
	}
	for arn := range wantRemaining {
		if _, ok := a.taskDefs[arn]; !ok {
			t.Fatalf("non-owned task definition %s was deleted", arn)
		}
	}
	if a.taskDefs[untaggedARN].status != ecstypes.TaskDefinitionStatusActive || a.taskDefs[otherRunARN].status != ecstypes.TaskDefinitionStatusInactive {
		t.Fatal("non-owned task definition status was mutated")
	}

	allowedFamilies := map[string]bool{
		testRunID + "-reader-v1": true,
		testRunID + "-reader-v2": true,
		testRunID + "-reserve":   true,
		testRunID + "-untagged":  true,
		testRunID + "-other":     true,
	}
	ltdCount := 0
	var deregARNs []string
	var delBatchSizes []int
	deletedSet := make(map[string]struct{})
	for _, c := range a.calls {
		switch {
		case c.service == "ecs" && c.op == "ListTaskDefinitions":
			ltdCount++
			in := c.payload.(*ecs.ListTaskDefinitionsInput)
			if in.FamilyPrefix != nil {
				fp := aws.ToString(in.FamilyPrefix)
				if fp == testRunID || fp == testRunID+"-" || !allowedFamilies[fp] {
					t.Fatalf("passed partial or unexpected familyPrefix %q to ListTaskDefinitions", fp)
				}
			}
		case c.service == "ecs" && c.op == "ListTagsForResource":
			arn := aws.ToString(c.payload.(*ecs.ListTagsForResourceInput).ResourceArn)
			if arn == confusableARN || arn == foreignActive || arn == foreignInactive || arn == foreignDIP {
				t.Fatalf("queried tags for non-matching family %s", arn)
			}
		case c.service == "ecs" && c.op == "DeregisterTaskDefinition":
			deregARNs = append(deregARNs, aws.ToString(c.payload.(*ecs.DeregisterTaskDefinitionInput).TaskDefinition))
		case c.service == "ecs" && c.op == "DeleteTaskDefinitions":
			tds := c.payload.(*ecs.DeleteTaskDefinitionsInput).TaskDefinitions
			delBatchSizes = append(delBatchSizes, len(tds))
			for _, arn := range tds {
				deletedSet[arn] = struct{}{}
			}
		}
	}
	if ltdCount == 0 || len(deregARNs) != 6 || !reflect.DeepEqual(delBatchSizes, []int{10, 2}) || !reflect.DeepEqual(deletedSet, ownedARNs) {
		t.Fatalf("unexpected cleanup call counts: ltd=%d dereg=%d batches=%v", ltdCount, len(deregARNs), delBatchSizes)
	}
	ev := m.LastTaskDefinitionCleanup()
	if ev == nil || len(ev.Deregistered) != 6 || len(ev.DeleteRequested) != 12 || len(ev.DeleteInProgressRemaining) != 0 || len(ev.Failures) != 0 {
		t.Fatalf("unexpected cleanup evidence: %+v", ev)
	}
}

func TestTaskDefinitionCleanupDeleteInProgressAndPartialFailures(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bundleDir, pubKey := makeSignedGenpolicyBundle(t, tmp, bundleOpts{})

	t.Run("transient DELETE_IN_PROGRESS clears and retains evidence", func(t *testing.T) {
		a := newFakeAWS()
		now := time.Unix(1000, 0)
		m, err := New(
			testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, filepath.Join(tmp, "c1")),
			WithGenpolicyBundleDir(bundleDir),
			WithGenpolicyPubKey(pubKey),
			WithRunner(newFakeRunner(a)),
			WithClock(func() time.Time { return now }, func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }),
			WithTimeouts(30*time.Second, 30*time.Second, 5*time.Second),
			WithClients(a.clients()),
		)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Create(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Prepare(ctx, "vault-transient", testIssuerHex); err != nil {
			t.Fatal(err)
		}
		var tdARN string
		for arn := range a.taskDefs {
			tdARN = arn
		}
		a.taskDefDeleteInProgressPolls[tdARN] = 2

		if err := m.Close(ctx); err != nil {
			t.Fatalf("Close failed on transient DIP: %v", err)
		}
		ev := m.LastTaskDefinitionCleanup()
		if len(a.taskDefs) != 0 || ev == nil || len(ev.DeleteInProgressSeen) != 1 || ev.DeleteInProgressSeen[0] != tdARN || len(ev.DeleteInProgressRemaining) != 0 {
			t.Fatalf("unexpected transient DIP evidence: %+v", ev)
		}
	})

	t.Run("stuck DELETE_IN_PROGRESS omitted from family list fails loudly", func(t *testing.T) {
		a := newFakeAWS()
		now := time.Unix(1000, 0)
		m, err := New(
			testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, filepath.Join(tmp, "c2")),
			WithGenpolicyBundleDir(bundleDir),
			WithGenpolicyPubKey(pubKey),
			WithRunner(newFakeRunner(a)),
			WithClock(func() time.Time { return now }, func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }),
			WithTimeouts(10*time.Second, 10*time.Second, 5*time.Second),
			WithClients(a.clients()),
		)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Create(ctx); err != nil {
			t.Fatal(err)
		}
		stuckARN := fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s-stuck:1", testRegion, testAccountID, testRunID)
		a.taskDefs[stuckARN] = &fakeTaskDefRecord{
			td:     ecstypes.TaskDefinition{Family: aws.String(testRunID + "-stuck"), Revision: 1, TaskDefinitionArn: aws.String(stuckARN), Status: ecstypes.TaskDefinitionStatusDeleteInProgress},
			tags:   []ecstypes.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}},
			status: ecstypes.TaskDefinitionStatusDeleteInProgress,
		}
		a.taskDefDeleteInProgressPolls[stuckARN] = 99
		a.omitDIPOnlyFamiliesFromFamilyList = true

		err = m.Close(ctx)
		if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "DELETE_IN_PROGRESS") {
			t.Fatalf("expected DELETE_IN_PROGRESS ErrCleanup, got %v", err)
		}
		ev := m.LastTaskDefinitionCleanup()
		if ev == nil || !reflect.DeepEqual(ev.DeleteInProgressSeen, []string{stuckARN}) || !reflect.DeepEqual(ev.DeleteInProgressRemaining, []string{stuckARN}) {
			t.Fatalf("unexpected stuck DIP evidence: %+v", ev)
		}
	})

	t.Run("partial delete failure in batch 1 still deletes batch 2", func(t *testing.T) {
		a := newFakeAWS()
		m, err := New(
			testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, filepath.Join(tmp, "c3")),
			WithGenpolicyBundleDir(bundleDir),
			WithGenpolicyPubKey(pubKey),
			WithRunner(newFakeRunner(a)),
			WithClock(time.Now, noSleep),
			WithTimeouts(5*time.Second, 5*time.Second, time.Second),
			WithClients(a.clients()),
		)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Create(ctx); err != nil {
			t.Fatal(err)
		}
		failingARN := fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s-batch:1", testRegion, testAccountID, testRunID)
		for rev := int32(1); rev <= 12; rev++ {
			arn := fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s-batch:%d", testRegion, testAccountID, testRunID, rev)
			a.taskDefs[arn] = &fakeTaskDefRecord{
				td:     ecstypes.TaskDefinition{Family: aws.String(testRunID + "-batch"), Revision: rev, TaskDefinitionArn: aws.String(arn), Status: ecstypes.TaskDefinitionStatusInactive},
				tags:   []ecstypes.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}},
				status: ecstypes.TaskDefinitionStatusInactive,
			}
		}
		a.deleteTaskDefFailuresByARN[failingARN] = ecstypes.Failure{
			Arn:    aws.String(failingARN),
			Reason: aws.String("CLIENT"),
			Detail: aws.String("IN_USE"),
		}
		err = m.Close(ctx)
		if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "IN_USE") {
			t.Fatalf("expected IN_USE ErrCleanup, got %v", err)
		}
		if len(a.taskDefs) != 1 || a.taskDefs[failingARN] == nil {
			t.Fatalf("expected other 11 revisions deleted, remaining: %v", a.taskDefs)
		}
		ev := m.LastTaskDefinitionCleanup()
		wantFail := []TaskDefinitionFailure{{ARN: failingARN, Reason: "CLIENT", Detail: "IN_USE"}}
		if ev == nil || !reflect.DeepEqual(ev.Failures, wantFail) || !reflect.DeepEqual(ev.RemainingInactive, []string{failingARN}) {
			t.Fatalf("unexpected partial failure evidence: %+v", ev)
		}
	})
}

func TestGenpolicyEnvFallbackAmd64PlatformAndKeyCurveValidation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	p256Priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p256DER, err := x509.MarshalPKIXPublicKey(&p256Priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	p256PEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: p256DER})
	if _, _, err := VerifyGenpolicyBundle(tmp, p256PEM); !errors.Is(err, ErrGenpolicy) || !strings.Contains(err.Error(), "P-384") {
		t.Fatalf("expected P-384 ErrGenpolicy, got %v", err)
	}

	a := newFakeAWS()
	runner := newFakeRunner(a)
	t.Setenv("RZM_GENPOLICY_DIR", "")
	mMissing, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, filepath.Join(tmp, "a1")),
		WithRunner(runner),
		WithClock(time.Now, noSleep),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := mMissing.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := mMissing.Prepare(ctx, "vault-missing", testIssuerHex); !errors.Is(err, ErrGenpolicy) {
		t.Fatalf("expected missing bundle ErrGenpolicy, got %v", err)
	}

	amd64Bundle, amd64Pub := makeSignedGenpolicyBundle(t, filepath.Join(tmp, "amd64"), bundleOpts{eMachine: EMX86_64})
	t.Setenv("RZM_GENPOLICY_DIR", amd64Bundle)
	mAmd64, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, filepath.Join(tmp, "a2")),
		WithGenpolicyPubKey(amd64Pub),
		WithRunner(runner),
		WithClock(time.Now, noSleep),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mAmd64.Prepare(ctx, "vault-amd64", testIssuerHex); err != nil {
		t.Fatalf("amd64 Prepare via RZM_GENPOLICY_DIR failed: %v", err)
	}
	sawAmd64Run := false
	for _, spec := range runner.invocations {
		if containsArg(spec.Argv, "--task-definition") && containsArg(spec.Argv, "linux/amd64") {
			sawAmd64Run = true
		}
	}
	if !sawAmd64Run {
		t.Fatal("expected docker run with --platform linux/amd64 for x86_64 genpolicy binary")
	}
}
