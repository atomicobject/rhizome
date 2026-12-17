package direct

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func TestConstructorValidation(t *testing.T) {
	f := newOfflineFixture(t)
	cfg := aws.Config{Region: f.State.Region}
	net := f.State.network()

	if _, err := New(cfg, "bad-run", f.State.AccountID, f.State.Bucket, net, f.ArtifactsDir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad-run, got %v", err)
	}
	if _, err := New(cfg, "rzm-0123456789AB", f.State.AccountID, f.State.Bucket, net, f.ArtifactsDir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for uppercase run, got %v", err)
	}
	if _, err := New(cfg, f.State.Run, "not-account", f.State.Bucket, net, f.ArtifactsDir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad account, got %v", err)
	}
	if _, err := New(cfg, f.State.Run, f.State.AccountID, f.State.Bucket, map[string]string{"VpcId": net["VpcId"]}, f.ArtifactsDir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for missing network keys, got %v", err)
	}
	dupNet := map[string]string{
		"VpcId":         net["VpcId"],
		"HostSubnet":    net["HostSubnet"],
		"TaskSubnet":    net["HostSubnet"],
		"SecurityGroup": net["SecurityGroup"],
	}
	if _, err := New(cfg, f.State.Run, f.State.AccountID, f.State.Bucket, dupNet, f.ArtifactsDir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for duplicate subnets, got %v", err)
	}
	if _, err := New(aws.Config{Region: ""}, f.State.Run, f.State.AccountID, f.State.Bucket, net, f.ArtifactsDir); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty region, got %v", err)
	}
}

func TestPrepareBuildsZeroShellMeasuredEIFAndVaultSpecificPCR0(t *testing.T) {
	f := newOfflineFixture(t)
	d := f.makeDirect(t)
	ctx := context.Background()
	if err := d.Create(ctx); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	issuerA := strings.Repeat("ab", 32)
	issuerB := strings.Repeat("cd", 32)
	resA1, err := d.Prepare(ctx, "vault-a", issuerA)
	if err != nil {
		t.Fatalf("Prepare vault-a #1: %v", err)
	}
	resA2, err := d.Prepare(ctx, "vault-a", issuerA)
	if err != nil {
		t.Fatalf("Prepare vault-a #2: %v", err)
	}
	resB, err := d.Prepare(ctx, "vault-b", issuerA)
	if err != nil {
		t.Fatalf("Prepare vault-b: %v", err)
	}
	resOtherIssuer, err := d.Prepare(ctx, "vault-a", issuerB)
	if err != nil {
		t.Fatalf("Prepare vault-a issuerB: %v", err)
	}

	if len(resA1) != 1 || !regexp.MustCompile(`^[0-9a-f]{96}$`).MatchString(resA1["pcr0"]) {
		t.Fatalf("unexpected PCR0 result: %v", resA1)
	}
	if resA1["pcr0"] != resA2["pcr0"] {
		t.Fatalf("Prepare is not deterministic")
	}
	if resA1["pcr0"] == resB["pcr0"] || resA1["pcr0"] == resOtherIssuer["pcr0"] {
		t.Fatalf("PCR0 must bind both vault and issuer")
	}

	info, err := d.PreparedInfo("vault-b")
	if err != nil {
		t.Fatalf("PreparedInfo: %v", err)
	}
	eifBytes := f.State.Buckets[f.State.Bucket][info.EIFS3Key]
	parsed, err := eif.Parse(eifBytes)
	if err != nil {
		t.Fatalf("eif.Parse: %v", err)
	}
	if parsed.Measurements.PCR0 != resB["pcr0"] {
		t.Fatalf("parsed PCR0 mismatch")
	}
	if parsed.Flags != (eif.HdrArchARM64 | eif.SandboxBaseMatchedFlags) {
		t.Fatalf("unexpected EIF flags 0x%04x", parsed.Flags)
	}

	var ramdisks [][]byte
	for _, sec := range parsed.Sections {
		if sec.Type == eif.SectionRamdisk {
			ramdisks = append(ramdisks, sec.Payload)
		}
	}
	if len(ramdisks) != 1 {
		t.Fatalf("expected 1 ramdisk, got %d", len(ramdisks))
	}
	paths, err := eif.ParseCPIOGzPaths(ramdisks[0])
	if err != nil {
		t.Fatalf("ParseCPIOGzPaths: %v", err)
	}
	pathSet := map[string]bool{}
	for _, p := range paths {
		pathSet[p] = true
	}
	for _, req := range []string{"init", "cloudguest", "recipient", "etc/ssl/certs/ca-certificates.crt", "etc/rhizome-guest.json"} {
		if !pathSet[req] {
			t.Fatalf("missing required initramfs entry %q", req)
		}
	}
	for _, mod := range eif.RequiredGuestModules {
		if !pathSet["modules/"+mod.Name] {
			t.Fatalf("missing kernel module %q", mod.Name)
		}
	}
	for _, forbidden := range []string{"bin/sh", "bin/bash", "usr/bin/sh", "usr/bin/bash", "sh", "bash"} {
		if pathSet[forbidden] {
			t.Fatalf("forbidden shell %q in initramfs", forbidden)
		}
	}

	if _, err := d.Prepare(ctx, "../escape", issuerA); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad vault, got %v", err)
	}
	if _, err := d.Prepare(ctx, "vault-a", "ABCD"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for uppercase issuer, got %v", err)
	}
}

