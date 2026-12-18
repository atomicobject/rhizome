package direct

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const (
	MaxHosts              = 2
	ControlPageMiB        = 2
	VsockDMBMiB           = 16
	BasePCIESlots         = 4
	DefaultGuestMemMiB    = 1024
	DefaultGuestVCPUCount = 1
	HostAgentRemotePath   = "/usr/local/lib/rhizome-direct/hostagent"
)

var (
	RequiredNetworkKeys           = []string{"HostSubnet", "TaskSubnet", "SecurityGroup", "VpcId"}
	DefaultCandidateInstanceTypes = []string{"m6g.large", "c6g.large"}

	ErrDirect          = errors.New("direct error")
	ErrPreflight       = errors.New("direct preflight error")
	ErrCapacity        = errors.New("direct capacity error")
	ErrUnconfirmedBoot = errors.New("sandbox boot reservation retained")
	ErrHostUnavailable = errors.New("direct host unavailable")
	ErrCleanup         = errors.New("direct cleanup error")
	ErrInvalid         = errors.New("direct invalid argument")
	ErrNotFound        = errors.New("direct record not found")

	runIDRe    = regexp.MustCompile(`^rzm-[0-9a-f]{12}$`)
	accountRe  = regexp.MustCompile(`^[0-9]{12}$`)
	bucketRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	vaultRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	lowerHexRe = regexp.MustCompile(`^[0-9a-f]{2,}$`)
	hex64Re    = regexp.MustCompile(`^[0-9a-f]{64}$`)

	activeEC2States = map[string]bool{
		"pending": true,
		"running": true,
	}
	capEC2States = map[string]bool{
		"pending":       true,
		"running":       true,
		"stopping":      true,
		"stopped":       true,
		"shutting-down": true,
	}
	terminalLaunchErrorCodes = map[string]bool{
		"InsufficientInstanceCapacity":      true,
		"InsufficientFreeAddressesInSubnet": true,
		"Unsupported":                       true,
		"UnauthorizedOperation":             true,
		"InvalidParameterValue":             true,
		"InvalidParameterCombination":       true,
		"IdempotentParameterMismatch":       true,
		"VcpuLimitExceeded":                 true,
		"InstanceLimitExceeded":             true,
		"AuthFailure":                       true,
		"Blocked":                           true,
		"OptInRequired":                     true,
	}
	capacityLaunchErrorCodes = map[string]bool{
		"InsufficientInstanceCapacity":      true,
		"InsufficientFreeAddressesInSubnet": true,
		"InstanceLimitExceeded":             true,
		"VcpuLimitExceeded":                 true,
	}
)

type Error struct {
	Kind    error
	Message string
	Cause   error
}

func (e *Error) Error() string {
	return e.Message
}

func (e *Error) Unwrap() []error {
	errs := make([]error, 0, 3)
	if e.Kind != ErrInvalid && e.Kind != ErrNotFound {
		errs = append(errs, ErrDirect)
	}
	if e.Kind != nil {
		errs = append(errs, e.Kind)
	}
	if e.Cause != nil {
		errs = append(errs, e.Cause)
	}
	return errs
}

func newErr(kind error, cause error, format string, args ...any) error {
	return &Error{
		Kind:    kind,
		Message: fmt.Sprintf(format, args...),
		Cause:   cause,
	}
}

type SandboxState string

const (
	SandboxStateStarting SandboxState = "starting"
	SandboxStateRunning  SandboxState = "running"
	SandboxStateStopped  SandboxState = "stopped"
	SandboxStateLost     SandboxState = "lost"
)

type NetworkConfig struct {
	VpcID         string
	HostSubnet    string
	TaskSubnet    string
	SecurityGroup string
}

type ArtifactPaths struct {
	Relay                string
	Cloudguest           string
	Recipient            string
	CACertificates       string
	RelaySHA256          string
	CloudguestSHA256     string
	RecipientSHA256      string
	CACertificatesSHA256 string
}

type PreflightResult struct {
	AccountID          string
	Region             string
	AvailabilityZone   string
	HostSubnetCIDR     string
	InstanceType       string
	HostAMIID          string
	HostVCPUs          int
	HostMemoryMiB      int
	MempoolMiB         int
	MempoolSpec        string
	FirecrackerVersion string
	GuestKernelVersion string
}

type PendingLaunchRecord struct {
	ClientToken           string  `json:"client_token"`
	AvailabilityZone      string  `json:"availability_zone"`
	SubnetID              string  `json:"subnet_id"`
	InstanceType          string  `json:"instance_type"`
	ImageID               string  `json:"image_id"`
	LaunchTemplateID      string  `json:"launch_template_id"`
	LaunchTemplateVersion string  `json:"launch_template_version"`
	CreatedAtUTC          string  `json:"created_at_utc"`
	InstanceID            *string `json:"instance_id"`
	Status                string  `json:"status"`
}

type PreparedVaultRecord struct {
	Vault        string  `json:"vault"`
	IssuerHex    string  `json:"issuer_hex"`
	EIFS3Key     string  `json:"eif_s3_key"`
	EIFSHA256    string  `json:"eif_sha256"`
	EIFSize      int     `json:"eif_size"`
	PCR0         string  `json:"pcr0"`
	PCR1         string  `json:"pcr1"`
	PCR2         string  `json:"pcr2"`
	PCR6         *string `json:"pcr6"`
	MatchedFlags uint16  `json:"matched_flags"`
	Cmdline      string  `json:"cmdline"`
	MemSizeMiB   int     `json:"mem_size_mib"`
	VCPUCount    int     `json:"vcpu_count"`
}

type PoolE2EOptions struct {
	PolicySignerHex       string
	DeliveryGatePubKeyHex string
	BundleDigest          string
}

