package managed

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

type Managed struct {
	region               string
	run                  string
	account              string
	bucket               string
	network              NetworkSpec
	artifactsDir         string
	stackName            string
	clusterName          string
	capacityProviderName string
	repositoryName       string
	reserveFamily        string

	allowECSComputeRole    bool
	scaleInAfter           int
	tmpfsSizeMiB           int32
	readerCPU              string
	readerMemory           string
	reserveCPU             string
	reserveMemory          string
	preferredInstanceTypes []string
	genpolicyBundleDir     string
	genpolicyPubKey        []byte
	runner                 CommandRunner
	now                    func() time.Time
	sleep                  func(context.Context, time.Duration) error
	stackTimeout           time.Duration
	drainTimeout           time.Duration
	pollInterval           time.Duration

	sts    STSAPI
	iam    IAMAPI
	ec2    EC2API
	cfn    CFNAPI
	ecr    ECRAPI
	ecs    ECSAPI
	lambda LambdaAPI

	mu                    sync.Mutex
	verifiedAccount       bool
	stackOutputs          map[string]string
	readerImageRef        string
	pauseImageRef         string
	reserveTaskDefARN     string
	prepared              map[string]PreparedVault
	reservations          []string
	verifiedGenpolicyPath string
	verifiedGenpolicySHA  string
	genpolicyDockerImage  string
	createResult          *CreateResult
	lastTDCleanup         *TaskDefinitionCleanupEvidence
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func New(
	cfg aws.Config,
	run, account, bucket string,
	network map[string]string,
	artifactsDir string,
	opts ...Option,
) (*Managed, error) {
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		return nil, errf(ErrValidation, "aws.Config must configure an explicit AWS region")
	}
	runID, err := ValidateRunID(run)
	if err != nil {
		return nil, err
	}
	accountID, err := ValidateAccountID(account)
	if err != nil {
		return nil, err
	}
	bucketName, err := ValidateBucketName(bucket)
	if err != nil {
		return nil, err
	}
	netSpec, err := ParseNetwork(network)
	if err != nil {
		return nil, err
	}

	o := options{
		scaleInAfter:           30,
		tmpfsSizeMiB:           MinTmpfsMiB,
		readerCPU:              "512",
		readerMemory:           "1024",
		reserveCPU:             "256",
		reserveMemory:          "512",
		preferredInstanceTypes: append([]string(nil), DefaultGravitonInstanceTypes...),
		genpolicyPubKey:        GenpolicyPubKey(),
		runner:                 ExecRunner{},
		now:                    time.Now,
		sleep:                  defaultSleep,
		stackTimeout:           900 * time.Second,
		drainTimeout:           300 * time.Second,
		pollInterval:           5 * time.Second,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	if o.scaleInAfter < 0 || o.scaleInAfter > MaxScaleInAfter {
		return nil, errf(ErrValidation, "scale_in_after must be an integer between 0 and %d", MaxScaleInAfter)
	}
	if o.tmpfsSizeMiB < MinTmpfsMiB {
		return nil, errf(ErrValidation, "tmpfs_size_mib must be an integer >= %d", MinTmpfsMiB)
	}
	if len(o.preferredInstanceTypes) == 0 {
		return nil, errf(ErrValidation, "preferred_instance_types cannot be empty")
	}
	if strings.TrimSpace(o.readerCPU) == "" || strings.TrimSpace(o.readerMemory) == "" {
		return nil, errf(ErrValidation, "reader cpu and memory are required")
	}
	if strings.TrimSpace(o.reserveCPU) == "" || strings.TrimSpace(o.reserveMemory) == "" {
		return nil, errf(ErrValidation, "reserve cpu and memory are required")
	}
	if o.runner == nil {
		o.runner = ExecRunner{}
	}

	stsClient := o.clients.STS
	if stsClient == nil {
		stsClient = sts.NewFromConfig(cfg)
	}
	iamClient := o.clients.IAM
	if iamClient == nil {
		iamClient = iam.NewFromConfig(cfg)
	}
	ec2Client := o.clients.EC2
	if ec2Client == nil {
		ec2Client = ec2.NewFromConfig(cfg)
	}
	cfnClient := o.clients.CFN
	if cfnClient == nil {
		cfnClient = cloudformation.NewFromConfig(cfg)
	}
	ecrClient := o.clients.ECR
	if ecrClient == nil {
		ecrClient = ecr.NewFromConfig(cfg)
	}
	ecsClient := o.clients.ECS
	if ecsClient == nil {
		ecsClient = ecs.NewFromConfig(cfg)
	}
	lambdaClient := o.clients.Lambda
	if lambdaClient == nil {
		lambdaClient = lambda.NewFromConfig(cfg)
	}

	return &Managed{
		region:                 region,
		run:                    runID,
		account:                accountID,
		bucket:                 bucketName,
		network:                netSpec,
		artifactsDir:           strings.TrimSpace(artifactsDir),
		stackName:              runID + "-managed",
		clusterName:            runID,
		capacityProviderName:   runID + "-managed-cp",
		repositoryName:         runID,
		reserveFamily:          runID + "-reserve",
		allowECSComputeRole:    o.allowECSComputeRole,
		scaleInAfter:           o.scaleInAfter,
		tmpfsSizeMiB:           o.tmpfsSizeMiB,
		readerCPU:              o.readerCPU,
		readerMemory:           o.readerMemory,
		reserveCPU:             o.reserveCPU,
		reserveMemory:          o.reserveMemory,
		preferredInstanceTypes: o.preferredInstanceTypes,
		genpolicyBundleDir:     o.genpolicyBundleDir,
		genpolicyPubKey:        o.genpolicyPubKey,
		runner:                 o.runner,
		now:                    o.now,
		sleep:                  o.sleep,
		stackTimeout:           o.stackTimeout,
		drainTimeout:           o.drainTimeout,
		pollInterval:           o.pollInterval,
		sts:                    stsClient,
		iam:                    iamClient,
		ec2:                    ec2Client,
		cfn:                    cfnClient,
		ecr:                    ecrClient,
		ecs:                    ecsClient,
		lambda:                 lambdaClient,
		prepared:               make(map[string]PreparedVault),
	}, nil
}

func (m *Managed) StackName() string            { return m.stackName }
func (m *Managed) ClusterName() string          { return m.clusterName }
func (m *Managed) CapacityProviderName() string { return m.capacityProviderName }
func (m *Managed) RepositoryName() string       { return m.repositoryName }
func (m *Managed) ReserveFamily() string        { return m.reserveFamily }

func (m *Managed) CreateInfo() *CreateResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createResult == nil {
		return nil
	}
	cp := *m.createResult
	cp.ReservationENIs = append([]string(nil), cp.ReservationENIs...)
	return &cp
}

