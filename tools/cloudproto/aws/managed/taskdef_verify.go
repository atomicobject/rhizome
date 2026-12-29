package managed

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func VerifyReaderTaskDefinition(
	td *ecstypes.TaskDefinition,
	vault, issuerHex, bucket, region string,
	minTmpfsMiB int32,
	requireAttestationPolicy bool,
) error {
	if td == nil {
		return errf(ErrLaunch, "reader task definition is nil")
	}
	if td.NetworkMode != ecstypes.NetworkModeAwsvpc {
		return errf(ErrLaunch, "reader task definition must use awsvpc networkMode")
	}
	if !slices.Contains(td.RequiresCompatibilities, ecstypes.CompatibilityManagedInstances) {
		return errf(ErrLaunch, "reader task definition must require MANAGED_INSTANCES")
	}
	if td.RuntimePlatform == nil ||
		td.RuntimePlatform.CpuArchitecture != ecstypes.CPUArchitectureArm64 ||
		td.RuntimePlatform.OperatingSystemFamily != ecstypes.OSFamilyLinux {
		return errf(ErrLaunch, "reader task definition must target LINUX/ARM64")
	}
	if len(td.Volumes) > 0 {
		return errf(ErrLaunch, "reader task definition must not mount host or persistent volumes")
	}
	if len(td.ContainerDefinitions) != 1 {
		return errf(ErrLaunch, "reader task definition must have exactly 1 container, got %d", len(td.ContainerDefinitions))
	}
	c := td.ContainerDefinitions[0]
	image := aws.ToString(c.Image)
	idx := strings.LastIndex(image, "@sha256:")
	if idx < 0 || !digestRE.MatchString("sha256:"+image[idx+len("@sha256:"):]) {
		return errf(ErrLaunch, "reader container image must be pinned by sha256 digest, got %q", image)
	}
	if !slices.Equal(c.EntryPoint, []string{"/relay"}) {
		return errf(ErrLaunch, "reader container entryPoint must be ['/relay'], got %v", c.EntryPoint)
	}
	expectedCmd := []string{"--vault", vault, "--issuer", issuerHex, "--bucket", bucket, "--region", region}
	if !slices.Equal(c.Command, expectedCmd) {
		return errf(ErrLaunch, "reader container command mismatch: expected %v, got %v", expectedCmd, c.Command)
	}
	if !aws.ToBool(c.ReadonlyRootFilesystem) {
		return errf(ErrLaunch, "reader container must enforce readonlyRootFilesystem=True")
	}
	if aws.ToBool(c.Privileged) {
		return errf(ErrLaunch, "reader container cannot be privileged")
	}
	if c.LogConfiguration != nil {
		return errf(ErrLaunch, "reader container must not configure parent logConfiguration")
	}

	envMap := make(map[string]string, len(c.Environment))
	for _, item := range c.Environment {
		if item.Name != nil && item.Value != nil {
			envMap[aws.ToString(item.Name)] = aws.ToString(item.Value)
		}
	}
	tmpdir := envMap["TMPDIR"]
	if !strings.HasPrefix(tmpdir, "/") {
		return errf(ErrLaunch, "guest TMPDIR must be an absolute path, got %q", tmpdir)
	}
	normalizedTmpdir := path.Clean(tmpdir)
	var tmpfsMounts []ecstypes.Tmpfs
	if c.LinuxParameters != nil {
		tmpfsMounts = c.LinuxParameters.Tmpfs
	}
	var matchedMount *ecstypes.Tmpfs
	for i := range tmpfsMounts {
		if path.Clean(aws.ToString(tmpfsMounts[i].ContainerPath)) == normalizedTmpdir {
			matchedMount = &tmpfsMounts[i]
			break
		}
	}
	if matchedMount == nil {
		return errf(ErrLaunch, "guest TMPDIR %q has no matching tmpfs mount", normalizedTmpdir)
	}
	if matchedMount.Size < minTmpfsMiB {
		return errf(ErrLaunch, "guest TMPDIR tmpfs size must be >= %d MiB, got %d", minTmpfsMiB, matchedMount.Size)
	}
	opts := make(map[string]struct{}, len(matchedMount.MountOptions))
	for _, opt := range matchedMount.MountOptions {
		opts[opt] = struct{}{}
	}
	if _, hasRO := opts["ro"]; hasRO {
		return errf(ErrLaunch, "guest TMPDIR tmpfs cannot be read-only")
	}
	var missingOpts []string
	for _, req := range []string{"noexec", "nosuid", "nodev"} {
		if _, ok := opts[req]; !ok {
			missingOpts = append(missingOpts, req)
		}
	}
	if len(missingOpts) > 0 {
		sort.Strings(missingOpts)
		return errf(ErrLaunch, "guest TMPDIR tmpfs missing required mountOptions: %v", missingOpts)
	}

	if requireAttestationPolicy {
		if td.TrustedExecutionConfiguration == nil || td.TrustedExecutionConfiguration.IsolationMode != ExpectedIsolationMode {
			var got string
			if td.TrustedExecutionConfiguration != nil {
				got = string(td.TrustedExecutionConfiguration.IsolationMode)
			}
			return errf(ErrLaunch, "reader task definition must use %s, got %q", ExpectedIsolationMode, got)
		}
		if _, err := validateBase64NonEmpty(aws.ToString(td.TrustedExecutionConfiguration.AttestationPolicy), "attestationPolicy"); err != nil {
			return err
		}
	}
	return nil
}

