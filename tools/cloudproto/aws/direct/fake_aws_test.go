package direct

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

func makeAPIError(code, msg string, status int) error {
	apiErr := &smithy.GenericAPIError{Code: code, Message: msg}
	if status > 0 {
		return &smithyhttp.ResponseError{
			Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
			Err:      apiErr,
		}
	}
	return apiErr
}

func makeStaticARM64ELF(payload []byte, machine uint16, dynamic bool) []byte {
	const (
		phoff     = 64
		phentsize = 56
		phnum     = 1
	)
	hdr := make([]byte, 64)
	copy(hdr[0:4], []byte{0x7f, 'E', 'L', 'F'})
	hdr[4] = 2
	hdr[5] = 1
	hdr[6] = 1
	binary.LittleEndian.PutUint16(hdr[16:18], 2)
	binary.LittleEndian.PutUint16(hdr[18:20], machine)
	binary.LittleEndian.PutUint32(hdr[20:24], 1)
	binary.LittleEndian.PutUint64(hdr[24:32], 0x400000)
	binary.LittleEndian.PutUint64(hdr[32:40], phoff)
	binary.LittleEndian.PutUint16(hdr[52:54], 64)
	binary.LittleEndian.PutUint16(hdr[54:56], phentsize)
	binary.LittleEndian.PutUint16(hdr[56:58], phnum)

	phdr := make([]byte, phentsize)
	pType := uint32(1)
	if dynamic {
		pType = 3
	}
	binary.LittleEndian.PutUint32(phdr[0:4], pType)
	binary.LittleEndian.PutUint32(phdr[4:8], 5)
	binary.LittleEndian.PutUint64(phdr[16:24], 0x400000)
	binary.LittleEndian.PutUint64(phdr[24:32], 0x400000)
	binary.LittleEndian.PutUint64(phdr[32:40], uint64(len(payload)))
	binary.LittleEndian.PutUint64(phdr[40:48], uint64(len(payload)))
	binary.LittleEndian.PutUint64(phdr[48:56], 0x1000)

	out := make([]byte, 0, len(hdr)+len(phdr)+len(payload))
	out = append(out, hdr...)
	out = append(out, phdr...)
	out = append(out, payload...)
	return out
}

