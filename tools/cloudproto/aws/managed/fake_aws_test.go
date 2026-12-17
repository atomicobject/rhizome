package managed

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

const (
	testRunID     = "rzm-0123456789ab"
	testBucket    = "rzm-feasibility-test-bucket"
	testRegion    = "us-east-1"
	testAccountID = "111122223333"
)

var (
	testIssuerHex      = strings.Repeat("AB", 32)
	testSamplePCR17    = strings.Repeat("a1", 48)
	testSampleEnvelope = base64.StdEncoding.EncodeToString([]byte(`{"version":"1.0","policy":"cedar"}`))
)

func testNetwork() map[string]string {
	return map[string]string{
		"VpcId":         "vpc-0123456789abcdef0",
		"HostSubnet":    "subnet-01111111111111111",
		"TaskSubnet":    "subnet-02222222222222222",
		"SecurityGroup": "sg-0123456789abcdef0",
	}
}

func testAWSConfig() aws.Config {
	return aws.Config{Region: testRegion}
}

type fakeAPIError struct {
	code    string
	message string
}

func (e *fakeAPIError) Error() string                 { return fmt.Sprintf("%s: %s", e.code, e.message) }
func (e *fakeAPIError) ErrorCode() string             { return e.code }
func (e *fakeAPIError) ErrorMessage() string          { return e.message }
func (e *fakeAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

func apiErr(code, msg string) error { return &fakeAPIError{code: code, message: msg} }

func makeELF64Bytes(eMachine uint16, dynamic bool) []byte {
	header := make([]byte, 64)
	copy(header[0:4], []byte{0x7f, 'E', 'L', 'F'})
	header[4] = ELFClass64
	header[5] = ELFData2LSB
	header[6] = 1
	binary.LittleEndian.PutUint16(header[16:18], 2)
	binary.LittleEndian.PutUint16(header[18:20], eMachine)
	binary.LittleEndian.PutUint32(header[20:24], 1)
	binary.LittleEndian.PutUint64(header[32:40], 64)
	binary.LittleEndian.PutUint16(header[52:54], 64)
	binary.LittleEndian.PutUint16(header[54:56], 56)
	binary.LittleEndian.PutUint16(header[56:58], 1)
	phdr := make([]byte, 56)
	pType := uint32(1)
	if dynamic {
		pType = PTInterp
	}
	binary.LittleEndian.PutUint32(phdr[0:4], pType)
	return append(header, phdr...)
}

func makeArtifactsDir(t *testing.T, base string) string {
	t.Helper()
	d := filepath.Join(base, "artifacts")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	elf := makeELF64Bytes(EMAArch64, false)
	for _, name := range RequiredELFBins {
		data := append(append([]byte(nil), elf...), []byte(name)...)
		if err := os.WriteFile(filepath.Join(d, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pemText := "-----BEGIN CERTIFICATE-----\nMIIBTEST\n-----END CERTIFICATE-----\n"
	if err := os.WriteFile(filepath.Join(d, "ca-certificates.crt"), []byte(pemText), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

type bundleOpts struct {
	eMachine       uint16
	tamperArchive  bool
	tamperSig      bool
	traversalEntry string
	symlinkEntry   bool
}

func makeSignedGenpolicyBundle(t *testing.T, base string, opts bundleOpts) (string, []byte) {
	t.Helper()
	if opts.eMachine == 0 {
		opts.eMachine = EMAArch64
	}
	bundle := filepath.Join(base, "genpolicy-bundle")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	binBytes := append(makeELF64Bytes(opts.eMachine, false), []byte("genpolicy")...)
	tarPath := filepath.Join(bundle, "nitro-sandboxes-runtime.tar.gz")
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if opts.traversalEntry != "" {
		if err := tw.WriteHeader(&tar.Header{Name: opts.traversalEntry, Mode: 0o644, Size: 4, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("evil")); err != nil {
			t.Fatal(err)
		}
	}
	if opts.symlinkEntry {
		if err := tw.WriteHeader(&tar.Header{Name: "ecs-nitro-sandbox-genpolicy", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "/bin/sh"}); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := tw.WriteHeader(&tar.Header{Name: "ecs-nitro-sandbox-genpolicy", Mode: 0o555, Size: int64(len(binBytes)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(binBytes); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	tarData, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	tarSHA := sha256.Sum256(tarData)
	binSHA := sha256.Sum256(binBytes)
	manifestText := fmt.Sprintf("%s  nitro-sandboxes-runtime.tar.gz\n%s  ecs-nitro-sandbox-genpolicy\n",
		hex.EncodeToString(tarSHA[:]), hex.EncodeToString(binSHA[:]))
	manifestPath := filepath.Join(bundle, "SHA256SUM")
	if err := os.WriteFile(manifestPath, []byte(manifestText), 0o644); err != nil {
		t.Fatal(err)
	}
	digest := sha512.Sum384([]byte(manifestText))
	sigBytes, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if opts.tamperSig {
		sigBytes[0] ^= 0xff
	}
	if err := os.WriteFile(filepath.Join(bundle, "SHA256SUM.sig"), sigBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if opts.tamperArchive {
		if err := os.WriteFile(tarPath, append(tarData, 0), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return bundle, pubPEM
}

type awsCall struct {
	service string
	op      string
	payload any
}

type fakePolicyVersion struct {
	versionID string
	document  string
	isDefault bool
	created   time.Time
}

type fakePolicy struct {
	name      string
	arn       string
	desc      string
	defaultID string
	tags      []iamtypes.Tag
	versions  map[string]*fakePolicyVersion
	nextVer   int
}

type fakeTaskDefRecord struct {
	td     ecstypes.TaskDefinition
	tags   []ecstypes.Tag
	status ecstypes.TaskDefinitionStatus
}

type fakeAWS struct {
	mu sync.Mutex

	calls        []awsCall
	accountID    string
	callerARN    string
	slrs         map[string]string
	roles        map[string]*iamtypes.Role
	roleInline   map[string]map[string]string
	roleAttached map[string][]iamtypes.AttachedPolicy
	policies     map[string]*fakePolicy
	iamPageSize  int

	subnets             map[string]*ec2types.Subnet
	securityGroups      map[string]ec2types.SecurityGroup
	enis                map[string]*ec2types.NetworkInterface
	ec2Instances        map[string]*ec2types.Instance
	eniSeq              int
	availableIPOverride *int32
	offerings           map[string][]string
	instanceTypes       map[string]ec2types.InstanceTypeInfo

	stacks           map[string]*cfntypes.Stack
	stackDeleteFails bool

	capacityProviders      map[string]*ecstypes.CapacityProvider
	ecrImages              map[string][]ecrtypes.ImageDetail
	ecrRepoExists          bool
	ecrBatchDeleteFailures []ecrtypes.ImageFailure

	taskDefs                          map[string]*fakeTaskDefRecord
	taskDefRevs                       map[string]int32
	mutateRegisteredTD                func(*ecstypes.TaskDefinition)
	deleteTaskDefFailures             []ecstypes.Failure
	deleteTaskDefFailuresByARN        map[string]ecstypes.Failure
	taskDefDeleteInProgressPolls      map[string]int
	ecsPageSize                       int
	omitDIPOnlyFamiliesFromFamilyList bool

	tasks                      map[string]*ecstypes.Task
	taskFamilies               map[string]string
	taskSeq                    int
	runTaskIsolationOverride   ecstypes.IsolationMode
	runTaskFailureOnce         []ecstypes.Failure
	stopTaskError              error
	containerInstances         map[string]*ecstypes.ContainerInstance
	autoRetireHostsOnZeroTasks bool
	lambdaInvokeFn             func(context.Context, *lambda.InvokeInput) (*lambda.InvokeOutput, error)
}

func newFakeAWS() *fakeAWS {
	net := testNetwork()
	a := &fakeAWS{
		accountID: testAccountID,
		callerARN: fmt.Sprintf("arn:aws:iam::%s:user/test", testAccountID),
		slrs: map[string]string{
			"AWSServiceRoleForECS":        "/aws-service-role/ecs.amazonaws.com/",
			"AWSServiceRoleForECSCompute": "/aws-service-role/ecs-compute.amazonaws.com/",
		},
		roles:        make(map[string]*iamtypes.Role),
		roleInline:   make(map[string]map[string]string),
		roleAttached: make(map[string][]iamtypes.AttachedPolicy),
		policies:     make(map[string]*fakePolicy),
		subnets: map[string]*ec2types.Subnet{
			net["HostSubnet"]: {
				SubnetId:                    aws.String(net["HostSubnet"]),
				VpcId:                       aws.String(net["VpcId"]),
				State:                       ec2types.SubnetStateAvailable,
				CidrBlock:                   aws.String("10.99.0.0/28"),
				AvailabilityZone:            aws.String("us-east-1a"),
				AvailableIpAddressCount:     aws.Int32(11),
				AssignIpv6AddressOnCreation: aws.Bool(false),
			},
			net["TaskSubnet"]: {
				SubnetId:                    aws.String(net["TaskSubnet"]),
				VpcId:                       aws.String(net["VpcId"]),
				State:                       ec2types.SubnetStateAvailable,
				CidrBlock:                   aws.String("10.99.1.0/24"),
				AvailabilityZone:            aws.String("us-east-1a"),
				AvailableIpAddressCount:     aws.Int32(250),
				AssignIpv6AddressOnCreation: aws.Bool(false),
			},
		},
		securityGroups: map[string]ec2types.SecurityGroup{
			net["SecurityGroup"]: {GroupId: aws.String(net["SecurityGroup"]), VpcId: aws.String(net["VpcId"])},
		},
		enis:         make(map[string]*ec2types.NetworkInterface),
		ec2Instances: make(map[string]*ec2types.Instance),
		eniSeq:       9,
		offerings:    map[string][]string{"us-east-1a": {"m6g.large", "c6g.large", "m6g.xlarge"}},
		instanceTypes: map[string]ec2types.InstanceTypeInfo{
			"m6g.large": {
				InstanceType:         ec2types.InstanceType("m6g.large"),
				NitroEnclavesSupport: ec2types.NitroEnclavesSupportUnsupported,
				BareMetal:            aws.Bool(false),
				ProcessorInfo:        &ec2types.ProcessorInfo{SupportedArchitectures: []ec2types.ArchitectureType{ec2types.ArchitectureTypeArm64}},
				VCpuInfo:             &ec2types.VCpuInfo{DefaultVCpus: aws.Int32(2)},
				MemoryInfo:           &ec2types.MemoryInfo{SizeInMiB: aws.Int64(8192)},
			},
			"c6g.large": {
				InstanceType:         ec2types.InstanceType("c6g.large"),
				NitroEnclavesSupport: ec2types.NitroEnclavesSupportUnsupported,
				BareMetal:            aws.Bool(false),
				ProcessorInfo:        &ec2types.ProcessorInfo{SupportedArchitectures: []ec2types.ArchitectureType{ec2types.ArchitectureTypeArm64}},
				VCpuInfo:             &ec2types.VCpuInfo{DefaultVCpus: aws.Int32(2)},
				MemoryInfo:           &ec2types.MemoryInfo{SizeInMiB: aws.Int64(4096)},
			},
			"m6g.xlarge": {
				InstanceType:         ec2types.InstanceType("m6g.xlarge"),
				NitroEnclavesSupport: ec2types.NitroEnclavesSupportSupported,
				BareMetal:            aws.Bool(false),
				ProcessorInfo:        &ec2types.ProcessorInfo{SupportedArchitectures: []ec2types.ArchitectureType{ec2types.ArchitectureTypeArm64}},
				VCpuInfo:             &ec2types.VCpuInfo{DefaultVCpus: aws.Int32(4)},
				MemoryInfo:           &ec2types.MemoryInfo{SizeInMiB: aws.Int64(16384)},
			},
		},
		stacks:                       make(map[string]*cfntypes.Stack),
		capacityProviders:            make(map[string]*ecstypes.CapacityProvider),
		ecrImages:                    make(map[string][]ecrtypes.ImageDetail),
		taskDefs:                     make(map[string]*fakeTaskDefRecord),
		taskDefRevs:                  make(map[string]int32),
		deleteTaskDefFailuresByARN:   make(map[string]ecstypes.Failure),
		taskDefDeleteInProgressPolls: make(map[string]int),
		tasks:                        make(map[string]*ecstypes.Task),
		taskFamilies:                 make(map[string]string),
		containerInstances:           make(map[string]*ecstypes.ContainerInstance),
		autoRetireHostsOnZeroTasks:   true,
	}
	for i := 0; i < 9; i++ {
		id := fmt.Sprintf("eni-res-%04d", i)
		a.enis[id] = &ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String(id),
			SubnetId:           aws.String(net["HostSubnet"]),
			Status:             ec2types.NetworkInterfaceStatusAvailable,
			TagSet: []ec2types.Tag{
				{Key: aws.String("RunId"), Value: aws.String(testRunID)},
				{Key: aws.String("Purpose"), Value: aws.String(HostCapPurposeTag)},
				{Key: aws.String("Name"), Value: aws.String(fmt.Sprintf("%s-host-ip-reserve-%d", testRunID, i))},
			},
		}
	}
	a.recomputeHostSubnetIPsLocked()
	return a
}

func (a *fakeAWS) clients() Clients {
	return Clients{STS: a, IAM: a, EC2: a, CFN: a, ECR: a, ECS: a, Lambda: a}
}

func (a *fakeAWS) recordLocked(service, op string, payload any) {
	a.calls = append(a.calls, awsCall{service: service, op: op, payload: payload})
}

func (a *fakeAWS) recomputeHostSubnetIPsLocked() {
	net := testNetwork()
	hostSub := a.subnets[net["HostSubnet"]]
	if hostSub == nil {
		return
	}
	if a.availableIPOverride != nil {
		hostSub.AvailableIpAddressCount = aws.Int32(*a.availableIPOverride)
		return
	}
	used := int32(0)
	for _, e := range a.enis {
		if aws.ToString(e.SubnetId) == net["HostSubnet"] {
			used++
		}
	}
	avail := int32(11) - used
	if avail < 0 {
		avail = 0
	}
	hostSub.AvailableIpAddressCount = aws.Int32(avail)
}

func (a *fakeAWS) addManagedHost(instanceID string, withENIRunTag bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	net := testNetwork()
	ciARN := fmt.Sprintf("arn:aws:ecs:%s:%s:container-instance/%s/%s", testRegion, a.accountID, testRunID, instanceID)
	a.containerInstances[ciARN] = &ecstypes.ContainerInstance{
		ContainerInstanceArn: aws.String(ciARN),
		Ec2InstanceId:        aws.String(instanceID),
		CapacityProviderName: aws.String(testRunID + "-managed-cp"),
		Status:               aws.String("ACTIVE"),
		AgentConnected:       true,
	}
	a.ec2Instances[instanceID] = &ec2types.Instance{
		InstanceId: aws.String(instanceID),
		Tags:       []ec2types.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}},
	}
	a.eniSeq++
	eniID := fmt.Sprintf("eni-host-%04d", a.eniSeq)
	var tags []ec2types.Tag
	if withENIRunTag {
		tags = []ec2types.Tag{{Key: aws.String("RunId"), Value: aws.String(testRunID)}}
	}
	a.enis[eniID] = &ec2types.NetworkInterface{
		NetworkInterfaceId: aws.String(eniID),
		SubnetId:           aws.String(net["HostSubnet"]),
		Status:             ec2types.NetworkInterfaceStatusInUse,
		Attachment:         &ec2types.NetworkInterfaceAttachment{InstanceId: aws.String(instanceID)},
		TagSet:             tags,
	}
	a.recomputeHostSubnetIPsLocked()
}

func (a *fakeAWS) GetCallerIdentity(_ context.Context, in *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("sts", "GetCallerIdentity", in)
	return &sts.GetCallerIdentityOutput{Account: aws.String(a.accountID), Arn: aws.String(a.callerARN)}, nil
}

func (a *fakeAWS) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "GetRole", in)
	name := aws.ToString(in.RoleName)
	if p, ok := a.slrs[name]; ok {
		return &iam.GetRoleOutput{Role: &iamtypes.Role{
			RoleName: aws.String(name),
			Path:     aws.String(p),
			Arn:      aws.String(fmt.Sprintf("arn:aws:iam::%s:role%s%s", a.accountID, p, name)),
		}}, nil
	}
	if role, ok := a.roles[name]; ok {
		cp := *role
		return &iam.GetRoleOutput{Role: &cp}, nil
	}
	return nil, apiErr("NoSuchEntity", fmt.Sprintf("role %s not found", name))
}

func (a *fakeAWS) CreateRole(_ context.Context, in *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "CreateRole", in)
	name := aws.ToString(in.RoleName)
	var pb *iamtypes.AttachedPermissionsBoundary
	if pbARN := aws.ToString(in.PermissionsBoundary); pbARN != "" {
		if _, ok := a.policies[pbARN]; !ok {
			return nil, apiErr("NoSuchEntity", fmt.Sprintf("policy %s not found", pbARN))
		}
		pb = &iamtypes.AttachedPermissionsBoundary{
			PermissionsBoundaryType: iamtypes.PermissionsBoundaryAttachmentTypePolicy,
			PermissionsBoundaryArn:  aws.String(pbARN),
		}
	}
	role := &iamtypes.Role{
		RoleName:                 aws.String(name),
		Path:                     aws.String("/"),
		Arn:                      aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s", a.accountID, name)),
		AssumeRolePolicyDocument: in.AssumeRolePolicyDocument,
		PermissionsBoundary:      pb,
		Tags:                     append([]iamtypes.Tag(nil), in.Tags...),
	}
	a.roles[name] = role
	if _, ok := a.roleInline[name]; !ok {
		a.roleInline[name] = make(map[string]string)
	}
	cp := *role
	return &iam.CreateRoleOutput{Role: &cp}, nil
}

func (a *fakeAWS) PutRolePermissionsBoundary(_ context.Context, in *iam.PutRolePermissionsBoundaryInput, _ ...func(*iam.Options)) (*iam.PutRolePermissionsBoundaryOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "PutRolePermissionsBoundary", in)
	role, ok := a.roles[aws.ToString(in.RoleName)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "role not found")
	}
	pbARN := aws.ToString(in.PermissionsBoundary)
	if _, ok := a.policies[pbARN]; !ok {
		return nil, apiErr("NoSuchEntity", "policy not found")
	}
	role.PermissionsBoundary = &iamtypes.AttachedPermissionsBoundary{
		PermissionsBoundaryType: iamtypes.PermissionsBoundaryAttachmentTypePolicy,
		PermissionsBoundaryArn:  aws.String(pbARN),
	}
	return &iam.PutRolePermissionsBoundaryOutput{}, nil
}

func (a *fakeAWS) CreatePolicy(_ context.Context, in *iam.CreatePolicyInput, _ ...func(*iam.Options)) (*iam.CreatePolicyOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "CreatePolicy", in)
	name := aws.ToString(in.PolicyName)
	arn := fmt.Sprintf("arn:aws:iam::%s:policy/%s", a.accountID, name)
	if _, exists := a.policies[arn]; exists {
		return nil, apiErr("EntityAlreadyExists", "policy exists")
	}
	doc := aws.ToString(in.PolicyDocument)
	if len(strings.Join(strings.Fields(doc), "")) > IAMManagedPolicyMaxChars {
		return nil, apiErr("LimitExceeded", "policy exceeds 6144 character limit")
	}
	t0 := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	pol := &fakePolicy{
		name:      name,
		arn:       arn,
		desc:      aws.ToString(in.Description),
		defaultID: "v1",
		tags:      append([]iamtypes.Tag(nil), in.Tags...),
		versions: map[string]*fakePolicyVersion{
			"v1": {versionID: "v1", document: doc, isDefault: true, created: t0},
		},
		nextVer: 2,
	}
	a.policies[arn] = pol
	return &iam.CreatePolicyOutput{Policy: pol.toSDK()}, nil
}

func (p *fakePolicy) toSDK() *iamtypes.Policy {
	return &iamtypes.Policy{
		PolicyName:       aws.String(p.name),
		Arn:              aws.String(p.arn),
		Description:      aws.String(p.desc),
		DefaultVersionId: aws.String(p.defaultID),
		Tags:             append([]iamtypes.Tag(nil), p.tags...),
	}
}

func (a *fakeAWS) GetPolicy(_ context.Context, in *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "GetPolicy", in)
	pol, ok := a.policies[aws.ToString(in.PolicyArn)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "policy not found")
	}
	return &iam.GetPolicyOutput{Policy: pol.toSDK()}, nil
}

func (a *fakeAWS) GetPolicyVersion(_ context.Context, in *iam.GetPolicyVersionInput, _ ...func(*iam.Options)) (*iam.GetPolicyVersionOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "GetPolicyVersion", in)
	pol, ok := a.policies[aws.ToString(in.PolicyArn)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "policy not found")
	}
	ver, ok := pol.versions[aws.ToString(in.VersionId)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "version not found")
	}
	return &iam.GetPolicyVersionOutput{
		PolicyVersion: &iamtypes.PolicyVersion{
			VersionId:        aws.String(ver.versionID),
			Document:         aws.String(url.PathEscape(ver.document)),
			IsDefaultVersion: ver.isDefault,
			CreateDate:       aws.Time(ver.created),
		},
	}, nil
}

