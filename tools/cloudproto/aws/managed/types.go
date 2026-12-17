package managed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

const (
	IAMManagedPolicyMaxChars  = 6144
	HostCapMaxHosts           = 2
	HostCapPrefixLen          = 28
	HostCapReservationCount   = 9
	HostCapPurposeTag         = "host-subnet-ip-reservation"
	MinTaskSubnetIPs          = 4
	MinTmpfsMiB               = 128
	MaxScaleInAfter           = 60
	ExpectedPCR8ServiceName   = "ecs.amazonaws.com"
	ExpectedIsolationMode     = ecstypes.IsolationModeConfidentialSandbox
	ExpectedAttestationStatus = ecstypes.AttestationPolicyStatusConfigured

	ELFClass64  = byte(2)
	ELFData2LSB = byte(1)
	EMX86_64    = uint16(62)
	EMAArch64   = uint16(183)
	PTInterp    = uint32(3)
)

var (
	RequiredArtifacts = []string{"relay", "cloudguest", "recipient", "ca-certificates.crt"}
	RequiredELFBins   = []string{"relay", "cloudguest", "recipient"}
	RequiredSLRs      = []string{"AWSServiceRoleForECS", "AWSServiceRoleForECSCompute"}

	DefaultGravitonInstanceTypes = []string{
		"m6g.large",
		"c6g.large",
		"m7g.large",
		"c7g.large",
		"m6g.xlarge",
		"c6g.xlarge",
		"m7g.xlarge",
		"c7g.xlarge",
	}

	ErrManaged      = errors.New("managed")
	ErrValidation   = errors.New("validation")
	ErrPrerequisite = errors.New("prerequisite")
	ErrHostCap      = errors.New("host cap")
	ErrGenpolicy    = errors.New("genpolicy")
	ErrLaunch       = errors.New("launch")
	ErrCleanup      = errors.New("cleanup")
)

type managedError struct {
	kind  error
	msg   string
	cause error
}

func (e *managedError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.kind.Error(), e.msg, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.kind.Error(), e.msg)
}

func (e *managedError) Unwrap() []error {
	if e.kind == ErrManaged {
		if e.cause != nil {
			return []error{ErrManaged, e.cause}
		}
		return []error{ErrManaged}
	}
	if e.cause != nil {
		return []error{e.kind, ErrManaged, e.cause}
	}
	return []error{e.kind, ErrManaged}
}

func errf(kind error, format string, args ...any) error {
	return &managedError{kind: kind, msg: fmt.Sprintf(format, args...)}
}

func wrapf(kind error, cause error, format string, args ...any) error {
	return &managedError{kind: kind, msg: fmt.Sprintf(format, args...), cause: cause}
}

type NetworkSpec struct {
	VpcID         string
	HostSubnet    string
	TaskSubnet    string
	SecurityGroup string
}

type HostCapState struct {
	HostSubnetID      string
	AvailabilityZone  string
	CIDRBlock         string
	ReservationENIIDs []string
	AvailableIPs      int
}

type SelectedInstanceType struct {
	InstanceType string
	VCPUs        int32
	MemoryMiB    int64
}

type PreparedVault struct {
	Vault                string
	IssuerHex            string
	TaskRoleName         string
	TaskRoleARN          string
	TaskDefinitionFamily string
	TaskDefinitionARN    string
	ImageRef             string
	PCR17                string
	AttestationPolicyB64 string
	TaskBoundaryName     string
	TaskBoundaryARN      string
}

type CreateResult struct {
	AccountID        string
	Region           string
	StackName        string
	Cluster          string
	CapacityProvider string
	RepositoryURI    string
	ReaderImage      string
	PauseImage       string
	InstanceType     string
	AvailabilityZone string
	ReservationENIs  []string
}

type TaskDefinitionFailure struct {
	ARN    string `json:"arn"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

type TaskDefinitionCleanupEvidence struct {
	FamiliesChecked           []string                `json:"families_checked"`
	Deregistered              []string                `json:"deregistered"`
	DeleteRequested           []string                `json:"delete_requested"`
	DeleteInProgressSeen      []string                `json:"delete_in_progress_seen"`
	DeleteInProgressRemaining []string                `json:"delete_in_progress_remaining"`
	RemainingActive           []string                `json:"remaining_active"`
	RemainingInactive         []string                `json:"remaining_inactive"`
	Failures                  []TaskDefinitionFailure `json:"failures"`
}

type ReservationRetirementResult struct {
	Retired string `json:"retired"`
}

type RetirementRehearsalConfig struct {
	LambdaClient     LambdaAPI
	FunctionName     string
	ReservationEvent func(taskARN string) ([]byte, error)
	WaitForHosts     func(ctx context.Context, expected int) error
}

type CommandSpec struct {
	Argv  []string
	Dir   string
	Env   map[string]string
	Stdin string
}

type CommandResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

type CommandRunner interface {
	Run(ctx context.Context, spec CommandSpec) (CommandResult, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, spec CommandSpec) (CommandResult, error) {
	if len(spec.Argv) == 0 {
		return CommandResult{}, errf(ErrValidation, "command argv cannot be empty")
	}
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Dir
	if len(spec.Env) > 0 {
		env := os.Environ()
		for k, v := range spec.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	if spec.Stdin != "" {
		cmd.Stdin = strings.NewReader(spec.Stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := CommandResult{Stdout: stdout.String(), Stderr: stderr.String()}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return res, err
	}
	return res, nil
}
