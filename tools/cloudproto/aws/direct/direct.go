package direct

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// SSM commands hold the ledger lock across I/O. An unrelated reader
// waiting to inspect host state must be able to abandon that wait.
type ledgerLock chan struct{}

func (m ledgerLock) Lock()   { m <- struct{}{} }
func (m ledgerLock) Unlock() { <-m }
func (m ledgerLock) lockContext(ctx context.Context) error {
	select {
	case m <- struct{}{}:
		if err := ctx.Err(); err != nil {
			m.Unlock()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type Direct struct {
	mu ledgerLock

	run                 string
	account             string
	bucket              string
	region              string
	network             NetworkConfig
	artifactsDir        string
	stackName           string
	bootstrapRootPrefix string
	bootstrapPrefix     string
	imagesPrefix        string

	candidateInstanceTypes []string
	guestMemMiB            int
	guestVCPUCount         int
	cpuOvercommit          bool

	pollInterval     time.Duration
	hostReadyTimeout time.Duration
	terminateTimeout time.Duration
	stackTimeout     time.Duration
	ssmTimeout       time.Duration
	emit             EmitFunc

	stateDir                   string
	cacheDir                   string
	injectedKernelAssets       *eif.GuestKernelAssets
	injectedFirecrackerTarball string
	expectedFirecrackerSHA256  string
	injectedGuestInitBin       string
	injectedHostAgentBin       string
	nitrostreamBin             string
	nitrostreamPort            int
	nitrostreamCAPath          string
	nitrostreamCertPath        string
	nitrostreamKeyPath         string

	artifacts          *ArtifactPaths
	kernelAssets       *eif.GuestKernelAssets
	guestInitBin       string
	hostAgentBin       string
	firecrackerTarball string
	preflight          *PreflightResult

	stsClient STSClient
	s3Client  S3Client
	ec2Client EC2Client
	ssmClient SSMClient
	cfnClient CFNClient

	fixedHosts  map[string]bool
	ledgerStore ledgerStore
	ledger      Ledger
}

func New(cfg aws.Config, run, account, bucket string, network map[string]string, artifactsDir string, opts ...Option) (*Direct, error) {
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		return nil, newErr(ErrInvalid, nil, "aws.Config must configure an explicit Region")
	}
	validRun, err := ValidateRunID(run)
	if err != nil {
		return nil, err
	}
	validAccount, err := ValidateAccountID(account)
	if err != nil {
		return nil, err
	}
	validBucket, err := ValidateBucket(bucket)
	if err != nil {
		return nil, err
	}
	netCfg, err := ParseNetworkConfig(network)
	if err != nil {
		return nil, err
	}

	o := defaultOptions()
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	if o.guestMemMiB < 256 || o.guestMemMiB%2 != 0 {
		return nil, newErr(ErrInvalid, nil, "guest_mem_mib must be an even integer >= 256")
	}
	if o.guestVCPUCount < 1 {
		return nil, newErr(ErrInvalid, nil, "guest_vcpu_count must be >= 1")
	}
	if len(o.candidateInstanceTypes) == 0 {
		return nil, newErr(ErrInvalid, nil, "candidate_instance_types must not be empty")
	}
	if o.pollInterval < 0 {
		o.pollInterval = 0
	}

	stateDir := o.stateDir
	if stateDir == "" {
		stateDir = filepath.Join(os.TempDir(), "rhizome-cloudproto-direct")
	}
	cacheDir := o.cacheDir
	if cacheDir == "" {
		home, _ := os.UserHomeDir()
		cacheDir = filepath.Join(home, ".cache", "rhizome-cloudproto-direct")
	}

	stackName := validRun + "-direct"
	rootPrefix := "direct/" + validRun

	stsClient := o.stsClient
	if stsClient == nil {
		stsClient = sts.NewFromConfig(cfg)
	}
	s3Client := o.s3Client
	if s3Client == nil {
		s3Client = s3.NewFromConfig(cfg)
	}
	ec2Client := o.ec2Client
	if ec2Client == nil {
		ec2Client = ec2.NewFromConfig(cfg)
	}
	ssmClient := o.ssmClient
	if ssmClient == nil {
		ssmClient = ssm.NewFromConfig(cfg)
	}
	cfnClient := o.cfnClient
	if cfnClient == nil {
		cfnClient = cloudformation.NewFromConfig(cfg)
	}

	store := ledgerStore{path: filepath.Join(stateDir, validRun+"-direct-state.json")}
	ledger, err := store.Load(validRun, validBucket, region, stackName)
	if err != nil {
		return nil, newErr(ErrDirect, err, "load ledger: %v", err)
	}

	return &Direct{mu: make(ledgerLock, 1),
		run:                        validRun,
		account:                    validAccount,
		bucket:                     validBucket,
		region:                     region,
		network:                    netCfg,
		artifactsDir:               strings.TrimSpace(artifactsDir),
		stackName:                  stackName,
		bootstrapRootPrefix:        rootPrefix,
		bootstrapPrefix:            rootPrefix + "/bootstrap",
		imagesPrefix:               rootPrefix + "/images",
		candidateInstanceTypes:     o.candidateInstanceTypes,
		guestMemMiB:                o.guestMemMiB,
		guestVCPUCount:             o.guestVCPUCount,
		cpuOvercommit:              o.cpuOvercommit,
		pollInterval:               o.pollInterval,
		hostReadyTimeout:           o.hostReadyTimeout,
		terminateTimeout:           o.terminateTimeout,
		stackTimeout:               o.stackTimeout,
		ssmTimeout:                 o.ssmTimeout,
		emit:                       o.emit,
		stateDir:                   stateDir,
		cacheDir:                   cacheDir,
		injectedKernelAssets:       o.kernelAssets,
		injectedFirecrackerTarball: o.firecrackerTarball,
		expectedFirecrackerSHA256:  o.firecrackerSHA256,
		injectedGuestInitBin:       o.guestInitBin,
		injectedHostAgentBin:       o.hostAgentBin,
		nitrostreamBin:             strings.TrimSpace(o.nitrostreamBin),
		nitrostreamPort:            o.nitrostreamPort,
		nitrostreamCAPath:          strings.TrimSpace(o.nitrostreamCAPath),
		nitrostreamCertPath:        strings.TrimSpace(o.nitrostreamCertPath),
		nitrostreamKeyPath:         strings.TrimSpace(o.nitrostreamKeyPath),
		stsClient:                  stsClient,
		s3Client:                   s3Client,
		ec2Client:                  ec2Client,
		ssmClient:                  ssmClient,
		cfnClient:                  cfnClient,
		ledgerStore:                store,
		ledger:                     ledger,
	}, nil
}

func (d *Direct) LedgerPath() string { return d.ledgerStore.path }
func (d *Direct) StackName() string  { return d.stackName }

func (d *Direct) PreflightReport() *PreflightResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.preflight == nil {
		return nil
	}
	cp := *d.preflight
	return &cp
}

func (d *Direct) PreparedInfo(vault string) (PreparedVaultRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := ValidateVaultID(vault)
	if err != nil {
		return PreparedVaultRecord{}, err
	}
	rec, ok := d.ledger.Prepared[v]
	if !ok {
		return PreparedVaultRecord{}, newErr(ErrNotFound, nil, "vault %q has not been prepared", v)
	}
	return rec, nil
}

func (d *Direct) PreparedPoolInfo() (PreparedPoolRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ledger.PreparedPool == nil {
		return PreparedPoolRecord{}, newErr(ErrNotFound, nil, "pooled guest image has not been prepared")
	}
	return *d.ledger.PreparedPool, nil
}

func (d *Direct) SandboxInfo(handle string) (SandboxRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec, ok := d.ledger.Sandboxes[handle]
	if !ok {
		return SandboxRecord{}, newErr(ErrNotFound, nil, "unknown sandbox handle: %q", handle)
	}
	return *rec, nil
}

func (d *Direct) requireCreated() error {
	if !d.ledger.Created || d.ledger.LaunchTemplateID == "" {
		return newErr(ErrDirect, nil, "Direct.Create(ctx) must succeed before this operation")
	}
	return nil
}

func (d *Direct) Create(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.resolveBuildAssets(ctx); err != nil {
		return err
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return err
	}
	pf, err := d.preflightAWS(ctx, len(reconciled.CapInstances))
	if err != nil {
		return err
	}
	digests, err := d.uploadBootstrapObjects(ctx, pf)
	if err != nil {
		return err
	}
	outputs, err := d.ensureStack(ctx, pf, digests)
	if err != nil {
		return err
	}
	ltID := outputs["LaunchTemplateId"]
	if ltID == "" {
		return newErr(ErrDirect, nil, "stack %s missing LaunchTemplateId output", d.stackName)
	}
	ltVer := outputs["LaunchTemplateVersion"]
	if ltVer == "" {
		ltVer = "$Latest"
	}

	d.preflight = &pf
	d.ledger.Created = true
	d.ledger.AvailabilityZone = pf.AvailabilityZone
	d.ledger.InstanceType = pf.InstanceType
	d.ledger.HostAMIID = pf.HostAMIID
	d.ledger.HostVCPUs = pf.HostVCPUs
	d.ledger.HostMemoryMiB = pf.HostMemoryMiB
	d.ledger.MempoolMiB = pf.MempoolMiB
	d.ledger.LaunchTemplateID = ltID
	d.ledger.LaunchTemplateVersion = ltVer
	d.ledger.HostRoleARN = outputs["HostRoleArn"]
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return newErr(ErrDirect, err, "save ledger: %v", err)
	}
	return nil
}