func TestCloudFormationStackIAMBoundaryTagsAndUserdata(t *testing.T) {
	f := newOfflineFixture(t)
	d := f.makeDirect(t)
	if err := d.Create(context.Background()); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	stackRec := f.State.Stacks[f.State.Run+"-direct"]
	if stackRec == nil {
		t.Fatalf("stack not created")
	}
	if !slices.Contains(stackRec.Capabilities, cfntypes.CapabilityCapabilityNamedIam) {
		t.Fatalf("missing CAPABILITY_NAMED_IAM")
	}
	hasRunTag := false
	for _, tag := range stackRec.Stack.Tags {
		if aws.ToString(tag.Key) == "RunId" && aws.ToString(tag.Value) == f.State.Run {
			hasRunTag = true
		}
	}
	if !hasRunTag {
		t.Fatalf("missing RunId stack tag")
	}

	var tpl map[string]any
	if err := json.Unmarshal([]byte(stackRec.TemplateBody), &tpl); err != nil {
		t.Fatal(err)
	}
	resources := tpl["Resources"].(map[string]any)
	role := resources["HostRole"].(map[string]any)["Properties"].(map[string]any)
	boundary := resources["HostPermissionsBoundary"].(map[string]any)["Properties"].(map[string]any)
	lt := resources["HostLaunchTemplate"].(map[string]any)["Properties"].(map[string]any)

	if pb := role["PermissionsBoundary"].(map[string]any); pb["Ref"] != "HostPermissionsBoundary" {
		t.Fatalf("missing PermissionsBoundary ref")
	}
	for _, docAny := range []any{
		boundary["PolicyDocument"],
		role["Policies"].([]any)[0].(map[string]any)["PolicyDocument"],
	} {
		doc := docAny.(map[string]any)
		for _, stAny := range doc["Statement"].([]any) {
			st := stAny.(map[string]any)
			actions, ok := st["Action"].([]any)
			if !ok {
				actions = []any{st["Action"]}
			}
			for _, aAny := range actions {
				a := aAny.(string)
				if strings.HasPrefix(a, "kms:") || strings.HasPrefix(a, "verifiedpermissions:") || strings.HasPrefix(a, "cognito-idp:") || a == "s3:DeleteObject" || a == "s3:*" {
					t.Fatalf("forbidden IAM action %q in host policy", a)
				}
			}
		}
	}

	ltData := lt["LaunchTemplateData"].(map[string]any)
	if enc := ltData["EnclaveOptions"].(map[string]any); enc["Enabled"] != true {
		t.Fatalf("EnclaveOptions must be enabled")
	}
	if net0 := ltData["NetworkInterfaces"].([]any)[0].(map[string]any); net0["AssociatePublicIpAddress"] != false {
		t.Fatalf("AssociatePublicIpAddress must be false")
	}
	if meta := ltData["MetadataOptions"].(map[string]any); meta["HttpTokens"] != "required" || int(meta["HttpPutResponseHopLimit"].(float64)) != 1 {
		t.Fatalf("unexpected MetadataOptions: %v", meta)
	}
	if ebs := ltData["BlockDeviceMappings"].([]any)[0].(map[string]any)["Ebs"].(map[string]any); ebs["Encrypted"] != true {
		t.Fatalf("EBS root volume must be encrypted")
	}

	userdataBytes, err := base64.StdEncoding.DecodeString(ltData["UserData"].(string))
	if err != nil {
		t.Fatalf("decode UserData: %v", err)
	}
	userdata := string(userdataBytes)
	for _, want := range []string{
		`MEMPOOL_SPEC="6144M@0"`,
		`nitro_enclaves.mempool=${MEMPOOL_SPEC}`,
		`grubby --update-kernel=ALL`,
		`rhizome-direct-ready.service`,
		HostAgentRemotePath,
		`"$HOST_AGENT_BIN" fetch`,
	} {
		if !strings.Contains(userdata, want) {
			t.Fatalf("userdata missing %q", want)
		}
	}
	for _, forbidden := range []string{"__RUN_ID__", "python3", "aws s3api", "host_agent.py"} {
		if strings.Contains(userdata, forbidden) {
			t.Fatalf("userdata must not contain %q", forbidden)
		}
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(userdata)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n failed on rendered userdata: %v\n%s", err, out)
	}

	if _, ok := f.State.Buckets[f.State.Bucket]["direct/"+f.State.Run+"/bootstrap/hostagent"]; !ok {
		t.Fatalf("expected Go hostagent uploaded to S3 bootstrap prefix")
	}
	if _, ok := f.State.Buckets[f.State.Bucket]["direct/"+f.State.Run+"/bootstrap/host_agent.py"]; ok {
		t.Fatalf("must not upload Python host_agent.py")
	}
}

