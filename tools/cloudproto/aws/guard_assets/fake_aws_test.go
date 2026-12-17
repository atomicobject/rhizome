package guard

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
	"github.com/aws/smithy-go"
)

const (
	testAccount  = "111122223333"
	otherAccount = "999988887777"
	testRun      = "rzm-0123456789ab"
	otherRun     = "rzm-fedcba987654"
)

var fixedNow = time.Date(2026, 12, 16, 21, 30, 0, 0, time.UTC)

type fakeAPIError struct {
	code    string
	message string
	op      string
}

func (e *fakeAPIError) Error() string                 { return fmt.Sprintf("%s: %s (%s)", e.code, e.message, e.op) }
func (e *fakeAPIError) ErrorCode() string             { return e.code }
func (e *fakeAPIError) ErrorMessage() string          { return e.message }
func (e *fakeAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

func apiErr(code, msg, op string) error {
	return &fakeAPIError{code: code, message: msg, op: op}
}

type apiCall struct {
	Service string
	Op      string
	Detail  string
}

type fakeRole struct {
	RoleName            string
	ARN                 string
	PermissionsBoundary *iamtypes.AttachedPermissionsBoundary
	Tags                []iamtypes.Tag
	InlinePolicies      map[string]struct{}
	AttachedPolicies    []string
	InstanceProfiles    []string
}

type fakePolicy struct {
	PolicyName string
	ARN        string
	Tags       []iamtypes.Tag
}

type fakeStack struct {
	Name         string
	ID           string
	Status       cfntypes.StackStatus
	StatusReason string
	Tags         []cfntypes.Tag
	Outputs      []cfntypes.Output
}

type fakeStackResources struct {
	Policies       []string
	Roles          []string
	LogGroups      []string
	Buckets        []string
	ENIs           []string
	NatGateways    []string
	EIPs           []string
	VpcEndpoints   []string
	RouteTables    []string
	Subnets        []string
	SecurityGroups []string
	IGWs           []string
	VPCs           []string
	ECSClusters    []string
}

type fakeLambda struct {
	Name             string
	ARN              string
	Role             string
	Runtime          lambdatypes.Runtime
	Handler          string
	Architectures    []lambdatypes.Architecture
	Timeout          int32
	MemorySize       int32
	ZipFile          []byte
	Env              map[string]string
	Tags             map[string]string
	State            lambdatypes.State
	LastUpdateStatus lambdatypes.LastUpdateStatus
}

type fakeSchedule struct {
	Name               string
	GroupName          string
	ScheduleExpression string
	StartDate          *time.Time
	State              schedtypes.ScheduleState
	Target             *schedtypes.Target
}

type fakeS3Version struct {
	Key       string
	VersionID string
	Body      []byte
}

type fakeS3Upload struct {
	Key      string
	UploadID string
}

type fakeBucket struct {
	Name              string
	Owner             string
	PublicAccessBlock *s3types.PublicAccessBlockConfiguration
	Versioning        s3types.BucketVersioningStatus
	Tags              []s3types.Tag
	Versions          []fakeS3Version
	DeleteMarkers     []fakeS3Version
	Uploads           []fakeS3Upload
}

type fakeTaskDef struct {
	Family string
	Status ecstypes.TaskDefinitionStatus
	Tags   []ecstypes.Tag
}

type fakeECRRepo struct {
	Name   string
	ARN    string
	Tags   []ecrtypes.Tag
	Images []ecrtypes.ImageIdentifier
}

type fakeKMSKey struct {
	KeyID               string
	ARN                 string
	KeyManager          kmstypes.KeyManagerType
	KeyState            kmstypes.KeyState
	Description         string
	Tags                []kmstypes.Tag
	DeletionDate        *time.Time
	PendingWindowInDays int32
	DenyTagRead         bool
}

type fakeLogGroup struct {
	Name string
	ARN  string
	Tags map[string]string
}

type fakeCognitoPool struct {
	ID     string
	Name   string
	Domain string
	Tags   map[string]string
}

type fakeAVPStore struct {
	ID   string
	ARN  string
	Tags map[string]string
}

type fakeECSService struct {
	ARN          string
	DesiredCount int32
}

type fakeECSTask struct {
	Task ecstypes.Task
}

type fakeECSCI struct {
	ARN           string
	EC2InstanceID string
	Status        string
}

type fakeAWS struct {
	mu      sync.Mutex
	account string
	now     time.Time
	seq     int
	inLam   bool

	calls []apiCall

	availabilityZones []string
	stacks            map[string]*fakeStack
	stackResources    map[string]*fakeStackResources
	lambdas           map[string]*fakeLambda
	schedules         map[string]*fakeSchedule
	logGroups         map[string]*fakeLogGroup
	iamRoles          map[string]*fakeRole
	iamPolicies       map[string]*fakePolicy
	iamProfiles       map[string]struct{}

	buckets         map[string]*fakeBucket
	vpcs            map[string]*ec2types.Vpc
	subnets         map[string]*ec2types.Subnet
	securityGroups  map[string]*ec2types.SecurityGroup
	enis            map[string]*ec2types.NetworkInterface
	natGateways     map[string]*ec2types.NatGateway
	eips            map[string]*ec2types.Address
	igws            map[string]*ec2types.InternetGateway
	routeTables     map[string]*ec2types.RouteTable
	vpcEndpoints    map[string]*ec2types.VpcEndpoint
	instances       map[string]*ec2types.Instance
	fleets          map[string]*ec2types.FleetData
	launchTemplates map[string]*ec2types.LaunchTemplate
	keyPairs        map[string]*ec2types.KeyPairInfo

	ecsClusters              map[string]*ecstypes.Cluster
	ecsServices              map[string]map[string]*fakeECSService
	ecsTasks                 map[string]map[string]*fakeECSTask
	ecsContainerInstances    map[string]map[string]*fakeECSCI
	ecsCapacityProviders     map[string]*ecstypes.CapacityProvider
	ecsTaskDefs              map[string]*fakeTaskDef
	ecsTDPageSize            int
	ecsTDOmitDIPOnlyFamilies bool
	ecsTDDeleteFailures      map[string]ecstypes.Failure
	ecsTDDeleteInProgress    map[string]int
	ecsTDCalls               []apiCall
	ecsTDTagCalls            []string

	ecrRepos     map[string]*fakeECRRepo
	kmsKeys      map[string]*fakeKMSKey
	kmsAliases   map[string]kmstypes.AliasListEntry
	cognitoPools map[string]*fakeCognitoPool
	avpStores    map[string]*fakeAVPStore

	autoFireRehearsalSchedule bool
	rolePropagationFailures   int
	stuckECSManagedRetirement bool
	deployedEC2Discovery      []bool
	failDeleteStacks          map[string]bool
	failDeleteStackOnce       map[string]bool
	failKMSScheduleKeys       map[string]bool
	failS3DeleteKeys          map[string]bool
	failECRDeleteDigests      map[string]bool
	denyBucketTagging         map[string]bool
	denyCognitoList           bool
	denyAVPList               bool
	failStopTaskErr           error
	terminatedEC2IDs          []string

	onPutPublicAccessBlock func(bucket string) error
	onCreateAlias          func(aliasName, targetKeyID string)
	lastScheduleInput      map[string]string
}

func newFakeAWS() *fakeAWS {
	f := &fakeAWS{
		account:                   testAccount,
		now:                       fixedNow,
		availabilityZones:         []string{"us-east-1a", "us-east-1b"},
		stacks:                    map[string]*fakeStack{},
		stackResources:            map[string]*fakeStackResources{},
		lambdas:                   map[string]*fakeLambda{},
		schedules:                 map[string]*fakeSchedule{},
		lastScheduleInput:         map[string]string{},
		logGroups:                 map[string]*fakeLogGroup{},
		iamRoles:                  map[string]*fakeRole{},
		iamPolicies:               map[string]*fakePolicy{},
		iamProfiles:               map[string]struct{}{},
		buckets:                   map[string]*fakeBucket{},
		vpcs:                      map[string]*ec2types.Vpc{},
		subnets:                   map[string]*ec2types.Subnet{},
		securityGroups:            map[string]*ec2types.SecurityGroup{},
		enis:                      map[string]*ec2types.NetworkInterface{},
		natGateways:               map[string]*ec2types.NatGateway{},
		eips:                      map[string]*ec2types.Address{},
		igws:                      map[string]*ec2types.InternetGateway{},
		routeTables:               map[string]*ec2types.RouteTable{},
		vpcEndpoints:              map[string]*ec2types.VpcEndpoint{},
		instances:                 map[string]*ec2types.Instance{},
		fleets:                    map[string]*ec2types.FleetData{},
		launchTemplates:           map[string]*ec2types.LaunchTemplate{},
		keyPairs:                  map[string]*ec2types.KeyPairInfo{},
		ecsClusters:               map[string]*ecstypes.Cluster{},
		ecsServices:               map[string]map[string]*fakeECSService{},
		ecsTasks:                  map[string]map[string]*fakeECSTask{},
		ecsContainerInstances:     map[string]map[string]*fakeECSCI{},
		ecsCapacityProviders:      map[string]*ecstypes.CapacityProvider{},
		ecsTaskDefs:               map[string]*fakeTaskDef{},
		ecsTDDeleteFailures:       map[string]ecstypes.Failure{},
		ecsTDDeleteInProgress:     map[string]int{},
		ecrRepos:                  map[string]*fakeECRRepo{},
		kmsKeys:                   map[string]*fakeKMSKey{},
		kmsAliases:                map[string]kmstypes.AliasListEntry{},
		cognitoPools:              map[string]*fakeCognitoPool{},
		avpStores:                 map[string]*fakeAVPStore{},
		autoFireRehearsalSchedule: true,
		failDeleteStacks:          map[string]bool{},
		failDeleteStackOnce:       map[string]bool{},
		failKMSScheduleKeys:       map[string]bool{},
		failS3DeleteKeys:          map[string]bool{},
		failECRDeleteDigests:      map[string]bool{},
		denyBucketTagging:         map[string]bool{},
	}
	f.iamRoles["AWSServiceRoleForECS"] = &fakeRole{
		RoleName:       "AWSServiceRoleForECS",
		ARN:            fmt.Sprintf("arn:aws:iam::%s:role/aws-service-role/ecs.amazonaws.com/AWSServiceRoleForECS", testAccount),
		InlinePolicies: map[string]struct{}{},
	}
	return f
}

func (f *fakeAWS) nextIDLocked(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s-%08x", prefix, f.seq)
}

func (f *fakeAWS) recordLocked(svc, op, detail string) {
	f.calls = append(f.calls, apiCall{Service: svc, Op: op, Detail: detail})
}

func (f *fakeAWS) clients(region string) Clients {
	if region == "" {
		region = Region
	}
	return Clients{
		Region:  region,
		STS:     f,
		IAM:     f,
		CFN:     f,
		Lambda:  f,
		Sched:   f,
		S3:      f,
		EC2:     f,
		ECS:     f,
		ECR:     fakeECRClient{f},
		KMS:     f,
		Logs:    fakeLogsClient{f},
		Cognito: f,
		AVP:     fakeAVPClient{f},
	}
}

func (f *fakeAWS) newGuard(t *testing.T, run, account string, extra ...Option) *Guard {
	t.Helper()
	opts := []Option{
		WithPollInterval(0),
		WithWaitTimeout(5 * time.Second),
		WithRehearsalDelay(60 * time.Second),
		WithClock(func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		}),
		WithSleep(func(context.Context, time.Duration) error { return nil }),
	}
	opts = append(opts, extra...)
	g, err := NewWithClients(f.clients(Region), run, account, opts...)
	if err != nil {
		t.Fatalf("NewWithClients failed: %v", err)
	}
	return g
}