func makeARM64EFIKernel(payload []byte, machine uint16) []byte {
	dos := make([]byte, 0x80)
	dos[0], dos[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(dos[0x3c:0x40], 0x80)
	pe := make([]byte, 26)
	copy(pe[0:4], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(pe[4:6], machine)
	out := make([]byte, 0, len(dos)+len(pe)+len(payload))
	out = append(out, dos...)
	out = append(out, pe...)
	out = append(out, payload...)
	return out
}

func makeARM64KO(name string, includeDMB bool) []byte {
	extra := "plain\x00"
	if includeDMB {
		extra = "Enabled %lu-byte Virtio DMB (lockless bitmap)\x00"
	}
	return makeStaticARM64ELF([]byte(name+"\x00"+extra), 183, false)
}

type fakeLaunchTemplate struct {
	RunID        string
	ImageID      string
	InstanceType string
	SubnetID     string
	TemplateBody string
}

type fakeStackRecord struct {
	Stack        cfntypes.Stack
	TemplateBody string
	Parameters   []cfntypes.Parameter
	Capabilities []cfntypes.Capability
}

type fakeCommandResult struct {
	Status ssmtypes.CommandInvocationStatus
	Stdout string
	Stderr string
}

type fakeAWSState struct {
	mu sync.Mutex

	Run           string
	Bucket        string
	Region        string
	AccountID     string
	CallerARN     string
	VpcID         string
	HostSubnet    string
	TaskSubnet    string
	SecurityGroup string
	AZ            string

	Subnets        map[string]ec2types.Subnet
	RouteTables    []ec2types.RouteTable
	SecurityGroups map[string]ec2types.SecurityGroup
	SSMParameters  map[string]string
	Images         map[string]ec2types.Image
	Offerings      map[string]map[string]bool
	InstanceTypes  map[string]ec2types.InstanceTypeInfo

	Buckets          map[string]map[string][]byte
	Stacks           map[string]*fakeStackRecord
	LaunchTemplates  map[string]fakeLaunchTemplate
	Instances        map[string]*ec2types.Instance
	ClientTokens     map[string]string
	InstanceCounter  int
	CommandCounter   int
	Commands         map[string]fakeCommandResult
	SSMHistory       [][2]string
	HostSandboxes    map[string]map[string]map[string]any
	HostReadyPayload map[string]any

	DescribeInstancesHook func(in *ec2.DescribeInstancesInput) error
	RunInstancesHook      func(st *fakeAWSState, in *ec2.RunInstancesInput) (string, error)
	DeleteObjErrorKeys    map[string]bool
	FailDeleteStack       bool
	UnhealthyHandles      map[string]bool
}

func newFakeAWSState() *fakeAWSState {
	region := "us-east-1"
	run := "rzm-0123456789ab"
	bucket := "rhizome-test-bucket"
	account := "111122223333"
	vpcID := "vpc-0123456789abcdef0"
	hostSub := "subnet-01111111111111111"
	taskSub := "subnet-02222222222222222"
	sgID := "sg-03333333333333333"
	az := region + "a"

	return &fakeAWSState{
		Run:           run,
		Bucket:        bucket,
		Region:        region,
		AccountID:     account,
		CallerARN:     fmt.Sprintf("arn:aws:sts::%s:assumed-role/operator/test", account),
		VpcID:         vpcID,
		HostSubnet:    hostSub,
		TaskSubnet:    taskSub,
		SecurityGroup: sgID,
		AZ:            az,
		Subnets: map[string]ec2types.Subnet{
			hostSub: {
				SubnetId:                aws.String(hostSub),
				VpcId:                   aws.String(vpcID),
				CidrBlock:               aws.String("10.99.0.0/28"),
				AvailabilityZone:        aws.String(az),
				MapPublicIpOnLaunch:     aws.Bool(false),
				AvailableIpAddressCount: aws.Int32(2),
			},
			taskSub: {
				SubnetId:                aws.String(taskSub),
				VpcId:                   aws.String(vpcID),
				CidrBlock:               aws.String("10.99.1.0/24"),
				AvailabilityZone:        aws.String(az),
				MapPublicIpOnLaunch:     aws.Bool(false),
				AvailableIpAddressCount: aws.Int32(250),
			},
		},
		RouteTables: []ec2types.RouteTable{
			{
				RouteTableId: aws.String("rtb-01"),
				VpcId:        aws.String(vpcID),
				Associations: []ec2types.RouteTableAssociation{
					{SubnetId: aws.String(hostSub), Main: aws.Bool(false)},
				},
				Routes: []ec2types.Route{
					{DestinationCidrBlock: aws.String("10.99.0.0/16"), GatewayId: aws.String("local"), State: ec2types.RouteStateActive},
					{DestinationCidrBlock: aws.String("0.0.0.0/0"), NatGatewayId: aws.String("nat-0123456789abcdef0"), State: ec2types.RouteStateActive},
				},
			},
		},
		SecurityGroups: map[string]ec2types.SecurityGroup{
			sgID: {
				GroupId: aws.String(sgID),
				VpcId:   aws.String(vpcID),
			},
		},
		SSMParameters: map[string]string{
			eif.AL2023AMISSMParameter: "ami-0al2023k618arm64",
		},
		Images: map[string]ec2types.Image{
			"ami-0al2023k618arm64": {
				ImageId:            aws.String("ami-0al2023k618arm64"),
				Name:               aws.String("al2023-ami-2023.11.20261210.0-kernel-6.18-arm64"),
				Description:        aws.String("Amazon Linux 2023 AMI 6.18.65-133.195.amzn2023 arm64"),
				State:              ec2types.ImageStateAvailable,
				Architecture:       ec2types.ArchitectureValuesArm64,
				VirtualizationType: ec2types.VirtualizationTypeHvm,
			},
		},
		Offerings: map[string]map[string]bool{
			az: {"m6g.large": true, "c6g.large": true},
		},
		InstanceTypes: map[string]ec2types.InstanceTypeInfo{
			"m6g.large": {
				InstanceType:         ec2types.InstanceType("m6g.large"),
				NitroEnclavesSupport: ec2types.NitroEnclavesSupportSupported,
				BareMetal:            aws.Bool(false),
				ProcessorInfo:        &ec2types.ProcessorInfo{SupportedArchitectures: []ec2types.ArchitectureType{ec2types.ArchitectureTypeArm64}},
				VCpuInfo:             &ec2types.VCpuInfo{DefaultVCpus: aws.Int32(2)},
				MemoryInfo:           &ec2types.MemoryInfo{SizeInMiB: aws.Int64(8192)},
			},
			"c6g.large": {
				InstanceType:         ec2types.InstanceType("c6g.large"),
				NitroEnclavesSupport: ec2types.NitroEnclavesSupportSupported,
				BareMetal:            aws.Bool(false),
				ProcessorInfo:        &ec2types.ProcessorInfo{SupportedArchitectures: []ec2types.ArchitectureType{ec2types.ArchitectureTypeArm64}},
				VCpuInfo:             &ec2types.VCpuInfo{DefaultVCpus: aws.Int32(2)},
				MemoryInfo:           &ec2types.MemoryInfo{SizeInMiB: aws.Int64(4096)},
			},
		},
		Buckets:         map[string]map[string][]byte{bucket: {}},
		Stacks:          map[string]*fakeStackRecord{},
		LaunchTemplates: map[string]fakeLaunchTemplate{},
		Instances:       map[string]*ec2types.Instance{},
		ClientTokens:    map[string]string{},
		Commands:        map[string]fakeCommandResult{},
		HostSandboxes:   map[string]map[string]map[string]any{},
		HostReadyPayload: map[string]any{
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
			"supported_flags":          int(eif.SandboxBaseMatchedFlags),
			"cpu_overcommit_supported": false,
			"firecracker_version":      "Firecracker v1.18.0",
		},
		DeleteObjErrorKeys: map[string]bool{},
		UnhealthyHandles:   map[string]bool{},
	}
}

func (s *fakeAWSState) network() map[string]string {
	return map[string]string{
		"VpcId":         s.VpcID,
		"HostSubnet":    s.HostSubnet,
		"TaskSubnet":    s.TaskSubnet,
		"SecurityGroup": s.SecurityGroup,
	}
}

type fakeSTS struct{ s *fakeAWSState }

func (f *fakeSTS) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return &sts.GetCallerIdentityOutput{
		Account: aws.String(f.s.AccountID),
		Arn:     aws.String(f.s.CallerARN),
		UserId:  aws.String("AROAEXAMPLE:test"),
	}, nil
}

type fakeS3 struct{ s *fakeAWSState }

func (f *fakeS3) HeadBucket(_ context.Context, in *s3.HeadBucketInput, _ ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if _, ok := f.s.Buckets[aws.ToString(in.Bucket)]; !ok {
		return nil, makeAPIError("404", "Not Found", 404)
	}
	return &s3.HeadBucketOutput{}, nil
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	body, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	bkt, ok := f.s.Buckets[aws.ToString(in.Bucket)]
	if !ok {
		return nil, makeAPIError("NoSuchBucket", "no bucket", 404)
	}
	bkt[aws.ToString(in.Key)] = body
	sum := md5.Sum(body)
	return &s3.PutObjectOutput{ETag: aws.String(hex.EncodeToString(sum[:]))}, nil
}

func (f *fakeS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	bkt, ok := f.s.Buckets[aws.ToString(in.Bucket)]
	if !ok {
		return nil, makeAPIError("NoSuchBucket", "no bucket", 404)
	}
	prefix := aws.ToString(in.Prefix)
	var keys []string
	for k := range bkt {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	contents := make([]s3types.Object, 0, len(keys))
	for _, k := range keys {
		contents = append(contents, s3types.Object{
			Key:  aws.String(k),
			Size: aws.Int64(int64(len(bkt[k]))),
		})
	}
	return &s3.ListObjectsV2Output{Contents: contents, IsTruncated: aws.Bool(false)}, nil
}

func (f *fakeS3) DeleteObjects(_ context.Context, in *s3.DeleteObjectsInput, _ ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	bkt := f.s.Buckets[aws.ToString(in.Bucket)]
	var deleted []s3types.DeletedObject
	var errs []s3types.Error
	for _, obj := range in.Delete.Objects {
		k := aws.ToString(obj.Key)
		if f.s.DeleteObjErrorKeys[k] {
			errs = append(errs, s3types.Error{
				Key:     aws.String(k),
				Code:    aws.String("AccessDenied"),
				Message: aws.String("simulated failure"),
			})
		} else {
			delete(bkt, k)
			deleted = append(deleted, s3types.DeletedObject{Key: aws.String(k)})
		}
	}
	return &s3.DeleteObjectsOutput{Deleted: deleted, Errors: errs}, nil
}

type fakeEC2 struct{ s *fakeAWSState }

func (f *fakeEC2) DescribeSubnets(_ context.Context, in *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []ec2types.Subnet
	for _, sid := range in.SubnetIds {
		if sub, ok := f.s.Subnets[sid]; ok {
			cp := sub
			if sid == f.s.HostSubnet {
				var used int32
				for _, inst := range f.s.Instances {
					if aws.ToString(inst.SubnetId) == sid && instanceStateName(*inst) != "terminated" {
						used++
					}
				}
				avail := aws.ToInt32(sub.AvailableIpAddressCount) - used
				if avail < 0 {
					avail = 0
				}
				cp.AvailableIpAddressCount = aws.Int32(avail)
			}
			out = append(out, cp)
		}
	}
	return &ec2.DescribeSubnetsOutput{Subnets: out}, nil
}

func (f *fakeEC2) DescribeRouteTables(_ context.Context, _ *ec2.DescribeRouteTablesInput, _ ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	cp := make([]ec2types.RouteTable, len(f.s.RouteTables))
	copy(cp, f.s.RouteTables)
	return &ec2.DescribeRouteTablesOutput{RouteTables: cp}, nil
}

func (f *fakeEC2) DescribeSecurityGroups(_ context.Context, in *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []ec2types.SecurityGroup
	for _, g := range in.GroupIds {
		if sg, ok := f.s.SecurityGroups[g]; ok {
			out = append(out, sg)
		}
	}
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: out}, nil
}

func (f *fakeEC2) DescribeImages(_ context.Context, in *ec2.DescribeImagesInput, _ ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []ec2types.Image
	for _, id := range in.ImageIds {
		if img, ok := f.s.Images[id]; ok {
			out = append(out, img)
		}
	}
	return &ec2.DescribeImagesOutput{Images: out}, nil
}

func (f *fakeEC2) DescribeInstanceTypeOfferings(_ context.Context, in *ec2.DescribeInstanceTypeOfferingsInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceTypeOfferingsOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	loc := ""
	wanted := map[string]bool{}
	for _, flt := range in.Filters {
		switch aws.ToString(flt.Name) {
		case "location":
			if len(flt.Values) > 0 {
				loc = flt.Values[0]
			}
		case "instance-type":
			for _, v := range flt.Values {
				wanted[v] = true
			}
		}
	}
	var avail []string
	for it := range f.s.Offerings[loc] {
		if wanted[it] {
			avail = append(avail, it)
		}
	}
	sort.Strings(avail)
	out := make([]ec2types.InstanceTypeOffering, 0, len(avail))
	for _, it := range avail {
		out = append(out, ec2types.InstanceTypeOffering{
			InstanceType: ec2types.InstanceType(it),
			LocationType: in.LocationType,
			Location:     aws.String(loc),
		})
	}
	return &ec2.DescribeInstanceTypeOfferingsOutput{InstanceTypeOfferings: out}, nil
}

func (f *fakeEC2) DescribeInstanceTypes(_ context.Context, in *ec2.DescribeInstanceTypesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceTypesOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var out []ec2types.InstanceTypeInfo
	for _, it := range in.InstanceTypes {
		if info, ok := f.s.InstanceTypes[string(it)]; ok {
			out = append(out, info)
		}
	}
	return &ec2.DescribeInstanceTypesOutput{InstanceTypes: out}, nil
}

func (f *fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	f.s.mu.Lock()
	hook := f.s.DescribeInstancesHook
	f.s.mu.Unlock()
	if hook != nil {
		if err := hook(in); err != nil {
			return nil, err
		}
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	idFilter := map[string]bool{}
	for _, id := range in.InstanceIds {
		idFilter[id] = true
	}
	var results []ec2types.Instance
	for iid, inst := range f.s.Instances {
		if len(idFilter) > 0 && !idFilter[iid] {
			continue
		}
		if len(in.Filters) > 0 {
			tags := instanceTags(*inst)
			matched := true
			for _, flt := range in.Filters {
				name := aws.ToString(flt.Name)
				if strings.HasPrefix(name, "tag:") {
					key := strings.TrimPrefix(name, "tag:")
					val := tags[key]
					ok := false
					for _, want := range flt.Values {
						if val == want {
							ok = true
							break
						}
					}
					if !ok {
						matched = false
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		results = append(results, *inst)
	}
	if len(results) == 0 {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{
		Reservations: []ec2types.Reservation{{Instances: results}},
	}, nil
}

func (f *fakeEC2) createInstanceLocked(token string, lt *ec2types.LaunchTemplateSpecification, placement *ec2types.Placement) ec2types.Instance {
	ltData := f.s.LaunchTemplates[aws.ToString(lt.LaunchTemplateId)]
	f.s.InstanceCounter++
	iid := fmt.Sprintf("i-%017x", f.s.InstanceCounter)
	inst := &ec2types.Instance{
		InstanceId:   aws.String(iid),
		ClientToken:  aws.String(token),
		ImageId:      aws.String(ltData.ImageID),
		InstanceType: ec2types.InstanceType(ltData.InstanceType),
		VpcId:        aws.String(f.s.VpcID),
		SubnetId:     aws.String(ltData.SubnetID),
		Placement:    &ec2types.Placement{AvailabilityZone: placement.AvailabilityZone},
		State:        &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
		Tags: []ec2types.Tag{
			{Key: aws.String("Name"), Value: aws.String(ltData.RunID + "-direct-host")},
			{Key: aws.String("RunId"), Value: aws.String(ltData.RunID)},
			{Key: aws.String("RhizomeComponent"), Value: aws.String("direct-host")},
		},
	}
	f.s.Instances[iid] = inst
	f.s.ClientTokens[token] = iid
	f.s.HostSandboxes[iid] = map[string]map[string]any{}
	return *inst
}

func (f *fakeEC2) RunInstances(_ context.Context, in *ec2.RunInstancesInput, _ ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error) {
	f.s.mu.Lock()
	hook := f.s.RunInstancesHook
	f.s.mu.Unlock()
	if hook != nil {
		outcome, err := hook(f.s, in)
		if err != nil {
			return nil, err
		}
		switch outcome {
		case "create_then_fail":
			f.s.mu.Lock()
			f.createInstanceLocked(aws.ToString(in.ClientToken), in.LaunchTemplate, in.Placement)
			f.s.mu.Unlock()
			return nil, errors.New("simulated lost RunInstances response after AWS created instance")
		case "fail_without_create":
			return nil, errors.New("simulated timeout before AWS received RunInstances")
		}
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	token := aws.ToString(in.ClientToken)
	if iid, exists := f.s.ClientTokens[token]; exists {
		return &ec2.RunInstancesOutput{Instances: []ec2types.Instance{*f.s.Instances[iid]}}, nil
	}
	inst := f.createInstanceLocked(token, in.LaunchTemplate, in.Placement)
	return &ec2.RunInstancesOutput{Instances: []ec2types.Instance{inst}}, nil
}

func (f *fakeEC2) TerminateInstances(_ context.Context, in *ec2.TerminateInstancesInput, _ ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	var changes []ec2types.InstanceStateChange
	for _, iid := range in.InstanceIds {
		inst := f.s.Instances[iid]
		prev := inst.State.Name
		inst.State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated}
		delete(f.s.HostSandboxes, iid)
		changes = append(changes, ec2types.InstanceStateChange{
			InstanceId:    aws.String(iid),
			PreviousState: &ec2types.InstanceState{Name: prev},
			CurrentState:  &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated},
		})
	}
	return &ec2.TerminateInstancesOutput{TerminatingInstances: changes}, nil
}

type fakeSSM struct{ s *fakeAWSState }

var (
	reHandle = regexp.MustCompile(`--handle\s+(\S+)`)
	reVault  = regexp.MustCompile(`--vault\s+(\S+)`)
)

func (f *fakeSSM) GetParameter(_ context.Context, in *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	name := aws.ToString(in.Name)
	val, ok := f.s.SSMParameters[name]
	if !ok {
		return nil, makeAPIError("ParameterNotFound", name+" not found", 400)
	}
	return &ssm.GetParameterOutput{
		Parameter: &ssmtypes.Parameter{Name: aws.String(name), Value: aws.String(val)},
	}, nil
}

func (f *fakeSSM) DescribeInstanceInformation(_ context.Context, in *ssm.DescribeInstanceInformationInput, _ ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	ids := map[string]bool{}
	for _, flt := range in.Filters {
		if aws.ToString(flt.Key) == "InstanceIds" {
			for _, v := range flt.Values {
				ids[v] = true
			}
		}
	}
	var out []ssmtypes.InstanceInformation
	for iid := range ids {
		if inst, ok := f.s.Instances[iid]; ok && instanceStateName(*inst) == "running" {
			out = append(out, ssmtypes.InstanceInformation{
				InstanceId: aws.String(iid),
				PingStatus: ssmtypes.PingStatusOnline,
			})
		}
	}
	return &ssm.DescribeInstanceInformationOutput{InstanceInformationList: out}, nil
}

func (f *fakeSSM) SendCommand(_ context.Context, in *ssm.SendCommandInput, _ ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	f.s.CommandCounter++
	cmdID := fmt.Sprintf("cmd-%08d", f.s.CommandCounter)
	command := in.Parameters["commands"][0]
	for _, iid := range in.InstanceIds {
		f.s.SSMHistory = append(f.s.SSMHistory, [2]string{iid, command})
		inst, ok := f.s.Instances[iid]
		if !ok || instanceStateName(*inst) != "running" {
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusFailed,
				Stderr: "instance not running",
			}
			continue
		}
		switch {
		case strings.Contains(command, "ready.json"):
			b, _ := json.Marshal(f.s.HostReadyPayload)
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusSuccess,
				Stdout: string(b),
			}
		case strings.Contains(command, HostAgentRemotePath+" start-pooled "):
			mh := reHandle.FindStringSubmatch(command)
			handle := strings.Trim(mh[1], "'\"")
			if f.s.HostSandboxes[iid] == nil {
				f.s.HostSandboxes[iid] = map[string]map[string]any{}
			}
			f.s.HostSandboxes[iid][handle] = map[string]any{"pooled": true, "cmd": command}
			b, _ := json.Marshal(map[string]any{"ok": true, "handle": handle})
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusSuccess,
				Stdout: string(b),
			}
		case strings.Contains(command, HostAgentRemotePath+" start "):
			mh := reHandle.FindStringSubmatch(command)
			mv := reVault.FindStringSubmatch(command)
			handle := strings.Trim(mh[1], "'\"")
			vault := strings.Trim(mv[1], "'\"")
			if f.s.HostSandboxes[iid] == nil {
				f.s.HostSandboxes[iid] = map[string]map[string]any{}
			}
			f.s.HostSandboxes[iid][handle] = map[string]any{"vault": vault, "cmd": command}
			b, _ := json.Marshal(map[string]any{"ok": true, "handle": handle})
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusSuccess,
				Stdout: string(b),
			}
		case strings.Contains(command, HostAgentRemotePath+" stop "):
			mh := reHandle.FindStringSubmatch(command)
			handle := strings.Trim(mh[1], "'\"")
			delete(f.s.HostSandboxes[iid], handle)
			b, _ := json.Marshal(map[string]any{"ok": true, "handle": handle})
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusSuccess,
				Stdout: string(b),
			}
		case strings.Contains(command, HostAgentRemotePath+" health "):
			mh := reHandle.FindStringSubmatch(command)
			handle := strings.Trim(mh[1], "'\"")
			_, present := f.s.HostSandboxes[iid][handle]
			alive := present && !f.s.UnhealthyHandles[handle]
			b, _ := json.Marshal(map[string]any{"healthy": alive, "handle": handle})
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusSuccess,
				Stdout: string(b),
			}
		default:
			f.s.Commands[cmdID+"|"+iid] = fakeCommandResult{
				Status: ssmtypes.CommandInvocationStatusFailed,
				Stderr: "unexpected command: " + command,
			}
		}
	}
	return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: aws.String(cmdID)}}, nil
}