func (a *fakeAWS) ListPolicies(_ context.Context, in *iam.ListPoliciesInput, _ ...func(*iam.Options)) (*iam.ListPoliciesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "ListPolicies", in)
	arns := make([]string, 0, len(a.policies))
	for arn := range a.policies {
		arns = append(arns, arn)
	}
	sort.Strings(arns)
	items := make([]iamtypes.Policy, 0, len(arns))
	for _, arn := range arns {
		items = append(items, *a.policies[arn].toSDK())
	}
	if a.iamPageSize > 0 {
		start, _ := strconv.Atoi(aws.ToString(in.Marker))
		end := start + a.iamPageSize
		if end < len(items) {
			return &iam.ListPoliciesOutput{Policies: items[start:end], IsTruncated: true, Marker: aws.String(strconv.Itoa(end))}, nil
		}
		if start >= len(items) {
			return &iam.ListPoliciesOutput{}, nil
		}
		return &iam.ListPoliciesOutput{Policies: items[start:]}, nil
	}
	return &iam.ListPoliciesOutput{Policies: items}, nil
}

func (a *fakeAWS) ListPolicyVersions(_ context.Context, in *iam.ListPolicyVersionsInput, _ ...func(*iam.Options)) (*iam.ListPolicyVersionsOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "ListPolicyVersions", in)
	pol, ok := a.policies[aws.ToString(in.PolicyArn)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "policy not found")
	}
	var out []iamtypes.PolicyVersion
	for _, v := range pol.versions {
		out = append(out, iamtypes.PolicyVersion{
			VersionId:        aws.String(v.versionID),
			IsDefaultVersion: v.isDefault,
			CreateDate:       aws.Time(v.created),
		})
	}
	return &iam.ListPolicyVersionsOutput{Versions: out}, nil
}