func (d *Direct) Close(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var errs []string

	if owned, err := d.describeOwnedInstances(ctx); err != nil {
		errs = append(errs, fmt.Sprintf("EC2 host cleanup failed: %v", err))
	} else {
		var toTerm []string
		for _, inst := range owned {
			if instanceStateName(inst) != "terminated" {
				toTerm = append(toTerm, aws.ToString(inst.InstanceId))
			}
		}
		sort.Strings(toTerm)
		if len(toTerm) > 0 {
			if err := d.terminateAndWait(ctx, toTerm); err != nil {
				errs = append(errs, fmt.Sprintf("EC2 host cleanup failed: %v", err))
			}
		}
	}

	if s3Errs, err := d.deleteRunS3Objects(ctx); err != nil {
		errs = append(errs, fmt.Sprintf("S3 bootstrap cleanup failed: %v", err))
	} else {
		errs = append(errs, s3Errs...)
	}

	if stack, err := d.describeStackOrNone(ctx); err != nil {
		errs = append(errs, fmt.Sprintf("CloudFormation stack %s cleanup failed: %v", d.stackName, err))
	} else if stack != nil && stack.StackStatus != cfntypes.StackStatusDeleteComplete {
		if _, err := d.cfnClient.DeleteStack(ctx, &cloudformation.DeleteStackInput{
			StackName: aws.String(d.stackName),
		}); err != nil {
			errs = append(errs, fmt.Sprintf("CloudFormation stack %s cleanup failed: %v", d.stackName, err))
		} else if _, err := d.waitForStack(ctx, map[string]bool{"DELETE_COMPLETE": true}); err != nil {
			errs = append(errs, fmt.Sprintf("CloudFormation stack %s cleanup failed: %v", d.stackName, err))
		}
	}

	if owned, err := d.describeOwnedInstances(ctx); err != nil {
		errs = append(errs, fmt.Sprintf("residual EC2 inventory check failed: %v", err))
	} else {
		var remaining []string
		for _, inst := range owned {
			if instanceStateName(inst) != "terminated" {
				remaining = append(remaining, aws.ToString(inst.InstanceId))
			}
		}
		if len(remaining) > 0 {
			errs = append(errs, fmt.Sprintf("residual EC2 hosts remain: %v", remaining))
		}
	}

	if len(errs) > 0 {
		return newErr(ErrCleanup, nil, "%s", strings.Join(errs, "; "))
	}

	d.ledger.Created = false
	d.ledger.FloorCount = 0
	clear(d.ledger.Launches)
	clear(d.ledger.Prepared)
	d.ledger.PreparedPool = nil
	clear(d.ledger.Sandboxes)
	clear(d.ledger.HostRuntime)
	if err := d.ledgerStore.Remove(); err != nil {
		return newErr(ErrCleanup, err, "remove ledger: %v", err)
	}
	return nil
}