func writeFakeBootstrap(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "bootstrap")
	// Minimal valid ELF64 little-endian AArch64 header + payload bytes.
	bin := make([]byte, 64)
	copy(bin[:6], []byte{0x7f, 'E', 'L', 'F', 2, 1})
	bin[18] = 0xb7
	bin[19] = 0x00
	copy(bin[24:], []byte("rhizome-go-cleanup-lambda-bootstrap"))
	if err := os.WriteFile(path, bin, 0o755); err != nil {
		t.Fatalf("write fake bootstrap: %v", err)
	}
	return path
}

func (f *fakeAWS) invokePackagedLambda(ctx context.Context, fnName string, rawEvent []byte) (any, error) {
	f.mu.Lock()
	fn, ok := f.lambdas[fnName]
	if !ok {
		f.mu.Unlock()
		return nil, apiErr("ResourceNotFoundException", fnName, "Invoke")
	}
	zipBytes := append([]byte(nil), fn.ZipFile...)
	envMap := cloneStringMap(fn.Env)
	prevInLam := f.inLam
	f.inLam = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inLam = prevInLam
		f.mu.Unlock()
	}()

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("invalid Lambda zip: %w", err)
	}
	foundBootstrap := false
	for _, entry := range zr.File {
		if entry.Name == "bootstrap" {
			foundBootstrap = true
			if entry.Mode()&0o111 == 0 {
				return nil, fmt.Errorf("bootstrap entry in zip is not executable: mode=%o", entry.Mode())
			}
		}
	}
	if !foundBootstrap {
		return nil, fmt.Errorf("Lambda zip missing bootstrap entry")
	}

	env := LambdaEnv{
		RunID:           envMap["RUN_ID"],
		ExpectedAccount: envMap["EXPECTED_ACCOUNT"],
		ExpectedRegion:  envMap["EXPECTED_REGION"],
		DeadlineUTC:     envMap["DEADLINE_UTC"],
		EventAuthSecret: envMap[EventAuthSecretEnv],
	}
	return HandleLambdaEvent(
		ctx,
		env,
		json.RawMessage(rawEvent),
		f.clients(Region),
		WithPollInterval(0),
		WithWaitTimeout(10*time.Second),
		WithClock(func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		}),
		WithSleep(func(context.Context, time.Duration) error { return nil }),
	)
}

