package hostagent

import (
	"context"
	"io"
	"os"
	"syscall"
	"time"
)

const (
	NEDevPath                = "/dev/nitro_enclaves"
	NESysfsDir               = "/sys/class/misc/nitro_enclaves"
	NEGetSupportedFlagsIoctl = uint32(0x8004AE29)

	NEFlagPCIE          = uint32(1 << 6)
	NEFlagPCIEVirtio    = uint32(1 << 9)
	NEFlagCPUOvercommit = uint32(1 << 11)
	RequiredBaseFlags   = NEFlagPCIE | NEFlagPCIEVirtio

	VsockDataPort       = 5000
	VsockHealthPort     = 5001
	VsockDMBMiB         = 16
	ControlPageMiB      = 2
	DefaultMaxLineBytes = 192 * 1024 * 1024

	DefaultRunDir         = "/run/rhizome-direct"
	DefaultStateDir       = "/var/lib/rhizome-direct"
	DefaultReadyPath      = "/run/rhizome-direct/ready.json"
	DefaultFirecrackerBin = "/usr/local/bin/firecracker"
	DefaultRelayBin       = "/relay"
	DefaultHostConfigPath = "/etc/rhizome-direct/host-config.json"
	DefaultRebootMarker   = "/var/lib/rhizome-direct/mempool-rebooted"
)

var MinHostKernel = [5]int{6, 18, 51, 120, 162}

const (
	StageInvalidRequest   = "invalid_request"
	StagePreflight        = "preflight"
	StageImageFetch       = "image_fetch"
	StageImageDigest      = "image_digest"
	StageSandboxPrepare   = "sandbox_prepare"
	StageFirecrackerSpawn = "firecracker_spawn"

	StopStageInvalidRequest      = "invalid_request"
	StopStageStateMissing        = "stop_state_missing"
	StopStageStateUnreadable     = "stop_state_unreadable"
	StopStageStateCorrupt        = "stop_state_corrupt"
	StopStageOwnershipMismatch   = "stop_ownership_mismatch"
	StopStageProcessStillRunning = "stop_process_still_running"
	StopStageCleanupFailed       = "stop_cleanup_failed"
)

// IsPreBootStartStage reports whether stage is a fixed pre-boot failure stage
// emitted only before any Firecracker process has been started.
func IsPreBootStartStage(stage string) bool {
	switch stage {
	case StageInvalidRequest, StagePreflight, StageImageFetch, StageImageDigest, StageSandboxPrepare, StageFirecrackerSpawn:
		return true
	default:
		return false
	}
}

// StartError carries only fixed stage identifiers safe to cross the SSM boundary.
// PreBoot defaults to false (fail closed) and must only be set true when verified
// before any Firecracker process was started.
type StartError struct {
	Stage   string
	PreBoot bool
}

func (e *StartError) Error() string {
	return e.Stage
}

// StopError carries only fixed stage identifiers safe to cross the SSM boundary.
type StopError struct {
	Stage string
}

func (e *StopError) Error() string {
	return e.Stage
}

type procInfo struct {
	PID       int
	Alive     bool
	UID       uint32
	UIDValid  bool
	Args      []string
	Cmdline   string
	StartTime string
}

type HostConfig struct {
	RunID                string `json:"run_id,omitempty"`
	MinMempoolMiB        int    `json:"min_mempool_mib,omitempty"`
	RequireCPUOvercommit bool   `json:"require_cpu_overcommit,omitempty"`
	FirecrackerVersion   string `json:"firecracker_version,omitempty"`
	FirecrackerSHA256    string `json:"firecracker_sha256,omitempty"`
	RelaySHA256          string `json:"relay_sha256,omitempty"`
}

type PreflightReport struct {
	OK                     bool     `json:"ok"`
	Error                  *string  `json:"error"`
	Errors                 []string `json:"errors"`
	Kernel                 string   `json:"kernel"`
	MempoolArgPresent      bool     `json:"mempool_arg_present"`
	MempoolTotalBytes      int64    `json:"mempool_total_bytes"`
	MempoolFreeBytes       int64    `json:"mempool_free_bytes"`
	CPUPoolTotal           int      `json:"cpu_pool_total"`
	CPUPoolFree            int      `json:"cpu_pool_free"`
	PCIESlots              int      `json:"pcie_slots"`
	PCIESlotsTotal         int      `json:"pcie_slots_total"`
	PCIESlotsInUse         int      `json:"pcie_slots_in_use"`
	SupportedFlags         uint32   `json:"supported_flags"`
	CPUOvercommitSupported bool     `json:"cpu_overcommit_supported"`
	FirecrackerVersion     string   `json:"firecracker_version"`
	RebootToPreflightMS    *int64   `json:"reboot_to_preflight_ms,omitempty"`
}

type FirecrackerBootSource struct {
	KernelImagePath string `json:"kernel_image_path"`
}

type FirecrackerMachineConfig struct {
	VCPUCount  int `json:"vcpu_count"`
	MemSizeMiB int `json:"mem_size_mib"`
}