func TestUserdataSigV4MatchesAWSSDK(t *testing.T) {
	ts := time.Date(2026, 12, 17, 13, 30, 0, 0, time.UTC)
	amzDate := ts.Format("20060102T150405Z")
	bucket := "rhizome-test-bucket"
	region := "us-east-1"
	uri := "/direct/rzm-0123456789ab/bootstrap/hostagent"
	host := bucket + ".s3." + region + ".amazonaws.com"
	creds := aws.Credentials{
		AccessKeyID:     "ASIATESTKEY123456789",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		SessionToken:    "IQoJb3JpZ2luX2Vj/+/==token",
	}
	payloadHash := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

	req, err := http.NewRequest(http.MethodGet, "https://"+host+uri, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-amz-content-sha256", payloadHash)
	signer := v4.NewSigner()
	if err := signer.SignHTTP(context.Background(), creds, req, payloadHash, "s3", region, ts); err != nil {
		t.Fatalf("aws-sdk SignHTTP failed: %v", err)
	}
	wantAuth := req.Header.Get("Authorization")

	startIdx := strings.Index(hostUserdataGoTemplate, "json_field()")
	endIdx := strings.Index(hostUserdataGoTemplate, "fetch_hostagent_sigv4()")
	if startIdx < 0 || endIdx <= startIdx {
		t.Fatalf("failed to locate helper functions in host_userdata_go.sh")
	}
	helperBlock := hostUserdataGoTemplate[startIdx:endIdx]

	imdsJSON := "{\n  \"Code\" : \"Success\",\n  \"AccessKeyId\" : \"" + creds.AccessKeyID + "\",\n  \"SecretAccessKey\" : \"" + creds.SecretAccessKey + "\",\n  \"Token\" : \"" + creds.SessionToken + "\"\n}"
	script := "set -euo pipefail\n" + helperBlock + `
ak="$(json_field "$IMDS_JSON" "AccessKeyId")"
sk="$(json_field "$IMDS_JSON" "SecretAccessKey")"
st="$(json_field "$IMDS_JSON" "Token")"
build_sigv4_auth_header "$HOST" "$CANONICAL_URI" "$REGION" "$AMZ_DATE" "$ak" "$sk" "$st" "$PAYLOAD_HASH"
`
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(),
		"IMDS_JSON="+imdsJSON,
		"CANONICAL_URI="+uri,
		"HOST="+host,
		"PAYLOAD_HASH="+payloadHash,
		"AMZ_DATE="+amzDate,
		"REGION="+region,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash SigV4 from host_userdata_go.sh failed: %v\n%s", err, out)
	}
	if string(out) != wantAuth {
		t.Fatalf("bash SigV4 mismatch:\ngot:  %s\nwant: %s", string(out), wantAuth)
	}
}

func TestHostReadyTimeoutTerminatesHost(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	f.State.HostReadyPayload = map[string]any{"pending": true}
	d := f.makeDirect(t, WithTimeouts(30*time.Millisecond, 5*time.Second, 5*time.Second, 5*time.Second), WithPollInterval(5*time.Millisecond))
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Floor(ctx, 1); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout ErrPreflight, got %v", err)
	}
	if hosts, err := d.Hosts(ctx); err != nil || len(hosts) != 0 {
		t.Fatalf("expected timed-out host terminated, got %v %v", hosts, err)
	}
}