func (a *fakeAWS) CreatePolicyVersion(_ context.Context, in *iam.CreatePolicyVersionInput, _ ...func(*iam.Options)) (*iam.CreatePolicyVersionOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "CreatePolicyVersion", in)
	pol, ok := a.policies[aws.ToString(in.PolicyArn)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "policy not found")
	}
	if len(pol.versions) >= 5 {
		return nil, apiErr("LimitExceeded", "cannot exceed 5 policy versions")
	}
	doc := aws.ToString(in.PolicyDocument)
	if len(strings.Join(strings.Fields(doc), "")) > IAMManagedPolicyMaxChars {
		return nil, apiErr("LimitExceeded", "policy exceeds 6144 character limit")
	}
	vid := fmt.Sprintf("v%d", pol.nextVer)
	pol.nextVer++
	if in.SetAsDefault {
		for _, v := range pol.versions {
			v.isDefault = false
		}
		pol.defaultID = vid
	}
	created := time.Date(2026, 12, 16, 0, 0, pol.nextVer, 0, time.UTC)
	pol.versions[vid] = &fakePolicyVersion{versionID: vid, document: doc, isDefault: in.SetAsDefault, created: created}
	return &iam.CreatePolicyVersionOutput{
		PolicyVersion: &iamtypes.PolicyVersion{
			VersionId:        aws.String(vid),
			IsDefaultVersion: in.SetAsDefault,
			CreateDate:       aws.Time(created),
		},
	}, nil
}