func (m *Managed) ReservationTasks() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.reservations...)
}

func (m *Managed) Reservations(ctx context.Context) ([]string, error) {
	return m.listActiveReservationTasks(ctx)
}

func (m *Managed) LastTaskDefinitionCleanup() *TaskDefinitionCleanupEvidence {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastTDCleanup == nil {
		return nil
	}
	cp := *m.lastTDCleanup
	cp.FamiliesChecked = append([]string(nil), cp.FamiliesChecked...)
	cp.Deregistered = append([]string(nil), cp.Deregistered...)
	cp.DeleteRequested = append([]string(nil), cp.DeleteRequested...)
	cp.DeleteInProgressSeen = append([]string(nil), cp.DeleteInProgressSeen...)
	cp.DeleteInProgressRemaining = append([]string(nil), cp.DeleteInProgressRemaining...)
	cp.RemainingActive = append([]string(nil), cp.RemainingActive...)
	cp.RemainingInactive = append([]string(nil), cp.RemainingInactive...)
	cp.Failures = append([]TaskDefinitionFailure(nil), cp.Failures...)
	return &cp
}

func (m *Managed) Create(ctx context.Context) error {
	artifactPaths, err := ValidateArtifactsDir(m.artifactsDir)
	if err != nil {
		return err
	}
	accountID, err := m.getAccountID(ctx)
	if err != nil {
		return err
	}
	if err := m.VerifyServiceLinkedRoles(ctx); err != nil {
		return err
	}
	existingStack, err := m.describeStackIfExists(ctx)
	if err != nil {
		return err
	}
	capState, err := m.reconcileHostSubnetCap(ctx, existingStack != nil)
	if err != nil {
		return err
	}
	selected, err := m.selectEligibleInstanceType(ctx, capState.AvailabilityZone)
	if err != nil {
		return err
	}
	outputs, err := m.ensureStack(ctx, existingStack, selected)
	if err != nil {
		return err
	}
	if err := m.verifyCapacityProvider(ctx); err != nil {
		return err
	}
	if err := m.verifyStackRoleBoundaries(ctx, outputs); err != nil {
		return err
	}
	repoURI := outputs["RepositoryUri"]
	if err := m.dockerLoginECR(ctx, accountID, repoURI); err != nil {
		return err
	}
	readerRef, err := m.buildAndPushReaderImage(ctx, artifactPaths, repoURI)
	if err != nil {
		return err
	}
	pauseRef, err := m.buildAndPushPauseImage(ctx, repoURI)
	if err != nil {
		return err
	}

	m.mu.Lock()
	m.readerImageRef = readerRef
	m.pauseImageRef = pauseRef
	m.createResult = &CreateResult{
		AccountID:        accountID,
		Region:           m.region,
		StackName:        m.stackName,
		Cluster:          m.clusterName,
		CapacityProvider: m.capacityProviderName,
		RepositoryURI:    repoURI,
		ReaderImage:      readerRef,
		PauseImage:       pauseRef,
		InstanceType:     selected.InstanceType,
		AvailabilityZone: capState.AvailabilityZone,
		ReservationENIs:  append([]string(nil), capState.ReservationENIIDs...),
	}
	m.mu.Unlock()
	return nil
}

func (m *Managed) Close(ctx context.Context) error {
	stack, err := m.describeStackIfExists(ctx)
	if err != nil {
		return err
	}
	var stepErrors []string
	runStep := func(label string, fn func() error) bool {
		if stepErr := fn(); stepErr != nil {
			stepErrors = append(stepErrors, fmt.Sprintf("%s: %v", label, stepErr))
			return false
		}
		return true
	}

	if stack != nil {
		stopped := runStep("stop_tasks", func() error { return m.stopAllClusterTasks(ctx) })
		drained := stopped && runStep("drain_hosts", func() error { return m.waitForZeroHosts(ctx) })
		if !drained {
			return errf(ErrCleanup, "%s", strings.Join(stepErrors, "; "))
		}
	}
	runStep("task_definitions", func() error { return m.cleanupTaskDefinitions(ctx) })
	runStep("vault_task_roles", func() error { return m.cleanupVaultTaskRoles(ctx) })
	if stack != nil {
		runStep("ecr_empty", func() error { return m.emptyECRRepository(ctx) })
		runStep("delete_stack", func() error { return m.deleteStackAndWait(ctx) })
	}

	m.mu.Lock()
	clear(m.prepared)
	m.stackOutputs = nil
	m.reserveTaskDefARN = ""
	m.reservations = nil
	m.mu.Unlock()

	if len(stepErrors) > 0 {
		return errf(ErrCleanup, "%s", strings.Join(stepErrors, "; "))
	}
	return nil
}