func (f *fakeAWS) computeSubnetFreeIPsLocked(subnetID string) int32 {
	sub := f.subnets[subnetID]
	parts := strings.Split(aws.ToString(sub.CidrBlock), "/")
	prefix, _ := strconv.Atoi(parts[1])
	usable := (1 << (32 - prefix)) - 5
	used := 0
	for _, eni := range f.enis {
		if aws.ToString(eni.SubnetId) == subnetID {
			used++
		}
	}
	if used >= usable {
		return 0
	}
	return int32(usable - used)
}

func (f *fakeAWS) provisionTemplateLocked(templateBody string, params map[string]string, stackTags []cfntypes.Tag) ([]cfntypes.Output, *fakeStackResources) {
	var tpl struct {
		Resources map[string]json.RawMessage `json:"Resources"`
	}
	_ = json.Unmarshal([]byte(templateBody), &tpl)
	run := params["RunId"]
	if run == "" {
		run = tagsFromCFN(stackTags)[RunTagKey]
	}
	expires := params["ExpiresAt"]
	res := &fakeStackResources{}
	var outputs []cfntypes.Output
	addOut := func(k, v string) {
		outputs = append(outputs, cfntypes.Output{OutputKey: aws.String(k), OutputValue: aws.String(v)})
	}

	if _, ok := tpl.Resources["GuardPermissionsBoundary"]; ok {
		bname := run + "-guard-boundary"
		barn := fmt.Sprintf("arn:aws:iam::%s:policy/%s", f.account, bname)
		f.iamPolicies[barn] = &fakePolicy{PolicyName: bname, ARN: barn}
		cname := run + "-expiry-cleanup-role"
		carn := fmt.Sprintf("arn:aws:iam::%s:role/%s", f.account, cname)
		f.iamRoles[cname] = &fakeRole{
			RoleName:            cname,
			ARN:                 carn,
			PermissionsBoundary: &iamtypes.AttachedPermissionsBoundary{PermissionsBoundaryArn: aws.String(barn)},
			Tags: []iamtypes.Tag{
				{Key: aws.String(RunTagKey), Value: aws.String(run)},
				{Key: aws.String("Name"), Value: aws.String(cname)},
				{Key: aws.String(ManagedByTagKey), Value: aws.String(ManagedByTagValue)},
			},
			InlinePolicies: map[string]struct{}{run + "-expiry-cleanup-policy": {}},
		}
		sname := run + "-expiry-scheduler-role"
		sarn := fmt.Sprintf("arn:aws:iam::%s:role/%s", f.account, sname)
		f.iamRoles[sname] = &fakeRole{
			RoleName:            sname,
			ARN:                 sarn,
			PermissionsBoundary: &iamtypes.AttachedPermissionsBoundary{PermissionsBoundaryArn: aws.String(barn)},
			Tags: []iamtypes.Tag{
				{Key: aws.String(RunTagKey), Value: aws.String(run)},
				{Key: aws.String("Name"), Value: aws.String(sname)},
				{Key: aws.String(ManagedByTagKey), Value: aws.String(ManagedByTagValue)},
			},
			InlinePolicies: map[string]struct{}{run + "-expiry-scheduler-invoke": {}},
		}
		lgName := "/aws/lambda/" + run + "-expiry-cleanup"
		f.logGroups[lgName] = &fakeLogGroup{
			Name: lgName,
			ARN:  fmt.Sprintf("arn:aws:logs:%s:%s:log-group:%s:*", Region, f.account, lgName),
			Tags: map[string]string{
				RunTagKey:       run,
				"Name":          run + "-expiry-cleanup-logs",
				ManagedByTagKey: ManagedByTagValue,
			},
		}
		res.Policies = []string{barn}
		res.Roles = []string{cname, sname}
		res.LogGroups = []string{lgName}
		addOut("BoundaryArn", barn)
		addOut("CleanupRoleArn", carn)
		addOut("SchedulerRoleArn", sarn)
		addOut("LogGroupName", lgName)
		return outputs, res
	}

	if _, ok := tpl.Resources["PrivateBucket"]; ok {
		az := params["AvailabilityZone"]
		acct := params["AccountId"]
		bname := fmt.Sprintf("%s-%s-work", run, acct)
		f.buckets[bname] = &fakeBucket{
			Name:  bname,
			Owner: acct,
			PublicAccessBlock: &s3types.PublicAccessBlockConfiguration{
				BlockPublicAcls:       aws.Bool(true),
				IgnorePublicAcls:      aws.Bool(true),
				BlockPublicPolicy:     aws.Bool(true),
				RestrictPublicBuckets: aws.Bool(true),
			},
			Versioning: s3types.BucketVersioningStatusEnabled,
			Tags: []s3types.Tag{
				{Key: aws.String(RunTagKey), Value: aws.String(run)},
				{Key: aws.String("Name"), Value: aws.String(run + "-work")},
				{Key: aws.String(ExpiresAtTagKey), Value: aws.String(expires)},
			},
		}
		vpcID := f.nextIDLocked("vpc")
		f.vpcs[vpcID] = &ec2types.Vpc{
			VpcId:     aws.String(vpcID),
			CidrBlock: aws.String(VPCCIDR),
			State:     ec2types.VpcStateAvailable,
			Tags:      []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-vpc")}},
		}
		igwID := f.nextIDLocked("igw")
		f.igws[igwID] = &ec2types.InternetGateway{
			InternetGatewayId: aws.String(igwID),
			Attachments:       []ec2types.InternetGatewayAttachment{{VpcId: aws.String(vpcID), State: ec2types.AttachmentStatus("available")}},
			Tags:              []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-igw")}},
		}
		pubSub := f.nextIDLocked("subnet")
		hostSub := f.nextIDLocked("subnet")
		taskSub := f.nextIDLocked("subnet")
		mkSub := func(id, cidr, name string) *ec2types.Subnet {
			return &ec2types.Subnet{
				SubnetId:                    aws.String(id),
				VpcId:                       aws.String(vpcID),
				CidrBlock:                   aws.String(cidr),
				AvailabilityZone:            aws.String(az),
				MapPublicIpOnLaunch:         aws.Bool(false),
				AssignIpv6AddressOnCreation: aws.Bool(false),
				State:                       ec2types.SubnetStateAvailable,
				Tags:                        []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(name)}},
			}
		}
		f.subnets[pubSub] = mkSub(pubSub, PublicSubnetCIDR, run+"-public-subnet")
		f.subnets[hostSub] = mkSub(hostSub, HostSubnetCIDR, run+"-host-subnet")
		f.subnets[taskSub] = mkSub(taskSub, TaskSubnetCIDR, run+"-task-subnet")

		eipAlloc := f.nextIDLocked("eipalloc")
		f.eips[eipAlloc] = &ec2types.Address{
			AllocationId: aws.String(eipAlloc),
			Tags:         []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-nat-eip")}},
		}
		natID := f.nextIDLocked("nat")
		f.natGateways[natID] = &ec2types.NatGateway{
			NatGatewayId: aws.String(natID),
			VpcId:        aws.String(vpcID),
			SubnetId:     aws.String(pubSub),
			NatGatewayAddresses: []ec2types.NatGatewayAddress{
				{AllocationId: aws.String(eipAlloc)},
			},
			State: ec2types.NatGatewayStateAvailable,
			Tags:  []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-nat-gw")}},
		}
		pubRT := f.nextIDLocked("rtb")
		f.routeTables[pubRT] = &ec2types.RouteTable{
			RouteTableId: aws.String(pubRT),
			VpcId:        aws.String(vpcID),
			Routes:       []ec2types.Route{{DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: aws.String(igwID)}},
			Associations: []ec2types.RouteTableAssociation{{RouteTableAssociationId: aws.String(f.nextIDLocked("rtbassoc")), SubnetId: aws.String(pubSub), Main: aws.Bool(false)}},
			Tags:         []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-public-rt")}},
		}
		privRT := f.nextIDLocked("rtb")
		f.routeTables[privRT] = &ec2types.RouteTable{
			RouteTableId: aws.String(privRT),
			VpcId:        aws.String(vpcID),
			Routes:       []ec2types.Route{{DestinationCidrBlock: aws.String("0.0.0.0/0"), NatGatewayId: aws.String(natID)}},
			Associations: []ec2types.RouteTableAssociation{
				{RouteTableAssociationId: aws.String(f.nextIDLocked("rtbassoc")), SubnetId: aws.String(hostSub), Main: aws.Bool(false)},
				{RouteTableAssociationId: aws.String(f.nextIDLocked("rtbassoc")), SubnetId: aws.String(taskSub), Main: aws.Bool(false)},
			},
			Tags: []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-private-rt")}},
		}
		epID := f.nextIDLocked("vpce")
		f.vpcEndpoints[epID] = &ec2types.VpcEndpoint{
			VpcEndpointId:   aws.String(epID),
			VpcId:           aws.String(vpcID),
			VpcEndpointType: ec2types.VpcEndpointTypeGateway,
			ServiceName:     aws.String(fmt.Sprintf("com.amazonaws.%s.s3", Region)),
			RouteTableIds:   []string{privRT},
			State:           ec2types.StateAvailable,
			Tags:            []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-s3-endpoint")}},
		}
		sgID := f.nextIDLocked("sg")
		f.securityGroups[sgID] = &ec2types.SecurityGroup{
			GroupId:   aws.String(sgID),
			GroupName: aws.String(run + "-sg"),
			VpcId:     aws.String(vpcID),
			Tags:      []ec2types.Tag{{Key: aws.String(RunTagKey), Value: aws.String(run)}, {Key: aws.String("Name"), Value: aws.String(run + "-sg")}},
		}
		reserved := make([]string, 0, HostSubnetReservedIPs)
		for idx := 0; idx < HostSubnetReservedIPs; idx++ {
			eniID := f.nextIDLocked("eni")
			f.enis[eniID] = &ec2types.NetworkInterface{
				NetworkInterfaceId: aws.String(eniID),
				SubnetId:           aws.String(hostSub),
				VpcId:              aws.String(vpcID),
				PrivateIpAddress:   aws.String(fmt.Sprintf("10.99.0.%d", 4+idx)),
				Groups:             []ec2types.GroupIdentifier{{GroupId: aws.String(sgID)}},
				Status:             ec2types.NetworkInterfaceStatusAvailable,
				TagSet: []ec2types.Tag{
					{Key: aws.String(RunTagKey), Value: aws.String(run)},
					{Key: aws.String("Name"), Value: aws.String(fmt.Sprintf("%s-host-ip-reserve-%d", run, idx))},
					{Key: aws.String(PurposeTagKey), Value: aws.String(HostReservePurpose)},
				},
			}
			reserved = append(reserved, eniID)
		}
		res.Buckets = []string{bname}
		res.ENIs = reserved
		res.NatGateways = []string{natID}
		res.EIPs = []string{eipAlloc}
		res.VpcEndpoints = []string{epID}
		res.RouteTables = []string{privRT, pubRT}
		res.Subnets = []string{hostSub, taskSub, pubSub}
		res.SecurityGroups = []string{sgID}
		res.IGWs = []string{igwID}
		res.VPCs = []string{vpcID}

		addOut("BucketName", bname)
		addOut("VpcId", vpcID)
		addOut("HostSubnet", hostSub)
		addOut("TaskSubnet", taskSub)
		addOut("SecurityGroup", sgID)
		addOut("PublicSubnet", pubSub)
		addOut("NatGatewayId", natID)
		addOut("NatEipAllocationId", eipAlloc)
		addOut("S3EndpointId", epID)
		addOut("AvailabilityZone", az)
		addOut("ReservedEniIds", strings.Join(reserved, ","))
		return outputs, res
	}

	if _, ok := tpl.Resources["RehearsalVpc"]; ok {
		az := params["AvailabilityZone"]
		propagated := tagsFromCFN(stackTags)
		rehTags := func(name string) []ec2types.Tag {
			merged := cloneStringMap(propagated)
			merged[RunTagKey] = run
			merged["Name"] = name
			merged[PurposeTagKey] = RehearsalPurpose
			keys := make([]string, 0, len(merged))
			for k := range merged {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out := make([]ec2types.Tag, 0, len(keys))
			for _, k := range keys {
				out = append(out, ec2types.Tag{Key: aws.String(k), Value: aws.String(merged[k])})
			}
			return out
		}
		vpcID := f.nextIDLocked("vpc")
		f.vpcs[vpcID] = &ec2types.Vpc{
			VpcId:     aws.String(vpcID),
			CidrBlock: aws.String("10.98.0.0/26"),
			State:     ec2types.VpcStateAvailable,
			Tags:      rehTags(run + "-rehearsal-vpc"),
		}
		subID := f.nextIDLocked("subnet")
		f.subnets[subID] = &ec2types.Subnet{
			SubnetId:                    aws.String(subID),
			VpcId:                       aws.String(vpcID),
			CidrBlock:                   aws.String("10.98.0.0/28"),
			AvailabilityZone:            aws.String(az),
			MapPublicIpOnLaunch:         aws.Bool(false),
			AssignIpv6AddressOnCreation: aws.Bool(false),
			State:                       ec2types.SubnetStateAvailable,
			Tags:                        rehTags(run + "-rehearsal-subnet"),
		}
		sgID := f.nextIDLocked("sg")
		f.securityGroups[sgID] = &ec2types.SecurityGroup{
			GroupId:   aws.String(sgID),
			GroupName: aws.String(run + "-rehearsal-sg"),
			VpcId:     aws.String(vpcID),
			Tags:      rehTags(run + "-rehearsal-sg"),
		}
		res.Subnets = []string{subID}
		res.SecurityGroups = []string{sgID}
		res.VPCs = []string{vpcID}
		addOut("RehearsalVpcId", vpcID)
		addOut("RehearsalSubnetId", subID)
		addOut("RehearsalSecurityGroupId", sgID)
		return outputs, res
	}
	return outputs, res
}