func (a *fakeAWS) DeletePolicyVersion(_ context.Context, in *iam.DeletePolicyVersionInput, _ ...func(*iam.Options)) (*iam.DeletePolicyVersionOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "DeletePolicyVersion", in)
	pol, ok := a.policies[aws.ToString(in.PolicyArn)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "missing")
	}
	ver, ok := pol.versions[aws.ToString(in.VersionId)]
	if !ok {
		return nil, apiErr("NoSuchEntity", "missing")
	}
	if ver.isDefault {
		return nil, apiErr("DeleteConflict", "cannot delete default version")
	}
	delete(pol.versions, ver.versionID)
	return &iam.DeletePolicyVersionOutput{}, nil
}

func (a *fakeAWS) DeletePolicy(_ context.Context, in *iam.DeletePolicyInput, _ ...func(*iam.Options)) (*iam.DeletePolicyOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "DeletePolicy", in)
	arn := aws.ToString(in.PolicyArn)
	pol, ok := a.policies[arn]
	if !ok {
		return nil, apiErr("NoSuchEntity", "missing")
	}
	for rname, role := range a.roles {
		if role.PermissionsBoundary != nil && aws.ToString(role.PermissionsBoundary.PermissionsBoundaryArn) == arn {
			return nil, apiErr("DeleteConflict", fmt.Sprintf("still set as permissions boundary on role %s", rname))
		}
		for _, att := range a.roleAttached[rname] {
			if aws.ToString(att.PolicyArn) == arn {
				return nil, apiErr("DeleteConflict", fmt.Sprintf("still attached to role %s", rname))
			}
		}
	}
	for _, v := range pol.versions {
		if !v.isDefault {
			return nil, apiErr("DeleteConflict", "non-default versions remain")
		}
	}
	delete(a.policies, arn)
	return &iam.DeletePolicyOutput{}, nil
}

func (a *fakeAWS) PutRolePolicy(_ context.Context, in *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "PutRolePolicy", in)
	rname := aws.ToString(in.RoleName)
	if _, ok := a.roleInline[rname]; !ok {
		a.roleInline[rname] = make(map[string]string)
	}
	a.roleInline[rname][aws.ToString(in.PolicyName)] = aws.ToString(in.PolicyDocument)
	return &iam.PutRolePolicyOutput{}, nil
}

func (a *fakeAWS) ListRoles(_ context.Context, in *iam.ListRolesInput, _ ...func(*iam.Options)) (*iam.ListRolesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "ListRoles", in)
	var out []iamtypes.Role
	for _, r := range a.roles {
		out = append(out, *r)
	}
	return &iam.ListRolesOutput{Roles: out}, nil
}

func (a *fakeAWS) ListRolePolicies(_ context.Context, in *iam.ListRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "ListRolePolicies", in)
	rname := aws.ToString(in.RoleName)
	if _, ok := a.roles[rname]; !ok {
		return nil, apiErr("NoSuchEntity", "missing")
	}
	var names []string
	for pname := range a.roleInline[rname] {
		names = append(names, pname)
	}
	return &iam.ListRolePoliciesOutput{PolicyNames: names}, nil
}

func (a *fakeAWS) DeleteRolePolicy(_ context.Context, in *iam.DeleteRolePolicyInput, _ ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "DeleteRolePolicy", in)
	delete(a.roleInline[aws.ToString(in.RoleName)], aws.ToString(in.PolicyName))
	return &iam.DeleteRolePolicyOutput{}, nil
}

func (a *fakeAWS) ListAttachedRolePolicies(_ context.Context, in *iam.ListAttachedRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "ListAttachedRolePolicies", in)
	return &iam.ListAttachedRolePoliciesOutput{AttachedPolicies: append([]iamtypes.AttachedPolicy(nil), a.roleAttached[aws.ToString(in.RoleName)]...)}, nil
}

func (a *fakeAWS) DetachRolePolicy(_ context.Context, in *iam.DetachRolePolicyInput, _ ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "DetachRolePolicy", in)
	rname := aws.ToString(in.RoleName)
	var kept []iamtypes.AttachedPolicy
	for _, p := range a.roleAttached[rname] {
		if aws.ToString(p.PolicyArn) != aws.ToString(in.PolicyArn) {
			kept = append(kept, p)
		}
	}
	a.roleAttached[rname] = kept
	return &iam.DetachRolePolicyOutput{}, nil
}

func (a *fakeAWS) DeleteRole(_ context.Context, in *iam.DeleteRoleInput, _ ...func(*iam.Options)) (*iam.DeleteRoleOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("iam", "DeleteRole", in)
	rname := aws.ToString(in.RoleName)
	if _, ok := a.roles[rname]; !ok {
		return nil, apiErr("NoSuchEntity", "missing")
	}
	delete(a.roles, rname)
	delete(a.roleInline, rname)
	delete(a.roleAttached, rname)
	return &iam.DeleteRoleOutput{}, nil
}

func (a *fakeAWS) DescribeSubnets(_ context.Context, in *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ec2", "DescribeSubnets", in)
	a.recomputeHostSubnetIPsLocked()
	var out []ec2types.Subnet
	for _, id := range in.SubnetIds {
		if s, ok := a.subnets[id]; ok {
			out = append(out, *s)
		}
	}
	return &ec2.DescribeSubnetsOutput{Subnets: out}, nil
}

func (a *fakeAWS) DescribeSecurityGroups(_ context.Context, in *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ec2", "DescribeSecurityGroups", in)
	var out []ec2types.SecurityGroup
	for _, id := range in.GroupIds {
		if sg, ok := a.securityGroups[id]; ok {
			out = append(out, sg)
		}
	}
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: out}, nil
}

func (a *fakeAWS) DescribeNetworkInterfaces(_ context.Context, in *ec2.DescribeNetworkInterfacesInput, _ ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ec2", "DescribeNetworkInterfaces", in)
	if !aws.ToBool(in.IncludeManagedResources) {
		return nil, fmt.Errorf("DescribeNetworkInterfaces must pass IncludeManagedResources=true")
	}
	var subFilter map[string]struct{}
	for _, f := range in.Filters {
		if aws.ToString(f.Name) == "subnet-id" {
			subFilter = make(map[string]struct{}, len(f.Values))
			for _, v := range f.Values {
				subFilter[v] = struct{}{}
			}
		}
	}
	var out []ec2types.NetworkInterface
	for _, e := range a.enis {
		if subFilter != nil {
			if _, ok := subFilter[aws.ToString(e.SubnetId)]; !ok {
				continue
			}
		}
		out = append(out, *e)
	}
	return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: out}, nil
}

func (a *fakeAWS) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ec2", "DescribeInstances", in)
	if !aws.ToBool(in.IncludeManagedResources) {
		return nil, fmt.Errorf("DescribeInstances must pass IncludeManagedResources=true")
	}
	var ids []string
	if len(in.InstanceIds) > 0 {
		ids = in.InstanceIds
	} else {
		for id := range a.ec2Instances {
			ids = append(ids, id)
		}
	}
	var insts []ec2types.Instance
	for _, id := range ids {
		if inst, ok := a.ec2Instances[id]; ok {
			insts = append(insts, *inst)
		}
	}
	if len(insts) == 0 {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: insts}}}, nil
}

func (a *fakeAWS) DescribeInstanceTypeOfferings(_ context.Context, in *ec2.DescribeInstanceTypeOfferingsInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceTypeOfferingsOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ec2", "DescribeInstanceTypeOfferings", in)
	var az string
	var allowed map[string]struct{}
	for _, f := range in.Filters {
		switch aws.ToString(f.Name) {
		case "location":
			if len(f.Values) > 0 {
				az = f.Values[0]
			}
		case "instance-type":
			allowed = make(map[string]struct{}, len(f.Values))
			for _, v := range f.Values {
				allowed[v] = struct{}{}
			}
		}
	}
	var out []ec2types.InstanceTypeOffering
	for _, t := range a.offerings[az] {
		if allowed != nil {
			if _, ok := allowed[t]; !ok {
				continue
			}
		}
		out = append(out, ec2types.InstanceTypeOffering{
			InstanceType: ec2types.InstanceType(t),
			Location:     aws.String(az),
		})
	}
	return &ec2.DescribeInstanceTypeOfferingsOutput{InstanceTypeOfferings: out}, nil
}