type FirecrackerVsockConfig struct {
	GuestCID   int    `json:"guest_cid"`
	UDSPath    string `json:"uds_path"`
	DMBSizeMiB int    `json:"dmb_size_mib"`
}

type FirecrackerEnclaveConfig struct {
	DebugMode     bool `json:"debug_mode"`
	DirectMode    bool `json:"direct_mode"`
	CPUOvercommit bool `json:"cpu_overcommit"`
}

type FirecrackerConfig struct {
	BootSource    FirecrackerBootSource    `json:"boot-source"`
	Drives        []any                    `json:"drives"`
	MachineConfig FirecrackerMachineConfig `json:"machine-config"`
	Vsock         FirecrackerVsockConfig   `json:"vsock"`
	Enclave       FirecrackerEnclaveConfig `json:"enclave"`
}

type GuestHealth struct {
	Status          string `json:"status"`
	NSM             bool   `json:"nsm"`
	CloudguestAlive bool   `json:"cloudguest_alive"`
	Pooled          bool   `json:"pooled,omitempty"`
	Claimed         bool   `json:"claimed,omitempty"`
}

type SandboxState struct {
	Handle         string `json:"handle"`
	Vault          string `json:"vault,omitempty"`
	Pooled         bool   `json:"pooled,omitempty"`
	EIFSHA256      string `json:"eif_sha256"`
	FirecrackerPID int    `json:"firecracker_pid"`
	BridgePID      int    `json:"bridge_pid,omitempty"`
	RelayPID       int    `json:"relay_pid,omitempty"`
	VsockUDS       string `json:"vsock_uds"`
	VsockPort      int    `json:"vsock_port,omitempty"`
	RelaySock      string `json:"relay_sock,omitempty"`
	MemMiB         int    `json:"mem_mib"`
	VCPUCount      int    `json:"vcpu_count"`
	CPUOvercommit  bool   `json:"cpu_overcommit"`
}

type StartRequest struct {
	HostConfigPath string
	Handle         string
	Vault          string
	Issuer         string
	EIFS3Key       string
	EIFSHA256      string
	MemMiB         int
	VCPUCount      int
	CPUOvercommit  bool
	Bucket         string
	Region         string
	BootTimeout    time.Duration
}

type StartPooledRequest struct {
	HostConfigPath string
	Handle         string
	EIFPath        string
	EIFS3Key       string
	EIFSHA256      string
	MemMiB         int
	VCPUCount      int
	CPUOvercommit  bool
	Bucket         string
	Region         string
	BootTimeout    time.Duration
}

type StartResult struct {
	OK    bool         `json:"ok"`
	State SandboxState `json:"state"`
}

type StopResult struct {
	OK     bool   `json:"ok"`
	Handle string `json:"handle"`
}

type HealthResult struct {
	Healthy bool         `json:"healthy"`
	Handle  string       `json:"handle,omitempty"`
	Pooled  bool         `json:"pooled,omitempty"`
	Claimed *bool        `json:"claimed,omitempty"`
	Reason  string       `json:"reason,omitempty"`
	Guest   *GuestHealth `json:"guest,omitempty"`
}

type FetchRequest struct {
	Bucket         string
	Region         string
	Key            string
	Dest           string
	ExpectedSHA256 string
	Mode           os.FileMode
}

type FetchResult struct {
	OK     bool   `json:"ok"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type S3Downloader interface {
	GetObject(ctx context.Context, bucket, key, region string) (io.ReadCloser, error)
}

type Runtime struct {
	RunDir           string
	StateDir         string
	ReadyPath        string
	FirecrackerBin   string
	RelayBin         string
	SelfBin          string
	DevPath          string
	SysfsDir         string
	ProcCmdlinePath  string
	RebootMarkerPath string
	KernelRelease    string
	ProcCmdline      *string
	FlagsQuerier     func(devPath string) (uint32, error)
	S3Downloader     S3Downloader
	PreflightFn      func(ctx context.Context, cfg HostConfig, writeReady bool) PreflightReport
	StopGraceTimeout time.Duration
	StopKillTimeout  time.Duration

	signalPIDFn  func(pid int, sig syscall.Signal) error
	inspectPIDFn func(pid int) (procInfo, error)
	listProcsFn  func() ([]procInfo, error)
}

func DefaultRuntime() *Runtime {
	selfBin, _ := os.Executable()
	return &Runtime{
		RunDir:           DefaultRunDir,
		StateDir:         DefaultStateDir,
		ReadyPath:        DefaultReadyPath,
		FirecrackerBin:   DefaultFirecrackerBin,
		RelayBin:         DefaultRelayBin,
		SelfBin:          selfBin,
		DevPath:          NEDevPath,
		SysfsDir:         NESysfsDir,
		ProcCmdlinePath:  "/proc/cmdline",
		RebootMarkerPath: DefaultRebootMarker,
		FlagsQuerier:     QuerySupportedFlags,
		S3Downloader:     NewAWSS3Downloader(),
	}
}
