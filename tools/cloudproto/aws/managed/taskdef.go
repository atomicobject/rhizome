package managed

import (
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

type genpolicyTaskDefinition struct {
	Family                  string                   `json:"family"`
	NetworkMode             string                   `json:"networkMode"`
	RequiresCompatibilities []string                 `json:"requiresCompatibilities"`
	CPU                     string                   `json:"cpu"`
	Memory                  string                   `json:"memory"`
	ExecutionRoleARN        string                   `json:"executionRoleArn"`
	TaskRoleARN             string                   `json:"taskRoleArn,omitempty"`
	RuntimePlatform         genpolicyRuntimePlatform `json:"runtimePlatform"`
	ContainerDefinitions    []genpolicyContainerDef  `json:"containerDefinitions"`
}

type genpolicyRuntimePlatform struct {
	CPUArchitecture       string `json:"cpuArchitecture"`
	OperatingSystemFamily string `json:"operatingSystemFamily"`
}

type genpolicyContainerDef struct {
	Name                   string                `json:"name"`
	Image                  string                `json:"image"`
	Essential              bool                  `json:"essential"`
	EntryPoint             []string              `json:"entryPoint"`
	Command                []string              `json:"command"`
	User                   string                `json:"user"`
	Privileged             bool                  `json:"privileged"`
	ReadonlyRootFilesystem bool                  `json:"readonlyRootFilesystem"`
	Environment            []genpolicyEnvVar     `json:"environment,omitempty"`
	LinuxParameters        *genpolicyLinuxParams `json:"linuxParameters,omitempty"`
}

type genpolicyEnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type genpolicyLinuxParams struct {
	Capabilities *genpolicyCapabilities `json:"capabilities,omitempty"`
	Tmpfs        []genpolicyTmpfs       `json:"tmpfs,omitempty"`
}

type genpolicyCapabilities struct {
	Drop []string `json:"drop"`
}

type genpolicyTmpfs struct {
	ContainerPath string   `json:"containerPath"`
	Size          int32    `json:"size"`
	MountOptions  []string `json:"mountOptions"`
}

type ReaderTaskDefParams struct {
	Run                  string
	Vault                string
	IssuerHex            string
	Bucket               string
	Region               string
	ImageRef             string
	ExecutionRoleARN     string
	TaskRoleARN          string
	CPU                  string
	Memory               string
	TmpfsSizeMiB         int32
	AttestationPolicyB64 string
}

type ReservationTaskDefParams struct {
	Run                  string
	ImageRef             string
	ExecutionRoleARN     string
	CPU                  string
	Memory               string
	AttestationPolicyB64 string
}

func BuildReaderTaskDefinition(p ReaderTaskDefParams) *ecs.RegisterTaskDefinitionInput {
	in := &ecs.RegisterTaskDefinitionInput{
		Family:                  aws.String(fmt.Sprintf("%s-reader-%s", p.Run, VaultSlug(p.Vault))),
		NetworkMode:             ecstypes.NetworkModeAwsvpc,
		RequiresCompatibilities: []ecstypes.Compatibility{ecstypes.CompatibilityManagedInstances},
		Cpu:                     aws.String(p.CPU),
		Memory:                  aws.String(p.Memory),
		ExecutionRoleArn:        aws.String(p.ExecutionRoleARN),
		TaskRoleArn:             aws.String(p.TaskRoleARN),
		RuntimePlatform: &ecstypes.RuntimePlatform{
			CpuArchitecture:       ecstypes.CPUArchitectureArm64,
			OperatingSystemFamily: ecstypes.OSFamilyLinux,
		},
		ContainerDefinitions: []ecstypes.ContainerDefinition{
			{
				Name:       aws.String("reader"),
				Image:      aws.String(p.ImageRef),
				Essential:  aws.Bool(true),
				EntryPoint: []string{"/relay"},
				Command: []string{
					"--vault", p.Vault,
					"--issuer", p.IssuerHex,
					"--bucket", p.Bucket,
					"--region", p.Region,
				},
				User:                   aws.String("0:0"),
				Privileged:             aws.Bool(false),
				ReadonlyRootFilesystem: aws.Bool(true),
				Environment: []ecstypes.KeyValuePair{
					{Name: aws.String("TMPDIR"), Value: aws.String("/tmp")},
					{Name: aws.String("SSL_CERT_FILE"), Value: aws.String("/etc/ssl/certs/ca-certificates.crt")},
				},
				LinuxParameters: &ecstypes.LinuxParameters{
					Capabilities: &ecstypes.KernelCapabilities{Drop: []string{"ALL"}},
					Tmpfs: []ecstypes.Tmpfs{
						{
							ContainerPath: aws.String("/tmp"),
							Size:          p.TmpfsSizeMiB,
							MountOptions:  []string{"rw", "nosuid", "nodev", "noexec"},
						},
					},
				},
			},
		},
	}
	if p.AttestationPolicyB64 != "" {
		in.TrustedExecutionConfiguration = &ecstypes.TrustedExecutionConfiguration{
			IsolationMode:     ExpectedIsolationMode,
			AttestationPolicy: aws.String(p.AttestationPolicyB64),
		}
	}
	return in
}

func BuildReservationTaskDefinition(p ReservationTaskDefParams) *ecs.RegisterTaskDefinitionInput {
	in := &ecs.RegisterTaskDefinitionInput{
		Family:                  aws.String(p.Run + "-reserve"),
		NetworkMode:             ecstypes.NetworkModeAwsvpc,
		RequiresCompatibilities: []ecstypes.Compatibility{ecstypes.CompatibilityManagedInstances},
		Cpu:                     aws.String(p.CPU),
		Memory:                  aws.String(p.Memory),
		ExecutionRoleArn:        aws.String(p.ExecutionRoleARN),
		RuntimePlatform: &ecstypes.RuntimePlatform{
			CpuArchitecture:       ecstypes.CPUArchitectureArm64,
			OperatingSystemFamily: ecstypes.OSFamilyLinux,
		},
		ContainerDefinitions: []ecstypes.ContainerDefinition{
			{
				Name:                   aws.String("pause"),
				Image:                  aws.String(p.ImageRef),
				Essential:              aws.Bool(true),
				EntryPoint:             []string{"/pause"},
				Command:                []string{},
				User:                   aws.String("65532:65532"),
				Privileged:             aws.Bool(false),
				ReadonlyRootFilesystem: aws.Bool(true),
				LinuxParameters: &ecstypes.LinuxParameters{
					Capabilities: &ecstypes.KernelCapabilities{Drop: []string{"ALL"}},
				},
			},
		},
	}
	if p.AttestationPolicyB64 != "" {
		in.TrustedExecutionConfiguration = &ecstypes.TrustedExecutionConfiguration{
			IsolationMode:     ExpectedIsolationMode,
			AttestationPolicy: aws.String(p.AttestationPolicyB64),
		}
	}
	return in
}

func marshalTaskDefForGenpolicy(in *ecs.RegisterTaskDefinitionInput) ([]byte, error) {
	compat := make([]string, 0, len(in.RequiresCompatibilities))
	for _, c := range in.RequiresCompatibilities {
		compat = append(compat, string(c))
	}
	containers := make([]genpolicyContainerDef, 0, len(in.ContainerDefinitions))
	for _, c := range in.ContainerDefinitions {
		cmd := c.Command
		if cmd == nil {
			cmd = []string{}
		}
		gc := genpolicyContainerDef{
			Name:                   aws.ToString(c.Name),
			Image:                  aws.ToString(c.Image),
			Essential:              aws.ToBool(c.Essential),
			EntryPoint:             append([]string(nil), c.EntryPoint...),
			Command:                append([]string(nil), cmd...),
			User:                   aws.ToString(c.User),
			Privileged:             aws.ToBool(c.Privileged),
			ReadonlyRootFilesystem: aws.ToBool(c.ReadonlyRootFilesystem),
		}
		for _, env := range c.Environment {
			gc.Environment = append(gc.Environment, genpolicyEnvVar{
				Name:  aws.ToString(env.Name),
				Value: aws.ToString(env.Value),
			})
		}
		if c.LinuxParameters != nil {
			lp := &genpolicyLinuxParams{}
			if c.LinuxParameters.Capabilities != nil {
				lp.Capabilities = &genpolicyCapabilities{
					Drop: append([]string(nil), c.LinuxParameters.Capabilities.Drop...),
				}
			}
			for _, t := range c.LinuxParameters.Tmpfs {
				lp.Tmpfs = append(lp.Tmpfs, genpolicyTmpfs{
					ContainerPath: aws.ToString(t.ContainerPath),
					Size:          t.Size,
					MountOptions:  append([]string(nil), t.MountOptions...),
				})
			}
			gc.LinuxParameters = lp
		}
		containers = append(containers, gc)
	}
	var rp genpolicyRuntimePlatform
	if in.RuntimePlatform != nil {
		rp.CPUArchitecture = string(in.RuntimePlatform.CpuArchitecture)
		rp.OperatingSystemFamily = string(in.RuntimePlatform.OperatingSystemFamily)
	}
	doc := genpolicyTaskDefinition{
		Family:                  aws.ToString(in.Family),
		NetworkMode:             string(in.NetworkMode),
		RequiresCompatibilities: compat,
		CPU:                     aws.ToString(in.Cpu),
		Memory:                  aws.ToString(in.Memory),
		ExecutionRoleARN:        aws.ToString(in.ExecutionRoleArn),
		TaskRoleARN:             aws.ToString(in.TaskRoleArn),
		RuntimePlatform:         rp,
		ContainerDefinitions:    containers,
	}
	return json.Marshal(doc)
}

func registerInputAsTaskDefinition(in *ecs.RegisterTaskDefinitionInput) *ecstypes.TaskDefinition {
	return &ecstypes.TaskDefinition{
		Family:                        in.Family,
		NetworkMode:                   in.NetworkMode,
		RequiresCompatibilities:       in.RequiresCompatibilities,
		Cpu:                           in.Cpu,
		Memory:                        in.Memory,
		ExecutionRoleArn:              in.ExecutionRoleArn,
		TaskRoleArn:                   in.TaskRoleArn,
		RuntimePlatform:               in.RuntimePlatform,
		Volumes:                       in.Volumes,
		ContainerDefinitions:          in.ContainerDefinitions,
		TrustedExecutionConfiguration: in.TrustedExecutionConfiguration,
	}
}