func (m *Managed) ensureReservationTaskDefinition(ctx context.Context) (string, error) {
	m.mu.Lock()
	cached := m.reserveTaskDefARN
	m.mu.Unlock()
	if cached != "" {
		return cached, nil
	}
	outputs, err := m.ensureStackOutputs(ctx)
	if err != nil {
		return "", err
	}
	pauseImage, err := m.resolveCachedImage(ctx, outputs["RepositoryUri"], &m.pauseImageRef, "pause")
	if err != nil {
		return "", err
	}
	unsignedIn := BuildReservationTaskDefinition(ReservationTaskDefParams{
		Run:              m.run,
		ImageRef:         pauseImage,
		ExecutionRoleARN: outputs["TaskExecutionRoleArn"],
		CPU:              m.reserveCPU,
		Memory:           m.reserveMemory,
	})
	unsignedJSON, err := marshalTaskDefForGenpolicy(unsignedIn)
	if err != nil {
		return "", wrapf(ErrLaunch, err, "marshal reservation task definition")
	}
	attestationB64, _, err := m.generateAttestation(ctx, unsignedJSON)
	if err != nil {
		return "", err
	}
	signedIn := BuildReservationTaskDefinition(ReservationTaskDefParams{
		Run:                  m.run,
		ImageRef:             pauseImage,
		ExecutionRoleARN:     outputs["TaskExecutionRoleArn"],
		CPU:                  m.reserveCPU,
		Memory:               m.reserveMemory,
		AttestationPolicyB64: attestationB64,
	})
	signedIn.Tags = []ecstypes.Tag{
		{Key: aws.String("RunId"), Value: aws.String(m.run)},
		{Key: aws.String("Role"), Value: aws.String("reservation")},
	}
	resp, err := m.ecs.RegisterTaskDefinition(ctx, signedIn)
	if err != nil {
		return "", wrapf(ErrLaunch, err, "register reservation task definition")
	}
	if resp == nil || resp.TaskDefinition == nil {
		return "", errf(ErrLaunch, "reservation task definition registration returned nil taskDefinition")
	}
	reg := resp.TaskDefinition
	tdARN := aws.ToString(reg.TaskDefinitionArn)
	if tdARN == "" || reg.TrustedExecutionConfiguration == nil || reg.TrustedExecutionConfiguration.IsolationMode != ExpectedIsolationMode {
		return "", errf(ErrLaunch, "reservation task definition registration did not preserve CONFIDENTIAL_SANDBOX")
	}
	if aws.ToString(reg.TaskRoleArn) != "" {
		return "", errf(ErrLaunch, "reservation task definition must be data-free with no taskRoleArn")
	}
	m.mu.Lock()
	m.reserveTaskDefARN = tdARN
	m.mu.Unlock()
	return tdARN, nil
}

func verifyLaunchedTaskConfidential(task ecstypes.Task) error {
	if task.TrustedExecutionSummary == nil {
		return nil
	}
	summary := task.TrustedExecutionSummary
	if summary.IsolationMode != ExpectedIsolationMode {
		return errf(ErrLaunch, "task launched with non-confidential isolationMode=%q", string(summary.IsolationMode))
	}
	if summary.AttestationPolicyStatus != "" && summary.AttestationPolicyStatus != ExpectedAttestationStatus {
		return errf(ErrLaunch, "task attestationPolicyStatus is %q, expected %q", string(summary.AttestationPolicyStatus), string(ExpectedAttestationStatus))
	}
	return nil
}

func (m *Managed) validateTaskHandle(handle string) error {
	if !strings.HasPrefix(handle, "arn:aws:ecs:") {
		return errf(ErrValidation, "invalid ECS task handle: %q", handle)
	}
	marker := fmt.Sprintf(":task/%s/", m.clusterName)
	if !strings.Contains(handle, marker) {
		return errf(ErrValidation, "task handle %q does not belong to cluster %q", handle, m.clusterName)
	}
	return nil
}