func (f *fakeAWS) deleteStackResourcesLocked(stackName string) string {
	if f.failDeleteStacks[stackName] {
		return "Injected failure deleting stack " + stackName
	}
	if f.failDeleteStackOnce[stackName] {
		delete(f.failDeleteStackOnce, stackName)
		return "Transient failure deleting stack " + stackName
	}
	res := f.stackResources[stackName]
	if res == nil {
		return ""
	}
	for _, bname := range res.Buckets {
		if b := f.buckets[bname]; b != nil && (len(b.Versions) > 0 || len(b.DeleteMarkers) > 0 || len(b.Uploads) > 0) {
			return fmt.Sprintf("Bucket %s is not empty", bname)
		}
	}
	for _, cname := range res.ECSClusters {
		if len(f.ecsServices[cname]) > 0 {
			return fmt.Sprintf("ECS cluster %s still has active services", cname)
		}
		for _, task := range f.ecsTasks[cname] {
			if aws.ToString(task.Task.LastStatus) != "STOPPED" {
				return fmt.Sprintf("ECS cluster %s still has active tasks", cname)
			}
		}
	}
	stackENIs := make(map[string]bool, len(res.ENIs))
	for _, eid := range res.ENIs {
		stackENIs[eid] = true
	}
	for _, subID := range res.Subnets {
		for eid, eni := range f.enis {
			if aws.ToString(eni.SubnetId) == subID && !stackENIs[eid] {
				return fmt.Sprintf("Subnet %s still has external ENI %s", subID, eid)
			}
		}
	}
	for _, id := range res.ENIs {
		delete(f.enis, id)
	}
	for _, id := range res.NatGateways {
		delete(f.natGateways, id)
	}
	for _, id := range res.VpcEndpoints {
		delete(f.vpcEndpoints, id)
	}
	for _, id := range res.EIPs {
		delete(f.eips, id)
	}
	for _, id := range res.RouteTables {
		delete(f.routeTables, id)
	}
	for _, id := range res.Subnets {
		delete(f.subnets, id)
	}
	for _, id := range res.SecurityGroups {
		delete(f.securityGroups, id)
	}
	for _, id := range res.IGWs {
		delete(f.igws, id)
	}
	for _, id := range res.VPCs {
		delete(f.vpcs, id)
	}
	for _, b := range res.Buckets {
		delete(f.buckets, b)
	}
	for _, r := range res.Roles {
		delete(f.iamRoles, r)
	}
	for _, p := range res.Policies {
		delete(f.iamPolicies, p)
	}
	for _, lg := range res.LogGroups {
		delete(f.logGroups, lg)
	}
	for _, c := range res.ECSClusters {
		delete(f.ecsClusters, c)
	}
	return ""
}