func (f *fakeSSM) GetCommandInvocation(_ context.Context, in *ssm.GetCommandInvocationInput, _ ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	res := f.s.Commands[aws.ToString(in.CommandId)+"|"+aws.ToString(in.InstanceId)]
	return &ssm.GetCommandInvocationOutput{
		Status:                res.Status,
		StandardOutputContent: aws.String(res.Stdout),
		StandardErrorContent:  aws.String(res.Stderr),
	}, nil
}

type fakeCFN struct{ s *fakeAWSState }

func (f *fakeCFN) DescribeStacks(_ context.Context, in *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	name := aws.ToString(in.StackName)
	rec, ok := f.s.Stacks[name]
	if !ok {
		return nil, makeAPIError("ValidationError", fmt.Sprintf("Stack with id %s does not exist", name), 400)
	}
	return &cloudformation.DescribeStacksOutput{Stacks: []cfntypes.Stack{rec.Stack}}, nil
}

func (f *fakeCFN) CreateStack(_ context.Context, in *cloudformation.CreateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	p := map[string]string{}
	for _, item := range in.Parameters {
		p[aws.ToString(item.ParameterKey)] = aws.ToString(item.ParameterValue)
	}
	name := aws.ToString(in.StackName)
	sum := sha256.Sum256([]byte(name))
	ltID := "lt-" + hex.EncodeToString(sum[:])[:17]
	f.s.LaunchTemplates[ltID] = fakeLaunchTemplate{
		RunID:        p["RunId"],
		ImageID:      p["HostAmiId"],
		InstanceType: p["InstanceType"],
		SubnetID:     p["HostSubnetId"],
		TemplateBody: aws.ToString(in.TemplateBody),
	}
	f.s.Stacks[name] = &fakeStackRecord{
		TemplateBody: aws.ToString(in.TemplateBody),
		Parameters:   in.Parameters,
		Capabilities: in.Capabilities,
		Stack: cfntypes.Stack{
			StackName:   aws.String(name),
			StackStatus: cfntypes.StackStatusCreateComplete,
			Tags:        in.Tags,
			Outputs: []cfntypes.Output{
				{OutputKey: aws.String("HostRoleArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s-direct-host-role", f.s.AccountID, p["RunId"]))},
				{OutputKey: aws.String("HostInstanceProfileArn"), OutputValue: aws.String(fmt.Sprintf("arn:aws:iam::%s:instance-profile/%s-direct-host-profile", f.s.AccountID, p["RunId"]))},
				{OutputKey: aws.String("LaunchTemplateId"), OutputValue: aws.String(ltID)},
				{OutputKey: aws.String("LaunchTemplateVersion"), OutputValue: aws.String("1")},
			},
		},
	}
	return &cloudformation.CreateStackOutput{
		StackId: aws.String(fmt.Sprintf("arn:aws:cloudformation:%s:%s:stack/%s/1", f.s.Region, f.s.AccountID, name)),
	}, nil
}