func TestPreflightRejectsMissingPrerequisitesWithoutFallback(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State

	st.AccountID = "999988887777"
	dWrongAcct := f.makeDirect(t)
	st.AccountID = "111122223333"
	if err := dWrongAcct.Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("expected account mismatch ErrPreflight, got %v", err)
	}

	origARN := st.CallerARN
	st.CallerARN = "arn:aws:iam::111122223333:root"
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "root") {
		t.Fatalf("expected root ErrPreflight, got %v", err)
	}
	st.CallerARN = origARN

	sub := st.Subnets[st.HostSubnet]
	sub.CidrBlock = aws.String("10.99.0.0/24")
	st.Subnets[st.HostSubnet] = sub
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "/28") {
		t.Fatalf("expected /28 ErrPreflight, got %v", err)
	}
	sub.CidrBlock = aws.String("10.99.0.0/28")

	sub.AvailableIpAddressCount = aws.Int32(11)
	st.Subnets[st.HostSubnet] = sub
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "expected exactly 2 free IPs") {
		t.Fatalf("expected free IP ErrPreflight, got %v", err)
	}
	sub.AvailableIpAddressCount = aws.Int32(2)

	sub.Ipv6CidrBlockAssociationSet = []ec2types.SubnetIpv6CidrBlockAssociation{
		{Ipv6CidrBlock: aws.String("2001:db8::/64"), Ipv6CidrBlockState: &ec2types.SubnetCidrBlockState{State: ec2types.SubnetCidrBlockStateCodeAssociated}},
	}
	st.Subnets[st.HostSubnet] = sub
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "IPv4-only") {
		t.Fatalf("expected IPv4-only ErrPreflight, got %v", err)
	}
	sub.Ipv6CidrBlockAssociationSet = nil
	st.Subnets[st.HostSubnet] = sub

	origRoutes := st.RouteTables[0].Routes
	st.RouteTables[0].Routes = []ec2types.Route{
		{DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: aws.String("igw-12345"), State: ec2types.RouteStateActive},
	}
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "Internet Gateway") {
		t.Fatalf("expected IGW ErrPreflight, got %v", err)
	}
	st.RouteTables[0].Routes = []ec2types.Route{
		{DestinationCidrBlock: aws.String("10.99.0.0/16"), GatewayId: aws.String("local"), State: ec2types.RouteStateActive},
	}
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "NAT gateway") {
		t.Fatalf("expected NAT ErrPreflight, got %v", err)
	}
	st.RouteTables[0].Routes = origRoutes

	sg := st.SecurityGroups[st.SecurityGroup]
	sg.IpPermissions = []ec2types.IpPermission{
		{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}}},
	}
	st.SecurityGroups[st.SecurityGroup] = sg
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "0.0.0.0/0") {
		t.Fatalf("expected SG ingress ErrPreflight, got %v", err)
	}
	sg.IpPermissions = nil
	st.SecurityGroups[st.SecurityGroup] = sg

	origParam := st.SSMParameters[eif.AL2023AMISSMParameter]
	delete(st.SSMParameters, eif.AL2023AMISSMParameter)
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "al2023-ami-kernel-6.18-arm64") {
		t.Fatalf("expected missing AMI param ErrPreflight, got %v", err)
	}
	st.SSMParameters[eif.AL2023AMISSMParameter] = origParam

	img := st.Images["ami-0al2023k618arm64"]
	img.Architecture = ec2types.ArchitectureValuesX8664
	st.Images["ami-0al2023k618arm64"] = img
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "arm64") {
		t.Fatalf("expected arm64 AMI ErrPreflight, got %v", err)
	}
	img.Architecture = ec2types.ArchitectureValuesArm64
	st.Images["ami-0al2023k618arm64"] = img

	m6g := st.InstanceTypes["m6g.large"]
	c6g := st.InstanceTypes["c6g.large"]
	m6g.NitroEnclavesSupport = ec2types.NitroEnclavesSupportUnsupported
	c6g.NitroEnclavesSupport = ec2types.NitroEnclavesSupportUnsupported
	st.InstanceTypes["m6g.large"] = m6g
	st.InstanceTypes["c6g.large"] = c6g
	if err := f.makeDirect(t).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "no compatible ARM64 Nitro Sandbox instance type") {
		t.Fatalf("expected unsupported instance type ErrPreflight, got %v", err)
	}
	c6g.NitroEnclavesSupport = ec2types.NitroEnclavesSupportSupported
	st.InstanceTypes["c6g.large"] = c6g

	dC6g := f.makeDirect(t)
	if err := dC6g.Create(ctx); err != nil {
		t.Fatalf("Create with c6g.large failed: %v", err)
	}
	rep := dC6g.PreflightReport()
	if rep == nil || rep.InstanceType != "c6g.large" || rep.MempoolSpec != "2560M@0" {
		t.Fatalf("unexpected c6g preflight report: %+v", rep)
	}
	if err := dC6g.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestArtifactAndKernelValidationRejectsBadInputs(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()

	badDir := filepath.Join(f.TmpDir, "bad_artifacts")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cloudguest", "recipient", "ca-certificates.crt"} {
		b, _ := os.ReadFile(filepath.Join(f.ArtifactsDir, name))
		_ = os.WriteFile(filepath.Join(badDir, name), b, 0o755)
	}
	_ = os.WriteFile(filepath.Join(badDir, "relay"), makeStaticARM64ELF([]byte("x"), 183, true), 0o755)

	ka := f.KernelAssets
	dBad, _ := New(
		aws.Config{Region: f.State.Region}, f.State.Run, f.State.AccountID, f.State.Bucket, f.State.network(), badDir,
		WithStateDir(filepath.Join(f.TmpDir, "state")),
		WithKernelAssets(&ka),
		WithFirecrackerTarball(f.FCTgz, f.FCSHA),
		WithGuestInitBin(f.GuestInit),
		WithHostAgentBin(f.HostAgent),
		WithClients(&fakeSTS{f.State}, &fakeS3{f.State}, &fakeEC2{f.State}, &fakeSSM{f.State}, &fakeCFN{f.State}),
	)
	if err := dBad.Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "statically linked") {
		t.Fatalf("expected statically linked ErrPreflight, got %v", err)
	}

	_ = os.WriteFile(filepath.Join(badDir, "relay"), makeStaticARM64ELF([]byte("x"), 62, false), 0o755)
	if err := dBad.Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "Linux ARM64") {
		t.Fatalf("expected Linux ARM64 ErrPreflight, got %v", err)
	}

	noDMBMods := map[string]string{}
	for k, v := range f.KernelAssets.Modules {
		noDMBMods[k] = v
	}
	badVP := filepath.Join(f.TmpDir, "virtio_pci_nodmb.ko")
	_ = os.WriteFile(badVP, makeARM64KO("virtio_pci.ko", false), 0o644)
	noDMBMods["virtio_pci.ko"] = badVP
	badKernel := eif.GuestKernelAssets{KernelPath: f.KernelAssets.KernelPath, Modules: noDMBMods}
	if err := f.makeDirect(t, WithKernelAssets(&badKernel)).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "Device Memory Buffer") {
		t.Fatalf("expected DMB ErrPreflight, got %v", err)
	}

	badFC := filepath.Join(f.TmpDir, "tampered-fc.tgz")
	_ = os.WriteFile(badFC, []byte("tampered"), 0o644)
	if err := f.makeDirect(t, WithFirecrackerTarball(badFC, f.FCSHA)).Create(ctx); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected Firecracker SHA-256 ErrPreflight, got %v", err)
	}
}

