package direct

import (
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
)

type options struct {
	stateDir               string
	cacheDir               string
	candidateInstanceTypes []string
	guestMemMiB            int
	guestVCPUCount         int
	cpuOvercommit          bool
	pollInterval           time.Duration
	hostReadyTimeout       time.Duration
	terminateTimeout       time.Duration
	stackTimeout           time.Duration
	ssmTimeout             time.Duration
	emit                   EmitFunc
	kernelAssets           *eif.GuestKernelAssets
	firecrackerTarball     string
	firecrackerSHA256      string
	guestInitBin           string
	hostAgentBin           string
	nitrostreamBin         string
	nitrostreamPort        int
	nitrostreamCAPath      string
	nitrostreamCertPath    string
	nitrostreamKeyPath     string
	stsClient              STSClient
	s3Client               S3Client
	ec2Client              EC2Client
	ssmClient              SSMClient
	cfnClient              CFNClient
}

type Option func(*options)

func defaultOptions() options {
	candidates := make([]string, len(DefaultCandidateInstanceTypes))
	copy(candidates, DefaultCandidateInstanceTypes)
	return options{
		candidateInstanceTypes: candidates,
		guestMemMiB:            DefaultGuestMemMiB,
		guestVCPUCount:         DefaultGuestVCPUCount,
		pollInterval:           2 * time.Second,
		hostReadyTimeout:       420 * time.Second,
		terminateTimeout:       300 * time.Second,
		stackTimeout:           300 * time.Second,
		ssmTimeout:             90 * time.Second,
		firecrackerSHA256:      eif.FirecrackerARM64SHA256,
	}
}

func WithStateDir(dir string) Option {
	return func(o *options) { o.stateDir = dir }
}

func WithCacheDir(dir string) Option {
	return func(o *options) { o.cacheDir = dir }
}

func WithCandidateInstanceTypes(types ...string) Option {
	return func(o *options) {
		copied := make([]string, len(types))
		copy(copied, types)
		o.candidateInstanceTypes = copied
	}
}

func WithGuestMemMiB(mib int) Option {
	return func(o *options) { o.guestMemMiB = mib }
}

func WithGuestVCPUCount(vcpus int) Option {
	return func(o *options) { o.guestVCPUCount = vcpus }
}

func WithCPUOvercommit(enabled bool) Option {
	return func(o *options) { o.cpuOvercommit = enabled }
}

func WithPollInterval(d time.Duration) Option {
	return func(o *options) { o.pollInterval = d }
}

func WithTimeouts(hostReady, terminate, stack, ssm time.Duration) Option {
	return func(o *options) {
		if hostReady > 0 {
			o.hostReadyTimeout = hostReady
		}
		if terminate > 0 {
			o.terminateTimeout = terminate
		}
		if stack > 0 {
			o.stackTimeout = stack
		}
		if ssm > 0 {
			o.ssmTimeout = ssm
		}
	}
}

func WithEmit(fn EmitFunc) Option {
	return func(o *options) { o.emit = fn }
}

func WithKernelAssets(assets *eif.GuestKernelAssets) Option {
	return func(o *options) { o.kernelAssets = assets }
}

func WithFirecrackerTarball(path, expectedSHA256 string) Option {
	return func(o *options) {
		o.firecrackerTarball = path
		if expectedSHA256 != "" {
			o.firecrackerSHA256 = expectedSHA256
		}
	}
}

func WithGuestInitBin(path string) Option {
	return func(o *options) { o.guestInitBin = path }
}

func WithHostAgentBin(path string) Option {
	return func(o *options) { o.hostAgentBin = path }
}

func WithNitrostream(binPath string, port int) Option {
	return func(o *options) {
		o.nitrostreamBin = binPath
		o.nitrostreamPort = port
	}
}

// WithNitrostreamTLS provisions the mTLS CA bundle and host server certificate
// + key (distinct from the Router client cert) into the per-run bootstrap prefix
// so host_userdata_go.sh installs them with mode 0600 and starts nitrostream.
func WithNitrostreamTLS(caPath, hostCertPath, hostKeyPath string) Option {
	return func(o *options) {
		o.nitrostreamCAPath = caPath
		o.nitrostreamCertPath = hostCertPath
		o.nitrostreamKeyPath = hostKeyPath
	}
}

func WithClients(stsClient STSClient, s3Client S3Client, ec2Client EC2Client, ssmClient SSMClient, cfnClient CFNClient) Option {
	return func(o *options) {
		o.stsClient = stsClient
		o.s3Client = s3Client
		o.ec2Client = ec2Client
		o.ssmClient = ssmClient
		o.cfnClient = cfnClient
	}
}