func (a *fakeAWS) DescribeInstanceTypes(_ context.Context, in *ec2.DescribeInstanceTypesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceTypesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ec2", "DescribeInstanceTypes", in)
	var out []ec2types.InstanceTypeInfo
	for _, t := range in.InstanceTypes {
		if info, ok := a.instanceTypes[string(t)]; ok {
			out = append(out, info)
		}
	}
	return &ec2.DescribeInstanceTypesOutput{InstanceTypes: out}, nil
}

func (a *fakeAWS) DescribeStacks(_ context.Context, in *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("cloudformation", "DescribeStacks", in)
	name := aws.ToString(in.StackName)
	st, ok := a.stacks[name]
	if !ok {
		return nil, apiErr("ValidationError", fmt.Sprintf("Stack with id %s does not exist", name))
	}
	cp := *st
	return &cloudformation.DescribeStacksOutput{Stacks: []cfntypes.Stack{cp}}, nil
}

func (a *fakeAWS) CreateStack(_ context.Context, in *cloudformation.CreateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("cloudformation", "CreateStack", in)
	name := aws.ToString(in.StackName)
	params := make(map[string]string, len(in.Parameters))
	for _, p := range in.Parameters {
		params[aws.ToString(p.ParameterKey)] = aws.ToString(p.ParameterValue)
	}
	run := params["RunId"]
	repoURI := fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com/%s", a.accountID, testRegion, run)
	a.ecrRepoExists = true
	if _, ok := a.ecrImages[run]; !ok {
		a.ecrImages[run] = nil
	}
	t0 := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	for _, suffix := range []string{"ecs-instance", "ecs-infra", "ecs-exec"} {
		rname := fmt.Sprintf("%s-%s-role", run, suffix)
		pname := fmt.Sprintf("%s-%s-boundary", run, suffix)
		parn := fmt.Sprintf("arn:aws:iam::%s:policy/%s", a.accountID, pname)
		a.policies[parn] = &fakePolicy{
			name: pname, arn: parn, defaultID: "v1", nextVer: 2,
			versions: map[string]*fakePolicyVersion{
				"v1": {versionID: "v1", document: `{"Version":"2012-10-17","Statement":[]}`, isDefault: true, created: t0},
			},
		}
		a.roles[rname] = &iamtypes.Role{
			RoleName: aws.String(rname),
			Path:     aws.String("/"),
			Arn:      aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s", a.accountID, rname)),
			PermissionsBoundary: &iamtypes.AttachedPermissionsBoundary{
				PermissionsBoundaryType: iamtypes.PermissionsBoundaryAttachmentTypePolicy,
				PermissionsBoundaryArn:  aws.String(parn),
			},
			Tags: []iamtypes.Tag{
				{Key: aws.String("RunId"), Value: aws.String(run)},
				{Key: aws.String("Component"), Value: aws.String("managed")},
			},
		}
	}
	a.stacks[name] = &cfntypes.Stack{
		StackName:   aws.String(name),
		StackStatus: cfntypes.StackStatusCreateComplete,
		Parameters:  append([]cfntypes.Parameter(nil), in.Parameters...),
		Tags:        append([]cfntypes.Tag(nil), in.Tags...),
		Outputs: []cfntypes.Output{
			{OutputKey: aws.String("ClusterName"), OutputValue: aws.String(run)},
			{OutputKey: aws.String("ClusterArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:ecs:%s:%s:cluster/%s", testRegion, a.accountID, run))},
			{OutputKey: aws.String("CapacityProviderName"), OutputValue: aws.String(run + "-managed-cp")},
			{OutputKey: aws.String("RepositoryUri"), OutputValue: aws.String(repoURI)},
			{OutputKey: aws.String("RepositoryArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:ecr:%s:%s:repository/%s", testRegion, a.accountID, run))},
			{OutputKey: aws.String("TaskExecutionRoleArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s-ecs-exec-role", a.accountID, run))},
			{OutputKey: aws.String("TaskExecutionPermissionsBoundaryArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:policy/%s-ecs-exec-boundary", a.accountID, run))},
			{OutputKey: aws.String("InfrastructureRoleArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s-ecs-infra-role", a.accountID, run))},
			{OutputKey: aws.String("InfrastructurePermissionsBoundaryArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:policy/%s-ecs-infra-boundary", a.accountID, run))},
			{OutputKey: aws.String("InstanceRoleArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s-ecs-instance-role", a.accountID, run))},
			{OutputKey: aws.String("InstancePermissionsBoundaryArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:policy/%s-ecs-instance-boundary", a.accountID, run))},
		},
	}
	scaleIn, _ := strconv.Atoi(params["ScaleInAfter"])
	a.capacityProviders[run+"-managed-cp"] = &ecstypes.CapacityProvider{
		Name:    aws.String(run + "-managed-cp"),
		Cluster: aws.String(run),
		Status:  ecstypes.CapacityProviderStatusActive,
		ManagedInstancesProvider: &ecstypes.ManagedInstancesProvider{
			InfrastructureRoleArn:      aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s-ecs-infra-role", a.accountID, run)),
			PropagateTags:              ecstypes.PropagateMITagsCapacityProvider,
			InfrastructureOptimization: &ecstypes.InfrastructureOptimization{ScaleInAfter: aws.Int32(int32(scaleIn))},
			InstanceLaunchTemplate: &ecstypes.InstanceLaunchTemplate{
				Ec2InstanceProfileArn: aws.String(fmt.Sprintf("arn:aws:iam::%s:instance-profile/%s-ecs-instance-profile", a.accountID, run)),
				NitroEnclavesEnabled:  aws.Bool(true),
				NetworkConfiguration: &ecstypes.ManagedInstancesNetworkConfiguration{
					Subnets:        []string{params["HostSubnet"]},
					SecurityGroups: []string{params["SecurityGroup"]},
				},
			},
		},
	}
	return &cloudformation.CreateStackOutput{
		StackId: aws.String(fmt.Sprintf("arn:aws:cloudformation:%s:%s:stack/%s/id", testRegion, a.accountID, name)),
	}, nil
}

func (a *fakeAWS) DeleteStack(_ context.Context, in *cloudformation.DeleteStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("cloudformation", "DeleteStack", in)
	name := aws.ToString(in.StackName)
	st, ok := a.stacks[name]
	if !ok {
		return &cloudformation.DeleteStackOutput{}, nil
	}
	if a.stackDeleteFails {
		st.StackStatus = cfntypes.StackStatusDeleteFailed
		st.StackStatusReason = aws.String("Simulated stack deletion failure")
		return &cloudformation.DeleteStackOutput{}, nil
	}
	delete(a.stacks, name)
	for _, p := range st.Parameters {
		if aws.ToString(p.ParameterKey) == "RunId" {
			run := aws.ToString(p.ParameterValue)
			for _, suffix := range []string{"ecs-instance", "ecs-infra", "ecs-exec"} {
				delete(a.roles, fmt.Sprintf("%s-%s-role", run, suffix))
				delete(a.policies, fmt.Sprintf("arn:aws:iam::%s:policy/%s-%s-boundary", a.accountID, run, suffix))
			}
		}
	}
	clear(a.capacityProviders)
	a.ecrRepoExists = false
	return &cloudformation.DeleteStackOutput{}, nil
}

func (a *fakeAWS) GetAuthorizationToken(_ context.Context, in *ecr.GetAuthorizationTokenInput, _ ...func(*ecr.Options)) (*ecr.GetAuthorizationTokenOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecr", "GetAuthorizationToken", in)
	token := base64.StdEncoding.EncodeToString([]byte("AWS:super-secret-ecr-password"))
	return &ecr.GetAuthorizationTokenOutput{
		AuthorizationData: []ecrtypes.AuthorizationData{{AuthorizationToken: aws.String(token)}},
	}, nil
}