func TestHostLaunchWaitsForInstanceVisibilityWithoutRelaunch(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}

	var observed [][]string
	f.State.DescribeInstancesHook = func(in *ec2.DescribeInstancesInput) error {
		if len(in.InstanceIds) > 0 {
			observed = append(observed, append([]string(nil), in.InstanceIds...))
			if len(observed) <= 2 {
				return makeAPIError("InvalidInstanceID.NotFound", "not visible yet", 400)
			}
		}
		return nil
	}
	if err := d.Floor(ctx, 1); err != nil {
		t.Fatalf("Floor(1) failed: %v", err)
	}
	if len(f.State.Instances) != 1 {
		t.Fatalf("expected exactly 1 launched instance, got %d", len(f.State.Instances))
	}
	if len(observed) < 3 {
		t.Fatalf("expected >= 3 DescribeInstances polls, got %d", len(observed))
	}
	if err := d.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestHostRuntimePreflightFailureTerminatesHostAndNeverFallsBack(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State

	st.HostReadyPayload = map[string]any{
		"ok":                       false,
		"error":                    "NE_GET_SUPPORTED_FLAGS ioctl failed: ENOTTY",
		"supported_flags":          0,
		"cpu_overcommit_supported": false,
		"mempool_total_bytes":      0,
	}
	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Floor(ctx, 1); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "ENOTTY") {
		t.Fatalf("expected ENOTTY ErrPreflight, got %v", err)
	}
	if hosts, err := d.Hosts(ctx); err != nil || len(hosts) != 0 {
		t.Fatalf("expected failed host terminated, got %v %v", hosts, err)
	}

	st.HostReadyPayload = map[string]any{
		"ok":                       true,
		"error":                    nil,
		"supported_flags":          int(eif.SandboxBaseMatchedFlags),
		"cpu_overcommit_supported": false,
		"mempool_total_bytes":      6144 * 1024 * 1024,
		"cpu_pool_total":           1,
		"pcie_slots":               4,
	}
	dOC := f.makeDirect(t, WithCPUOvercommit(true))
	if err := dOC.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := dOC.Floor(ctx, 1); !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "NE_ENCLAVE_CPU_OVERCOMMIT_MODE") {
		t.Fatalf("expected overcommit ErrPreflight, got %v", err)
	}
	if hosts, err := dOC.Hosts(ctx); err != nil || len(hosts) != 0 {
		t.Fatalf("expected overcommit-rejected host terminated, got %v %v", hosts, err)
	}

	st.HostReadyPayload = map[string]any{
		"ok":                       true,
		"error":                    nil,
		"supported_flags":          int(eif.SandboxOvercommitMatchedFlags),
		"cpu_overcommit_supported": true,
		"mempool_total_bytes":      6144 * 1024 * 1024,
		"cpu_pool_total":           1,
		"pcie_slots":               4,
		"reboot_to_preflight_ms":   1234,
	}
	var emitted []string
	dOC2 := f.makeDirect(t, WithCPUOvercommit(true), WithEmit(func(ev string, fields map[string]any) {
		emitted = append(emitted, ev)
	}))
	if err := dOC2.Create(ctx); err != nil {
		t.Fatal(err)
	}
	issuer := strings.Repeat("22", 32)
	p1, err := dOC2.Prepare(ctx, "vault-oc-1", issuer)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := dOC2.Prepare(ctx, "vault-oc-2", issuer)
	if err != nil {
		t.Fatal(err)
	}
	info1, _ := dOC2.PreparedInfo("vault-oc-1")
	if info1.MatchedFlags != eif.SandboxOvercommitMatchedFlags || p1["pcr0"] == p2["pcr0"] {
		t.Fatalf("unexpected overcommit prepare results")
	}
	h1, err := dOC2.Start(ctx, "vault-oc-1")
	if err != nil {
		t.Fatal(err)
	}
	h2, err := dOC2.Start(ctx, "vault-oc-2")
	if err != nil {
		t.Fatal(err)
	}
	if hosts, _ := dOC2.Hosts(ctx); len(hosts) != 1 {
		t.Fatalf("expected 2 overcommit sandboxes packed on 1 host, got %v", hosts)
	}
	ok1, _ := dOC2.Healthy(ctx, h1)
	ok2, _ := dOC2.Healthy(ctx, h2)
	if !ok1 || !ok2 {
		t.Fatalf("expected both sandboxes healthy")
	}
	if !slices.Contains(emitted, "host_report") {
		t.Fatalf("expected host_report emitted")
	}
	if err := dOC2.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFullLifecycleBurstDrainZeroFloorHostLossAndClose(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State
	st.Buckets[st.Bucket]["objects/vault-a/rev1.enc"] = []byte("sealed-snapshot")
	st.Buckets[st.Bucket]["mail/vault-a/in/0001.json"] = []byte("encrypted-req")

	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if hosts, _ := d.Hosts(ctx); len(hosts) != 0 {
		t.Fatalf("expected 0 initial hosts, got %v", hosts)
	}

	issuer := strings.Repeat("11", 32)
	pA, _ := d.Prepare(ctx, "vault-a", issuer)
	pB, _ := d.Prepare(ctx, "vault-b", issuer)
	pC, _ := d.Prepare(ctx, "vault-c", issuer)
	if pA["pcr0"] == pB["pcr0"] || pB["pcr0"] == pC["pcr0"] || pA["pcr0"] == pC["pcr0"] {
		t.Fatalf("expected 3 distinct vault PCR0s")
	}

	if err := d.Floor(ctx, 1); err != nil {
		t.Fatal(err)
	}
	hostsFloor, _ := d.Hosts(ctx)
	if len(hostsFloor) != 1 {
		t.Fatalf("expected 1 host after Floor(1), got %v", hostsFloor)
	}

	h1, err := d.Start(ctx, "vault-a")
	if err != nil || !strings.HasPrefix(h1, st.Run+"-") {
		t.Fatalf("Start vault-a failed: %q %v", h1, err)
	}
	if hostsNow, _ := d.Hosts(ctx); !slices.Equal(hostsNow, hostsFloor) {
		t.Fatalf("expected vault-a on existing floor host")
	}
	if ok, _ := d.Healthy(ctx, h1); !ok {
		t.Fatalf("expected h1 healthy")
	}

	h2, err := d.Start(ctx, "vault-b")
	if err != nil {
		t.Fatalf("Start vault-b burst failed: %v", err)
	}
	if hostsBurst, _ := d.Hosts(ctx); len(hostsBurst) != 2 {
		t.Fatalf("expected 2 hosts at burst, got %v", hostsBurst)
	}

	if _, err := d.Start(ctx, "vault-c"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrCapacity on 3rd host, got %v", err)
	}

	st.UnhealthyHandles[h2] = true
	if ok, _ := d.Healthy(ctx, h2); ok {
		t.Fatalf("expected h2 unhealthy")
	}
	delete(st.UnhealthyHandles, h2)
	if ok, _ := d.Healthy(ctx, h2); !ok {
		t.Fatalf("expected h2 healthy again")
	}

	if err := d.Stop(ctx, h2); err != nil {
		t.Fatal(err)
	}
	if ok, _ := d.Healthy(ctx, h2); ok {
		t.Fatalf("expected stopped h2 unhealthy")
	}
	if hostsAfterStop, _ := d.Hosts(ctx); len(hostsAfterStop) != 1 {
		t.Fatalf("expected drain to floor 1, got %v", hostsAfterStop)
	}

	if err := d.Floor(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if hostsBusy, _ := d.Hosts(ctx); len(hostsBusy) != 1 {
		t.Fatalf("busy host must not be terminated on Floor(0)")
	}
	if err := d.Stop(ctx, h1); err != nil {
		t.Fatal(err)
	}
	if hostsZero, _ := d.Hosts(ctx); len(hostsZero) != 0 {
		t.Fatalf("expected 0 hosts after stopping last sandbox at Floor(0), got %v", hostsZero)
	}

	h3, err := d.Start(ctx, "vault-a")
	if err != nil {
		t.Fatal(err)
	}
	hosts3, _ := d.Hosts(ctx)
	lostHost := hosts3[0]
	if err := d.Lose(ctx, h3); err != nil {
		t.Fatalf("Lose failed: %v", err)
	}
	if ok, _ := d.Healthy(ctx, h3); ok {
		t.Fatalf("expected lost handle unhealthy")
	}
	if hostsAfterLoss, _ := d.Hosts(ctx); len(hostsAfterLoss) != 0 {
		t.Fatalf("expected lost host terminated, got %v", hostsAfterLoss)
	}

	h4, err := d.Start(ctx, "vault-a")
	if err != nil {
		t.Fatal(err)
	}
	hosts4, _ := d.Hosts(ctx)
	if len(hosts4) != 1 || hosts4[0] == lostHost {
		t.Fatalf("expected replacement host != %s, got %v", lostHost, hosts4)
	}
	if ok, _ := d.Healthy(ctx, h4); !ok {
		t.Fatalf("expected replacement h4 healthy")
	}

	if err := d.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if hostsClosed, _ := d.Hosts(ctx); len(hostsClosed) != 0 {
		t.Fatalf("expected 0 hosts after Close")
	}
	if _, exists := st.Stacks[st.Run+"-direct"]; exists {
		t.Fatalf("stack not deleted")
	}
	if _, err := os.Stat(d.LedgerPath()); !os.IsNotExist(err) {
		t.Fatalf("ledger file should be removed after Close")
	}
	if len(st.Buckets[st.Bucket]) != 2 || st.Buckets[st.Bucket]["objects/vault-a/rev1.enc"] == nil || st.Buckets[st.Bucket]["mail/vault-a/in/0001.json"] == nil {
		t.Fatalf("Close must preserve objects/* and mail/* keys, got %v", st.Buckets[st.Bucket])
	}
	if err := d.Close(ctx); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
}

func TestClientTokenPersistedBeforeDispatchAndLostResponseReconciliation(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State
	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}

	var observed int
	st.RunInstancesHook = func(_ *fakeAWSState, in *ec2.RunInstancesInput) (string, error) {
		raw, err := os.ReadFile(d.LedgerPath())
		if err != nil {
			t.Fatalf("ledger must exist before RunInstances: %v", err)
		}
		info, _ := os.Stat(d.LedgerPath())
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("ledger must have private 0600 mode, got %o", info.Mode().Perm())
		}
		var disk Ledger
		if err := json.Unmarshal(raw, &disk); err != nil {
			t.Fatal(err)
		}
		tok := aws.ToString(in.ClientToken)
		rec, ok := disk.Launches[tok]
		if !ok || rec.Status != "dispatched" || rec.AvailabilityZone != aws.ToString(in.Placement.AvailabilityZone) {
			t.Fatalf("launch token not persisted before dispatch: %+v", rec)
		}
		observed++
		return "create_then_fail", nil
	}
	if err := d.Floor(ctx, 1); !errors.Is(err, ErrDirect) || !strings.Contains(err.Error(), "response lost") {
		t.Fatalf("expected response lost ErrDirect, got %v", err)
	}
	if observed != 1 {
		t.Fatalf("expected 1 persisted pre-dispatch observation")
	}

	st.RunInstancesHook = nil
	dRestarted := f.makeDirect(t)
	reconciledHosts, err := dRestarted.Hosts(ctx)
	if err != nil || len(reconciledHosts) != 1 {
		t.Fatalf("expected reconciled host on restart, got %v %v", reconciledHosts, err)
	}
	if err := dRestarted.Floor(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if hostsNow, _ := dRestarted.Hosts(ctx); !slices.Equal(hostsNow, reconciledHosts) {
		t.Fatalf("Floor(1) must not relaunch already reconciled host")
	}

	var seenTokens [][2]string
	attempts := 0
	st.RunInstancesHook = func(_ *fakeAWSState, in *ec2.RunInstancesInput) (string, error) {
		seenTokens = append(seenTokens, [2]string{aws.ToString(in.ClientToken), aws.ToString(in.Placement.AvailabilityZone)})
		attempts++
		if attempts == 1 {
			return "fail_without_create", nil
		}
		return "", nil
	}
	if err := dRestarted.Floor(ctx, 2); !errors.Is(err, ErrDirect) {
		t.Fatalf("expected error on lost response, got %v", err)
	}
	if err := dRestarted.Floor(ctx, 2); err != nil {
		t.Fatalf("retry Floor(2) failed: %v", err)
	}
	if len(seenTokens) != 2 || seenTokens[0] != seenTokens[1] {
		t.Fatalf("expected identical ClientToken+AZ on retry, saw %v", seenTokens)
	}
	if hosts2, _ := dRestarted.Hosts(ctx); len(hosts2) != 2 {
		t.Fatalf("expected 2 hosts after retry, got %v", hosts2)
	}
}