type PreparedPoolRecord struct {
	IssuerHex             string  `json:"issuer_hex"`
	PolicySignerHex       string  `json:"policy_signer_hex,omitempty"`
	DeliveryGatePubKeyHex string  `json:"delivery_gate_pubkey_hex,omitempty"`
	BundleDigest          string  `json:"bundle_digest,omitempty"`
	EIFS3Key              string  `json:"eif_s3_key"`
	EIFSHA256             string  `json:"eif_sha256"`
	EIFSize               int     `json:"eif_size"`
	PCR0                  string  `json:"pcr0"`
	PCR1                  string  `json:"pcr1"`
	PCR2                  string  `json:"pcr2"`
	PCR6                  *string `json:"pcr6"`
	MatchedFlags          uint16  `json:"matched_flags"`
	Cmdline               string  `json:"cmdline"`
	MemSizeMiB            int     `json:"mem_size_mib"`
	VCPUCount             int     `json:"vcpu_count"`
}

type SandboxRecord struct {
	Handle     string `json:"handle"`
	Vault      string `json:"vault"`
	IssuerHex  string `json:"issuer_hex"`
	HostID     string `json:"host_id"`
	EIFSHA256  string `json:"eif_sha256"`
	PCR0       string `json:"pcr0"`
	MemSizeMiB int    `json:"mem_size_mib"`
	VCPUCount  int    `json:"vcpu_count"`
	State      string `json:"state"`
	Pooled     bool   `json:"pooled"`
}

type HostRuntimeInfo struct {
	InstanceID             string `json:"instance_id"`
	MempoolMiB             int    `json:"mempool_mib"`
	CPUPoolTotal           int    `json:"cpu_pool_total"`
	PCIESlots              int    `json:"pcie_slots"`
	SupportedFlags         uint32 `json:"supported_flags"`
	CPUOvercommitSupported bool   `json:"cpu_overcommit_supported"`
}

type Ledger struct {
	Run                   string                          `json:"run"`
	Bucket                string                          `json:"bucket"`
	Region                string                          `json:"region"`
	StackName             string                          `json:"stack_name"`
	Created               bool                            `json:"created"`
	FloorCount            int                             `json:"floor_count"`
	LaunchSeq             int                             `json:"launch_seq"`
	AvailabilityZone      string                          `json:"availability_zone"`
	InstanceType          string                          `json:"instance_type"`
	HostAMIID             string                          `json:"host_ami_id"`
	HostVCPUs             int                             `json:"host_vcpus"`
	HostMemoryMiB         int                             `json:"host_memory_mib"`
	MempoolMiB            int                             `json:"mempool_mib"`
	LaunchTemplateID      string                          `json:"launch_template_id"`
	LaunchTemplateVersion string                          `json:"launch_template_version"`
	HostRoleARN           string                          `json:"host_role_arn"`
	Launches              map[string]*PendingLaunchRecord `json:"launches"`
	Prepared              map[string]PreparedVaultRecord  `json:"prepared"`
	PreparedPool          *PreparedPoolRecord             `json:"prepared_pool"`
	Sandboxes             map[string]*SandboxRecord       `json:"sandboxes"`
	HostRuntime           map[string]HostRuntimeInfo      `json:"host_runtime"`
}

type EmitFunc func(event string, fields map[string]any)

type STSClient interface {
	GetCallerIdentity(ctx context.Context, params *sts.GetCallerIdentityInput, optFns ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}

type S3Client interface {
	HeadBucket(ctx context.Context, params *s3.HeadBucketInput, optFns ...func(*s3.Options)) (*s3.HeadBucketOutput, error)
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	DeleteObjects(ctx context.Context, params *s3.DeleteObjectsInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error)
}

type EC2Client interface {
	DescribeSubnets(ctx context.Context, params *ec2.DescribeSubnetsInput, optFns ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error)
	DescribeRouteTables(ctx context.Context, params *ec2.DescribeRouteTablesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error)
	DescribeSecurityGroups(ctx context.Context, params *ec2.DescribeSecurityGroupsInput, optFns ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error)
	DescribeImages(ctx context.Context, params *ec2.DescribeImagesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error)
	DescribeInstanceTypeOfferings(ctx context.Context, params *ec2.DescribeInstanceTypeOfferingsInput, optFns ...func(*ec2.Options)) (*ec2.DescribeInstanceTypeOfferingsOutput, error)
	DescribeInstanceTypes(ctx context.Context, params *ec2.DescribeInstanceTypesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeInstanceTypesOutput, error)
	DescribeInstances(ctx context.Context, params *ec2.DescribeInstancesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error)
	RunInstances(ctx context.Context, params *ec2.RunInstancesInput, optFns ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error)
	TerminateInstances(ctx context.Context, params *ec2.TerminateInstancesInput, optFns ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error)
}

type SSMClient interface {
	GetParameter(ctx context.Context, params *ssm.GetParameterInput, optFns ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
	DescribeInstanceInformation(ctx context.Context, params *ssm.DescribeInstanceInformationInput, optFns ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error)
	SendCommand(ctx context.Context, params *ssm.SendCommandInput, optFns ...func(*ssm.Options)) (*ssm.SendCommandOutput, error)
	GetCommandInvocation(ctx context.Context, params *ssm.GetCommandInvocationInput, optFns ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error)
}

type CFNClient interface {
	DescribeStacks(ctx context.Context, params *cloudformation.DescribeStacksInput, optFns ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error)
	CreateStack(ctx context.Context, params *cloudformation.CreateStackInput, optFns ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error)
	DeleteStack(ctx context.Context, params *cloudformation.DeleteStackInput, optFns ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error)
}