func (f *fakeAWS) autoFireIfRehearsal(ctx context.Context, name string, target *schedtypes.Target) {
	if !f.autoFireRehearsalSchedule || !strings.HasSuffix(name, "-expiry-rehearsal") || target == nil {
		return
	}
	arn := aws.ToString(target.Arn)
	idx := strings.LastIndexByte(arn, ':')
	if idx < 0 {
		return
	}
	fnName := arn[idx+1:]
	_, _ = f.invokePackagedLambda(ctx, fnName, []byte(aws.ToString(target.Input)))
}

var _ SchedulerAPI = (*fakeAWS)(nil)

func (f *fakeAWS) CreateSchedule(ctx context.Context, in *scheduler.CreateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error) {
	f.mu.Lock()
	name := aws.ToString(in.Name)
	f.recordLocked("scheduler", "create_schedule", name)
	group := aws.ToString(in.GroupName)
	if group == "" {
		group = DefaultScheduleGroup
	}
	if _, exists := f.schedules[name]; exists {
		f.mu.Unlock()
		return nil, apiErr("ConflictException", "Schedule "+name+" exists", "CreateSchedule")
	}
	f.schedules[name] = &fakeSchedule{
		Name:               name,
		GroupName:          group,
		ScheduleExpression: aws.ToString(in.ScheduleExpression),
		StartDate:          in.StartDate,
		State:              in.State,
		Target:             in.Target,
	}
	if in.Target != nil {
		f.lastScheduleInput[name] = aws.ToString(in.Target.Input)
	}
	target := in.Target
	f.mu.Unlock()

	f.autoFireIfRehearsal(ctx, name, target)
	return &scheduler.CreateScheduleOutput{
		ScheduleArn: aws.String(fmt.Sprintf("arn:aws:scheduler:%s:%s:schedule/%s/%s", Region, f.account, group, name)),
	}, nil
}