func TestCapNeverRelaxedForShuttingDownHostAndUnexpectedCountHalts(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State
	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Floor(ctx, 2); err != nil {
		t.Fatal(err)
	}
	hIDs, _ := d.Hosts(ctx)
	if len(hIDs) != 2 {
		t.Fatalf("expected 2 hosts")
	}

	st.Instances[hIDs[0]].State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameShuttingDown}
	if hostsNow, _ := d.Hosts(ctx); !slices.Equal(hostsNow, []string{hIDs[1]}) {
		t.Fatalf("unexpected active hosts: %v", hostsNow)
	}
	if err := d.Floor(ctx, 2); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrCapacity while host is shutting-down, got %v", err)
	}

	st.Instances["i-99999999999999999"] = &ec2types.Instance{
		InstanceId:   aws.String("i-99999999999999999"),
		ClientToken:  aws.String("external-token"),
		ImageId:      aws.String("ami-0al2023k618arm64"),
		InstanceType: ec2types.InstanceType("m6g.large"),
		SubnetId:     aws.String(st.HostSubnet),
		Placement:    &ec2types.Placement{AvailabilityZone: aws.String(st.AZ)},
		State:        &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String("Name"), Value: aws.String(st.Run + "-direct-host")},
			{Key: aws.String("RunId"), Value: aws.String(st.Run)},
			{Key: aws.String("RhizomeComponent"), Value: aws.String("direct-host")},
		},
	}
	if _, err := d.Hosts(ctx); !errors.Is(err, ErrCapacity) || !strings.Contains(err.Error(), "unexpected owned direct host count") {
		t.Fatalf("expected ErrCapacity on >MaxHosts, got %v", err)
	}
}