func (f *fakeCFN) DeleteStack(_ context.Context, in *cloudformation.DeleteStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error) {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if f.s.FailDeleteStack {
		return nil, makeAPIError("ValidationError", "simulated stack delete failure", 400)
	}
	delete(f.s.Stacks, aws.ToString(in.StackName))
	return &cloudformation.DeleteStackOutput{}, nil
}

type offlineFixture struct {
	TmpDir       string
	ArtifactsDir string
	KernelAssets eif.GuestKernelAssets
	FCTgz        string
	FCSHA        string
	GuestInit    string
	HostAgent    string
	State        *fakeAWSState
}

func newOfflineFixture(t *testing.T) *offlineFixture {
	t.Helper()
	tmp := t.TempDir()
	artifacts := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(artifacts, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite := func(p string, b []byte) {
		if err := os.WriteFile(p, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(artifacts, "relay"), makeStaticARM64ELF([]byte("relay-bin"), 183, false))
	mustWrite(filepath.Join(artifacts, "cloudguest"), makeStaticARM64ELF([]byte("cloudguest-bin"), 183, false))
	mustWrite(filepath.Join(artifacts, "recipient"), makeStaticARM64ELF([]byte("recipient-bin"), 183, false))
	mustWrite(filepath.Join(artifacts, "ca-certificates.crt"), []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"))

	kdir := filepath.Join(tmp, "kernel")
	mdir := filepath.Join(kdir, "modules")
	if err := os.MkdirAll(mdir, 0o755); err != nil {
		t.Fatal(err)
	}
	kPath := filepath.Join(kdir, "vmlinuz")
	mustWrite(kPath, makeARM64EFIKernel([]byte("al2023-6.18-dmb-nsm"), 0xAA64))
	mods := make(map[string]string, len(eif.RequiredGuestModules))
	for _, spec := range eif.RequiredGuestModules {
		p := filepath.Join(mdir, spec.Name)
		mustWrite(p, makeARM64KO(spec.Name, true))
		mods[spec.Name] = p
	}
	kernelAssets := eif.GuestKernelAssets{
		KernelPath:    kPath,
		Modules:       mods,
		KernelVersion: eif.AL2023KernelVersion,
	}

	fcTgz := filepath.Join(tmp, "firecracker-v1.18.0-aarch64.tgz")
	mustWrite(fcTgz, []byte("synthetic-firecracker-v1.18.0-arm64-tarball"))
	fcSHA, _ := eif.SHA256File(fcTgz)

	guestInit := filepath.Join(tmp, "guestinit")
	mustWrite(guestInit, makeStaticARM64ELF([]byte("guestinit-bin"), 183, false))

	hostAgent := filepath.Join(tmp, "hostagent")
	mustWrite(hostAgent, makeStaticARM64ELF([]byte("hostagent-bin"), 183, false))

	return &offlineFixture{
		TmpDir:       tmp,
		ArtifactsDir: artifacts,
		KernelAssets: kernelAssets,
		FCTgz:        fcTgz,
		FCSHA:        fcSHA,
		GuestInit:    guestInit,
		HostAgent:    hostAgent,
		State:        newFakeAWSState(),
	}
}

func (f *offlineFixture) makeDirect(t *testing.T, extra ...Option) *Direct {
	t.Helper()
	ka := f.KernelAssets
	opts := []Option{
		WithStateDir(filepath.Join(f.TmpDir, "state")),
		WithCacheDir(filepath.Join(f.TmpDir, "cache")),
		WithKernelAssets(&ka),
		WithFirecrackerTarball(f.FCTgz, f.FCSHA),
		WithGuestInitBin(f.GuestInit),
		WithHostAgentBin(f.HostAgent),
		WithPollInterval(0),
		WithTimeouts(5*1e9, 5*1e9, 5*1e9, 5*1e9),
		WithClients(&fakeSTS{f.State}, &fakeS3{f.State}, &fakeEC2{f.State}, &fakeSSM{f.State}, &fakeCFN{f.State}),
	}
	opts = append(opts, extra...)
	d, err := New(aws.Config{Region: f.State.Region}, f.State.Run, f.State.AccountID, f.State.Bucket, f.State.network(), f.ArtifactsDir, opts...)
	if err != nil {
		t.Fatalf("direct.New failed: %v", err)
	}
	return d
}