func (a *fakeAWS) DescribeImages(_ context.Context, in *ecr.DescribeImagesInput, _ ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecr", "DescribeImages", in)
	if !a.ecrRepoExists {
		return nil, apiErr("RepositoryNotFoundException", "repo missing")
	}
	imgs := a.ecrImages[aws.ToString(in.RepositoryName)]
	if len(in.ImageIds) > 0 {
		wanted := make(map[string]struct{}, len(in.ImageIds))
		for _, id := range in.ImageIds {
			if aws.ToString(id.ImageTag) != "" {
				wanted[aws.ToString(id.ImageTag)] = struct{}{}
			}
		}
		var matched []ecrtypes.ImageDetail
		for _, d := range imgs {
			for _, t := range d.ImageTags {
				if _, ok := wanted[t]; ok {
					matched = append(matched, d)
					break
				}
			}
		}
		if len(matched) == 0 {
			return nil, apiErr("ImageNotFoundException", "image missing")
		}
		return &ecr.DescribeImagesOutput{ImageDetails: matched}, nil
	}
	return &ecr.DescribeImagesOutput{ImageDetails: append([]ecrtypes.ImageDetail(nil), imgs...)}, nil
}

func (a *fakeAWS) ListImages(_ context.Context, in *ecr.ListImagesInput, _ ...func(*ecr.Options)) (*ecr.ListImagesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecr", "ListImages", in)
	if !a.ecrRepoExists {
		return nil, apiErr("RepositoryNotFoundException", "repo missing")
	}
	var ids []ecrtypes.ImageIdentifier
	for _, d := range a.ecrImages[aws.ToString(in.RepositoryName)] {
		ids = append(ids, ecrtypes.ImageIdentifier{ImageDigest: d.ImageDigest})
	}
	return &ecr.ListImagesOutput{ImageIds: ids}, nil
}

func (a *fakeAWS) BatchDeleteImage(_ context.Context, in *ecr.BatchDeleteImageInput, _ ...func(*ecr.Options)) (*ecr.BatchDeleteImageOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecr", "BatchDeleteImage", in)
	if len(a.ecrBatchDeleteFailures) > 0 {
		return &ecr.BatchDeleteImageOutput{Failures: append([]ecrtypes.ImageFailure(nil), a.ecrBatchDeleteFailures...)}, nil
	}
	repo := aws.ToString(in.RepositoryName)
	digests := make(map[string]struct{}, len(in.ImageIds))
	for _, id := range in.ImageIds {
		digests[aws.ToString(id.ImageDigest)] = struct{}{}
	}
	var kept []ecrtypes.ImageDetail
	for _, d := range a.ecrImages[repo] {
		if _, rm := digests[aws.ToString(d.ImageDigest)]; !rm {
			kept = append(kept, d)
		}
	}
	a.ecrImages[repo] = kept
	return &ecr.BatchDeleteImageOutput{ImageIds: in.ImageIds}, nil
}

func (a *fakeAWS) DescribeCapacityProviders(_ context.Context, in *ecs.DescribeCapacityProvidersInput, _ ...func(*ecs.Options)) (*ecs.DescribeCapacityProvidersOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "DescribeCapacityProviders", in)
	if len(in.CapacityProviders) > 0 && aws.ToString(in.Cluster) != "" {
		return nil, apiErr("InvalidParameterException", "cluster cannot be combined with capacityProviders")
	}
	var out []ecstypes.CapacityProvider
	for _, cp := range a.capacityProviders {
		if aws.ToString(cp.Cluster) == aws.ToString(in.Cluster) {
			out = append(out, *cp)
		}
	}
	return &ecs.DescribeCapacityProvidersOutput{CapacityProviders: out}, nil
}

func (a *fakeAWS) RegisterTaskDefinition(_ context.Context, in *ecs.RegisterTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.RegisterTaskDefinitionOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "RegisterTaskDefinition", in)
	fam := aws.ToString(in.Family)
	rev := a.taskDefRevs[fam] + 1
	a.taskDefRevs[fam] = rev
	arn := fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s:%d", testRegion, a.accountID, fam, rev)
	td := *registerInputAsTaskDefinition(in)
	td.TaskDefinitionArn = aws.String(arn)
	td.Revision = rev
	td.Status = ecstypes.TaskDefinitionStatusActive
	if a.mutateRegisteredTD != nil {
		a.mutateRegisteredTD(&td)
	}
	a.taskDefs[arn] = &fakeTaskDefRecord{
		td:     td,
		tags:   append([]ecstypes.Tag(nil), in.Tags...),
		status: ecstypes.TaskDefinitionStatusActive,
	}
	cp := td
	return &ecs.RegisterTaskDefinitionOutput{TaskDefinition: &cp}, nil
}

func (a *fakeAWS) RunTask(_ context.Context, in *ecs.RunTaskInput, _ ...func(*ecs.Options)) (*ecs.RunTaskOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "RunTask", in)
	if len(a.runTaskFailureOnce) > 0 {
		f := a.runTaskFailureOnce
		a.runTaskFailureOnce = nil
		return &ecs.RunTaskOutput{Failures: f}, nil
	}
	count := int(aws.ToInt32(in.Count))
	if count == 0 {
		count = 1
	}
	tdARN := aws.ToString(in.TaskDefinition)
	rec, ok := a.taskDefs[tdARN]
	if !ok {
		return nil, apiErr("ClientException", "task definition not found")
	}
	iso := a.runTaskIsolationOverride
	if iso == "" && rec.td.TrustedExecutionConfiguration != nil {
		iso = rec.td.TrustedExecutionConfiguration.IsolationMode
	}
	var launched []ecstypes.Task
	for i := 0; i < count; i++ {
		a.taskSeq++
		arn := fmt.Sprintf("arn:aws:ecs:%s:%s:task/%s/%032x", testRegion, a.accountID, aws.ToString(in.Cluster), a.taskSeq)
		containers := make([]ecstypes.Container, 0, len(rec.td.ContainerDefinitions))
		for _, c := range rec.td.ContainerDefinitions {
			containers = append(containers, ecstypes.Container{Name: c.Name, LastStatus: aws.String("RUNNING")})
		}
		task := &ecstypes.Task{
			TaskArn:           aws.String(arn),
			ClusterArn:        aws.String(fmt.Sprintf("arn:aws:ecs:%s:%s:cluster/%s", testRegion, a.accountID, aws.ToString(in.Cluster))),
			TaskDefinitionArn: aws.String(tdARN),
			Group:             in.Group,
			StartedBy:         in.StartedBy,
			LastStatus:        aws.String("RUNNING"),
			DesiredStatus:     aws.String("RUNNING"),
			HealthStatus:      ecstypes.HealthStatusUnknown,
			Tags:              append([]ecstypes.Tag(nil), in.Tags...),
			TrustedExecutionSummary: &ecstypes.TrustedExecutionSummary{
				IsolationMode:           iso,
				AttestationPolicyStatus: ecstypes.AttestationPolicyStatusConfigured,
			},
			Containers: containers,
		}
		a.tasks[arn] = task
		a.taskFamilies[arn] = aws.ToString(rec.td.Family)
		launched = append(launched, *task)
	}
	return &ecs.RunTaskOutput{Tasks: launched}, nil
}

func (a *fakeAWS) StopTask(_ context.Context, in *ecs.StopTaskInput, _ ...func(*ecs.Options)) (*ecs.StopTaskOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "StopTask", in)
	if a.stopTaskError != nil {
		return nil, a.stopTaskError
	}
	arn := aws.ToString(in.Task)
	task, ok := a.tasks[arn]
	if !ok {
		return nil, apiErr("ClientException", "The specified task was not found.")
	}
	task.DesiredStatus = aws.String("STOPPED")
	task.LastStatus = aws.String("STOPPED")
	if a.autoRetireHostsOnZeroTasks {
		active := false
		for _, t := range a.tasks {
			if aws.ToString(t.DesiredStatus) != "STOPPED" {
				active = true
				break
			}
		}
		if !active {
			for _, ci := range a.containerInstances {
				iid := aws.ToString(ci.Ec2InstanceId)
				delete(a.ec2Instances, iid)
				for eid, eni := range a.enis {
					if eni.Attachment != nil && aws.ToString(eni.Attachment.InstanceId) == iid {
						delete(a.enis, eid)
					}
				}
			}
			clear(a.containerInstances)
			a.recomputeHostSubnetIPsLocked()
		}
	}
	cp := *task
	return &ecs.StopTaskOutput{Task: &cp}, nil
}