func TestCloseFailureReportsResidueAndRefusesUnownedStack(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State
	d := f.makeDirect(t)
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Floor(ctx, 1); err != nil {
		t.Fatal(err)
	}

	targetKey := "direct/" + st.Run + "/bootstrap/manifest.json"
	st.DeleteObjErrorKeys[targetKey] = true
	st.FailDeleteStack = true

	err := d.Close(ctx)
	if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), targetKey) || !strings.Contains(err.Error(), st.Run+"-direct") {
		t.Fatalf("expected ErrCleanup with residual details, got %v", err)
	}
	if _, statErr := os.Stat(d.LedgerPath()); statErr != nil {
		t.Fatalf("ledger must stay on disk when Close fails")
	}

	delete(st.DeleteObjErrorKeys, targetKey)
	st.FailDeleteStack = false
	if err := d.Close(ctx); err != nil {
		t.Fatalf("retry Close failed: %v", err)
	}

	d2 := f.makeDirect(t)
	if err := d2.Create(ctx); err != nil {
		t.Fatal(err)
	}
	st.Stacks[d2.StackName()].Stack.Tags = nil
	if err := d2.Close(ctx); !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("expected ownership refusal, got %v", err)
	}
	if _, exists := st.Stacks[d2.StackName()]; !exists {
		t.Fatalf("unowned stack must not be deleted")
	}
}