func (f *fakeAWS) UpdateSchedule(ctx context.Context, in *scheduler.UpdateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.UpdateScheduleOutput, error) {
	f.mu.Lock()
	name := aws.ToString(in.Name)
	f.recordLocked("scheduler", "update_schedule", name)
	group := aws.ToString(in.GroupName)
	if group == "" {
		group = DefaultScheduleGroup
	}
	f.schedules[name] = &fakeSchedule{
		Name:               name,
		GroupName:          group,
		ScheduleExpression: aws.ToString(in.ScheduleExpression),
		StartDate:          in.StartDate,
		State:              in.State,
		Target:             in.Target,
	}
	if in.Target != nil {
		f.lastScheduleInput[name] = aws.ToString(in.Target.Input)
	}
	target := in.Target
	f.mu.Unlock()

	f.autoFireIfRehearsal(ctx, name, target)
	return &scheduler.UpdateScheduleOutput{
		ScheduleArn: aws.String(fmt.Sprintf("arn:aws:scheduler:%s:%s:schedule/%s/%s", Region, f.account, group, name)),
	}, nil
}

func (f *fakeAWS) GetSchedule(_ context.Context, in *scheduler.GetScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.GetScheduleOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Name)
	f.recordLocked("scheduler", "get_schedule", name)
	group := aws.ToString(in.GroupName)
	if group == "" {
		group = DefaultScheduleGroup
	}
	item := f.schedules[name]
	if item == nil || item.GroupName != group {
		return nil, apiErr("ResourceNotFoundException", name, "GetSchedule")
	}
	return &scheduler.GetScheduleOutput{
		Name:               aws.String(item.Name),
		GroupName:          aws.String(item.GroupName),
		ScheduleExpression: aws.String(item.ScheduleExpression),
		StartDate:          item.StartDate,
		State:              item.State,
		Target:             item.Target,
	}, nil
}