func (a *fakeAWS) DescribeTasks(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "DescribeTasks", in)
	var found []ecstypes.Task
	var missing []ecstypes.Failure
	for _, arn := range in.Tasks {
		if t, ok := a.tasks[arn]; ok {
			found = append(found, *t)
		} else {
			missing = append(missing, ecstypes.Failure{Arn: aws.String(arn), Reason: aws.String("MISSING")})
		}
	}
	return &ecs.DescribeTasksOutput{Tasks: found, Failures: missing}, nil
}

func (a *fakeAWS) ListTasks(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "ListTasks", in)
	var arns []string
	fam := aws.ToString(in.Family)
	desired := string(in.DesiredStatus)
	for arn, t := range a.tasks {
		if fam != "" && a.taskFamilies[arn] != fam {
			continue
		}
		if desired != "" && aws.ToString(t.DesiredStatus) != desired {
			continue
		}
		arns = append(arns, arn)
	}
	sort.Strings(arns)
	return &ecs.ListTasksOutput{TaskArns: arns}, nil
}

func (a *fakeAWS) ListContainerInstances(_ context.Context, in *ecs.ListContainerInstancesInput, _ ...func(*ecs.Options)) (*ecs.ListContainerInstancesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "ListContainerInstances", in)
	want := string(in.Status)
	if want == "" {
		want = "ACTIVE"
	}
	var arns []string
	for arn, ci := range a.containerInstances {
		if aws.ToString(ci.Status) == want {
			arns = append(arns, arn)
		}
	}
	sort.Strings(arns)
	return &ecs.ListContainerInstancesOutput{ContainerInstanceArns: arns}, nil
}

func (a *fakeAWS) DescribeContainerInstances(_ context.Context, in *ecs.DescribeContainerInstancesInput, _ ...func(*ecs.Options)) (*ecs.DescribeContainerInstancesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "DescribeContainerInstances", in)
	var out []ecstypes.ContainerInstance
	for _, arn := range in.ContainerInstances {
		if ci, ok := a.containerInstances[arn]; ok {
			out = append(out, *ci)
		}
	}
	return &ecs.DescribeContainerInstancesOutput{ContainerInstances: out}, nil
}

func (a *fakeAWS) ListTaskDefinitionFamilies(_ context.Context, in *ecs.ListTaskDefinitionFamiliesInput, _ ...func(*ecs.Options)) (*ecs.ListTaskDefinitionFamiliesOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "ListTaskDefinitionFamilies", in)
	status := in.Status
	if status == "" {
		status = ecstypes.TaskDefinitionFamilyStatusAll
	}
	byFam := make(map[string]map[ecstypes.TaskDefinitionStatus]struct{})
	for _, rec := range a.taskDefs {
		fam := aws.ToString(rec.td.Family)
		if _, ok := byFam[fam]; !ok {
			byFam[fam] = make(map[ecstypes.TaskDefinitionStatus]struct{})
		}
		byFam[fam][rec.status] = struct{}{}
	}
	var families []string
	prefix := aws.ToString(in.FamilyPrefix)
	for fam, statuses := range byFam {
		if prefix != "" && !strings.HasPrefix(fam, prefix) {
			continue
		}
		if a.omitDIPOnlyFamiliesFromFamilyList && len(statuses) == 1 {
			if _, onlyDIP := statuses[ecstypes.TaskDefinitionStatusDeleteInProgress]; onlyDIP {
				continue
			}
		}
		_, hasActive := statuses[ecstypes.TaskDefinitionStatusActive]
		if status == ecstypes.TaskDefinitionFamilyStatusActive && !hasActive {
			continue
		}
		if status == ecstypes.TaskDefinitionFamilyStatusInactive && hasActive {
			continue
		}
		families = append(families, fam)
	}
	sort.Strings(families)
	pageSize := int(aws.ToInt32(in.MaxResults))
	if pageSize == 0 {
		pageSize = a.ecsPageSize
	}
	if pageSize > 0 {
		start, _ := strconv.Atoi(aws.ToString(in.NextToken))
		end := start + pageSize
		if end < len(families) {
			return &ecs.ListTaskDefinitionFamiliesOutput{Families: families[start:end], NextToken: aws.String(strconv.Itoa(end))}, nil
		}
		if start >= len(families) {
			return &ecs.ListTaskDefinitionFamiliesOutput{}, nil
		}
		return &ecs.ListTaskDefinitionFamiliesOutput{Families: families[start:]}, nil
	}
	return &ecs.ListTaskDefinitionFamiliesOutput{Families: families}, nil
}

func (a *fakeAWS) ListTaskDefinitions(_ context.Context, in *ecs.ListTaskDefinitionsInput, _ ...func(*ecs.Options)) (*ecs.ListTaskDefinitionsOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "ListTaskDefinitions", in)
	status := in.Status
	if status == "" {
		status = ecstypes.TaskDefinitionStatusActive
	}
	if status == ecstypes.TaskDefinitionStatusDeleteInProgress && in.FamilyPrefix == nil && in.NextToken == nil {
		for arn, rem := range a.taskDefDeleteInProgressPolls {
			if rem <= 0 {
				delete(a.taskDefDeleteInProgressPolls, arn)
				if rec, ok := a.taskDefs[arn]; ok && rec.status == ecstypes.TaskDefinitionStatusDeleteInProgress {
					delete(a.taskDefs, arn)
				}
			} else {
				a.taskDefDeleteInProgressPolls[arn] = rem - 1
			}
		}
	}
	var arns []string
	for arn, rec := range a.taskDefs {
		if rec.status != status {
			continue
		}
		// Real AWS ECS ListTaskDefinitions requires exact full family name.
		if in.FamilyPrefix != nil && aws.ToString(rec.td.Family) != aws.ToString(in.FamilyPrefix) {
			continue
		}
		arns = append(arns, arn)
	}
	sort.Strings(arns)
	pageSize := int(aws.ToInt32(in.MaxResults))
	if pageSize == 0 {
		pageSize = a.ecsPageSize
	}
	if pageSize > 0 {
		start, _ := strconv.Atoi(aws.ToString(in.NextToken))
		end := start + pageSize
		if end < len(arns) {
			return &ecs.ListTaskDefinitionsOutput{TaskDefinitionArns: arns[start:end], NextToken: aws.String(strconv.Itoa(end))}, nil
		}
		if start >= len(arns) {
			return &ecs.ListTaskDefinitionsOutput{}, nil
		}
		return &ecs.ListTaskDefinitionsOutput{TaskDefinitionArns: arns[start:]}, nil
	}
	return &ecs.ListTaskDefinitionsOutput{TaskDefinitionArns: arns}, nil
}

func (a *fakeAWS) ListTagsForResource(_ context.Context, in *ecs.ListTagsForResourceInput, _ ...func(*ecs.Options)) (*ecs.ListTagsForResourceOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "ListTagsForResource", in)
	rec, ok := a.taskDefs[aws.ToString(in.ResourceArn)]
	if !ok {
		return nil, apiErr("ClientException", "The specified task definition was not found.")
	}
	return &ecs.ListTagsForResourceOutput{Tags: append([]ecstypes.Tag(nil), rec.tags...)}, nil
}

func (a *fakeAWS) DeregisterTaskDefinition(_ context.Context, in *ecs.DeregisterTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DeregisterTaskDefinitionOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "DeregisterTaskDefinition", in)
	rec, ok := a.taskDefs[aws.ToString(in.TaskDefinition)]
	if !ok {
		return nil, apiErr("ClientException", "The specified task definition was not found.")
	}
	rec.status = ecstypes.TaskDefinitionStatusInactive
	rec.td.Status = ecstypes.TaskDefinitionStatusInactive
	cp := rec.td
	return &ecs.DeregisterTaskDefinitionOutput{TaskDefinition: &cp}, nil
}