func TestPreparePoolAndStartPooledVaultFreeAndPacking(t *testing.T) {
	f := newOfflineFixture(t)
	ctx := context.Background()
	st := f.State
	st.HostReadyPayload = map[string]any{
		"ok":                       true,
		"error":                    nil,
		"kernel":                   eif.AL2023KernelVersion,
		"mempool_arg_present":      true,
		"mempool_total_bytes":      6144 * 1024 * 1024,
		"mempool_free_bytes":       6144 * 1024 * 1024,
		"cpu_pool_total":           1,
		"cpu_pool_free":            1,
		"pcie_slots":               4,
		"pcie_slots_total":         16,
		"pcie_slots_in_use":        0,
		"supported_flags":          int(eif.SandboxOvercommitMatchedFlags),
		"cpu_overcommit_supported": true,
		"firecracker_version":      "Firecracker v1.18.0",
	}

	d := f.makeDirect(t, WithCPUOvercommit(true))
	if err := d.Create(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := d.StartPooled(ctx, ""); !errors.Is(err, ErrDirect) || !strings.Contains(err.Error(), "PreparePool") {
		t.Fatalf("expected PreparePool guard error, got %v", err)
	}
	if _, err := d.PreparePool(ctx, "abcd"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for short pooled issuer, got %v", err)
	}

	issuer := strings.Repeat("ab", 32)
	p1, err := d.PreparePool(ctx, issuer)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := d.PreparePool(ctx, issuer)
	if err != nil {
		t.Fatal(err)
	}
	if p1["pcr0"] != p2["pcr0"] || !regexp.MustCompile(`^[0-9a-f]{96}$`).MatchString(p1["pcr0"]) {
		t.Fatalf("unexpected pooled PCR0: %v %v", p1, p2)
	}

	v1, err := d.Prepare(ctx, "vault-a", issuer)
	if err != nil {
		t.Fatal(err)
	}
	if p1["pcr0"] == v1["pcr0"] {
		t.Fatalf("pooled PCR0 must differ from v1 vault PCR0")
	}

	poolInfo, err := d.PreparedPoolInfo()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := eif.Parse(st.Buckets[st.Bucket][poolInfo.EIFS3Key])
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Measurements.PCR0 != p1["pcr0"] {
		t.Fatalf("parsed pooled PCR0 mismatch")
	}

	if err := d.Floor(ctx, 2); err != nil {
		t.Fatal(err)
	}
	hIDs, _ := d.Hosts(ctx)
	if len(hIDs) != 2 {
		t.Fatalf("expected 2 hosts")
	}

	sb1, err := d.StartPooled(ctx, hIDs[1])
	if err != nil {
		t.Fatal(err)
	}
	sb2, err := d.StartPooled(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	sb3, err := d.StartPooled(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	sb4, err := d.StartPooled(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{sb1, sb2, sb3, sb4} {
		rec, err := d.SandboxInfo(h)
		if err != nil || !rec.Pooled || rec.Vault != "" || rec.HostID != hIDs[1] {
			t.Fatalf("expected pooled sandbox packed on %s, got %+v %v", hIDs[1], rec, err)
		}
		if ok, _ := d.Healthy(ctx, h); !ok {
			t.Fatalf("expected pooled sandbox %s healthy", h)
		}
	}

	for _, entry := range st.SSMHistory {
		if strings.Contains(entry[1], "start-pooled") {
			if strings.Contains(entry[1], "--vault") || strings.Contains(entry[1], "--issuer") || strings.Contains(entry[1], "python3") {
				t.Fatalf("invalid start-pooled SSM command: %s", entry[1])
			}
		}
	}

	sb5, err := d.StartPooled(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	rec5, _ := d.SandboxInfo(sb5)
	if rec5.HostID != hIDs[0] {
		t.Fatalf("expected 5th pooled sandbox spilled to %s, got %s", hIDs[0], rec5.HostID)
	}

	dReloaded := f.makeDirect(t, WithCPUOvercommit(true))
	if relPool, err := dReloaded.PreparedPoolInfo(); err != nil || relPool.PCR0 != p1["pcr0"] {
		t.Fatalf("ledger round-trip lost PreparedPool: %+v %v", relPool, err)
	}
	if relSB, err := dReloaded.SandboxInfo(sb1); err != nil || !relSB.Pooled {
		t.Fatalf("ledger round-trip lost pooled sandbox: %+v %v", relSB, err)
	}

	for _, h := range []string{sb1, sb2, sb3, sb4, sb5} {
		if err := d.Stop(ctx, h); err != nil {
			t.Fatal(err)
		}
		if ok, _ := d.Healthy(ctx, h); ok {
			t.Fatalf("expected stopped pooled sandbox unhealthy")
		}
	}

	var handles []string
	for i := 0; i < 8; i++ {
		h, err := d.StartPooled(ctx, "")
		if err != nil {
			t.Fatalf("StartPooled #%d failed: %v", i+1, err)
		}
		handles = append(handles, h)
	}
	if _, err := d.StartPooled(ctx, ""); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrCapacity on 9th pooled sandbox across 2 hosts, got %v", err)
	}
	for _, h := range handles {
		_ = d.Stop(ctx, h)
	}
	if err := d.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