func (f *fakeAWS) ListSchedules(_ context.Context, in *scheduler.ListSchedulesInput, _ ...func(*scheduler.Options)) (*scheduler.ListSchedulesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("scheduler", "list_schedules", aws.ToString(in.NamePrefix))
	prefix := aws.ToString(in.NamePrefix)
	group := aws.ToString(in.GroupName)
	if group == "" {
		group = DefaultScheduleGroup
	}
	var out []schedtypes.ScheduleSummary
	for name, item := range f.schedules {
		if item.GroupName == group && (prefix == "" || strings.HasPrefix(name, prefix)) {
			state := item.State
			if state == "" {
				state = schedtypes.ScheduleStateEnabled
			}
			out = append(out, schedtypes.ScheduleSummary{
				Name:      aws.String(name),
				GroupName: aws.String(item.GroupName),
				State:     state,
			})
		}
	}
	return &scheduler.ListSchedulesOutput{Schedules: out}, nil
}

func (f *fakeAWS) DeleteSchedule(_ context.Context, in *scheduler.DeleteScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.DeleteScheduleOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Name)
	f.recordLocked("scheduler", "delete_schedule", name)
	group := aws.ToString(in.GroupName)
	if group == "" {
		group = DefaultScheduleGroup
	}
	item := f.schedules[name]
	if item == nil || item.GroupName != group {
		return nil, apiErr("ResourceNotFoundException", name, "DeleteSchedule")
	}
	delete(f.schedules, name)
	return &scheduler.DeleteScheduleOutput{}, nil
}