func (a *fakeAWS) DeleteTaskDefinitions(_ context.Context, in *ecs.DeleteTaskDefinitionsInput, _ ...func(*ecs.Options)) (*ecs.DeleteTaskDefinitionsOutput, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked("ecs", "DeleteTaskDefinitions", in)
	if len(in.TaskDefinitions) > 10 {
		return nil, apiErr("ClientException", "delete_task_definitions accepts at most 10 items")
	}
	if len(a.deleteTaskDefFailures) > 0 {
		return &ecs.DeleteTaskDefinitionsOutput{Failures: append([]ecstypes.Failure(nil), a.deleteTaskDefFailures...)}, nil
	}
	var deleted []ecstypes.TaskDefinition
	var failures []ecstypes.Failure
	for _, arn := range in.TaskDefinitions {
		if f, ok := a.deleteTaskDefFailuresByARN[arn]; ok {
			failures = append(failures, f)
			continue
		}
		rec, ok := a.taskDefs[arn]
		if !ok {
			failures = append(failures, ecstypes.Failure{Arn: aws.String(arn), Reason: aws.String("MISSING"), Detail: aws.String("not found")})
			continue
		}
		if rec.status != ecstypes.TaskDefinitionStatusInactive {
			failures = append(failures, ecstypes.Failure{
				Arn:    aws.String(arn),
				Reason: aws.String("CLIENT"),
				Detail: aws.String("task definition must be INACTIVE before delete"),
			})
			continue
		}
		if _, hasPolls := a.taskDefDeleteInProgressPolls[arn]; hasPolls {
			rec.status = ecstypes.TaskDefinitionStatusDeleteInProgress
			rec.td.Status = ecstypes.TaskDefinitionStatusDeleteInProgress
			deleted = append(deleted, rec.td)
		} else {
			cp := rec.td
			cp.Status = ecstypes.TaskDefinitionStatusDeleteInProgress
			deleted = append(deleted, cp)
			delete(a.taskDefs, arn)
		}
	}
	return &ecs.DeleteTaskDefinitionsOutput{TaskDefinitions: deleted, Failures: failures}, nil
}

func (a *fakeAWS) Invoke(ctx context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	a.mu.Lock()
	a.recordLocked("lambda", "Invoke", in)
	fn := a.lambdaInvokeFn
	a.mu.Unlock()
	if fn == nil {
		return nil, fmt.Errorf("unexpected lambda invoke")
	}
	return fn(ctx, in)
}

type fakeRunner struct {
	aws            *fakeAWS
	invocations    []CommandSpec
	pcrOutput      string
	envelopeOutput string
}

func newFakeRunner(a *fakeAWS) *fakeRunner {
	defaultPCR, _ := json.Marshal(map[string]any{
		"Condition": map[string]any{
			"StringEqualsIgnoreCase": map[string]string{
				"kms:RecipientAttestation:PCR17":            strings.ToUpper(testSamplePCR17),
				"kms:RecipientAttestation:PCR8:ServiceName": "ecs.amazonaws.com",
			},
		},
	})
	return &fakeRunner{
		aws:            a,
		pcrOutput:      string(defaultPCR),
		envelopeOutput: testSampleEnvelope,
	}
}

func (r *fakeRunner) Run(_ context.Context, spec CommandSpec) (CommandResult, error) {
	r.invocations = append(r.invocations, spec)
	cmd := spec.Argv

	if len(cmd) >= 2 && cmd[0] == "docker" && cmd[1] == "login" {
		if strings.Contains(strings.Join(cmd, " "), "super-secret-ecr-password") {
			return CommandResult{ExitCode: 1, Stderr: "ECR password leaked into argv"}, nil
		}
		if spec.Stdin != "super-secret-ecr-password\n" {
			return CommandResult{ExitCode: 1, Stderr: "wrong ECR login stdin"}, nil
		}
		return CommandResult{ExitCode: 0, Stdout: "Login Succeeded\n"}, nil
	}

	if len(cmd) >= 2 && cmd[0] == "go" && cmd[1] == "build" {
		for i := range cmd {
			if cmd[i] == "-o" && i+1 < len(cmd) {
				if err := os.WriteFile(cmd[i+1], makeELF64Bytes(EMAArch64, false), 0o755); err != nil {
					return CommandResult{ExitCode: 1, Stderr: err.Error()}, nil
				}
				return CommandResult{ExitCode: 0}, nil
			}
		}
	}

	if len(cmd) >= 3 && cmd[0] == "docker" && cmd[1] == "buildx" && cmd[2] == "build" {
		for i := range cmd {
			if cmd[i] == "-t" && i+1 < len(cmd) {
				fullRef := cmd[i+1]
				idx := strings.LastIndex(fullRef, ":")
				repoPath, tag := fullRef[:idx], fullRef[idx+1:]
				repoName := repoPath[strings.LastIndex(repoPath, "/")+1:]
				sum := sha256.Sum256([]byte(fullRef))
				digest := "sha256:" + hex.EncodeToString(sum[:])
				pushedAt := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
				r.aws.mu.Lock()
				r.aws.ecrImages[repoName] = append(r.aws.ecrImages[repoName], ecrtypes.ImageDetail{
					ImageDigest:   aws.String(digest),
					ImageTags:     []string{tag},
					ImagePushedAt: aws.Time(pushedAt),
				})
				r.aws.mu.Unlock()
				return CommandResult{ExitCode: 0}, nil
			}
		}
	}

	if len(cmd) >= 2 && cmd[0] == "docker" && cmd[1] == "build" {
		return CommandResult{ExitCode: 0}, nil
	}

	if containsArg(cmd, "--task-definition") {
		if containsArg(cmd, "--env-file") || containsArg(cmd, "--skip-image-fetch") || containsArg(cmd, "--allow-additional-env") {
			return CommandResult{ExitCode: 1, Stderr: "disallowed genpolicy flag"}, nil
		}
		if !containsArg(cmd, "HOME=/work") {
			return CommandResult{ExitCode: 1, Stderr: "missing HOME=/work"}, nil
		}
		if strings.Contains(strings.Join(cmd, " "), "super-secret-ecr-password") {
			return CommandResult{ExitCode: 1, Stderr: "secret leaked in argv"}, nil
		}
		var authMount, tdMount string
		for _, arg := range cmd {
			if strings.HasSuffix(arg, ":/work/.docker/config.json:ro") {
				authMount = strings.Split(arg, ":")[0]
			}
			if strings.HasSuffix(arg, ":/work/task-def.json:ro") {
				tdMount = strings.Split(arg, ":")[0]
			}
		}
		fi, err := os.Stat(authMount)
		if err != nil || fi.Mode().Perm() != 0o600 {
			return CommandResult{ExitCode: 1, Stderr: fmt.Sprintf("bad auth config mode: %v", err)}, nil
		}
		rawAuth, err := os.ReadFile(authMount)
		if err != nil {
			return CommandResult{ExitCode: 1, Stderr: err.Error()}, nil
		}
		var authDoc struct {
			Auths map[string]map[string]string `json:"auths"`
		}
		if err := json.Unmarshal(rawAuth, &authDoc); err != nil {
			return CommandResult{ExitCode: 1, Stderr: err.Error()}, nil
		}
		registry := fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com", testAccountID, testRegion)
		if len(authDoc.Auths) != 1 || authDoc.Auths[registry] == nil {
			return CommandResult{ExitCode: 1, Stderr: "wrong registry auths"}, nil
		}
		decoded, err := base64.StdEncoding.DecodeString(authDoc.Auths[registry]["auth"])
		if err != nil || string(decoded) != "AWS:super-secret-ecr-password" {
			return CommandResult{ExitCode: 1, Stderr: "wrong registry token"}, nil
		}
		rawTD, err := os.ReadFile(tdMount)
		if err != nil {
			return CommandResult{ExitCode: 1, Stderr: err.Error()}, nil
		}
		var tdJSON map[string]any
		if err := json.Unmarshal(rawTD, &tdJSON); err != nil || tdJSON["containerDefinitions"] == nil {
			return CommandResult{ExitCode: 1, Stderr: "invalid camelCase task-def.json"}, nil
		}
		if containsArg(cmd, "--output") && containsArg(cmd, "pcrs") {
			return CommandResult{ExitCode: 0, Stdout: r.pcrOutput + "\n"}, nil
		}
		return CommandResult{ExitCode: 0, Stdout: r.envelopeOutput + "\n"}, nil
	}

	return CommandResult{ExitCode: 1, Stderr: fmt.Sprintf("unexpected command: %v", cmd)}, nil
}

func containsArg(args []string, needle string) bool {
	for _, a := range args {
		if a == needle {
			return true
		}
	}
	return false
}
