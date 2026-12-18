package eif

import "errors"

const (
	Magic             = ".eif"
	Version           = uint16(4)
	MaxSections       = 32
	HeaderSize        = 548
	SectionHeaderSize = 12
	CRC32Offset       = 544

	SectionInvalid   = uint16(0)
	SectionKernel    = uint16(1)
	SectionCmdline   = uint16(2)
	SectionRamdisk   = uint16(3)
	SectionSignature = uint16(4)
	SectionMetadata  = uint16(5)

	HdrArchARM64         = uint16(0x0001)
	HdrFlagPCIE          = uint16(1 << 6)
	HdrFlagPCIEVsock     = uint16(1 << 7)
	HdrFlagPCIEHotplug   = uint16(1 << 8)
	HdrFlagPCIEVirtio    = uint16(1 << 9)
	HdrFlagCPUOvercommit = uint16(1 << 11)
	HdrFlagCPUAccounting = uint16(1 << 12)
	HdrFlagPCIENUMA      = uint16(1 << 13)

	SandboxBaseMatchedFlags       = HdrFlagPCIE | HdrFlagPCIEVirtio
	SandboxOvercommitMatchedFlags = SandboxBaseMatchedFlags | HdrFlagCPUOvercommit

	DefaultGuestCmdline = "panic=1 initcall_blacklist=i8042_init rdinit=/init"
	DefaultBuildTime    = "2026-12-16T00:00:00Z"

	FirecrackerVersion     = "v1.18.0"
	FirecrackerARM64URL    = "https://github.com/firecracker-microvm/firecracker/releases/download/v1.18.0/firecracker-v1.18.0-aarch64.tgz"
	FirecrackerARM64SHA256 = "2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2"
	AL2023KernelVersion    = "6.18.65-133.195.amzn2023.aarch64"
	AL2023KernelRPMURL     = "https://cdn.amazonlinux.com/al2023/blobstore/57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1/kernel6.18-6.18.65-133.195.amzn2023.aarch64.rpm"
	AL2023KernelRPMSHA256  = "57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1"
	AL2023AMISSMParameter  = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-6.18-arm64"

	DefaultVsockPort              = 5000
	DefaultHealthPort             = 5001
	DefaultTmpfsMiB               = 128
	DefaultMaxLineBytes           = 192 * 1024 * 1024
	DefaultPooledMaxInFrameBytes  = 128 * 1024 * 1024
	DefaultPooledMaxOutFrameBytes = 10 * 1024 * 1024
)

var (
	ErrFormat = errors.New("eif format error")

	AL2023MinHostKernel = [5]int{6, 18, 51, 120, 162}
)

type KernelModuleSpec struct {
	Name    string
	RPMPath string
}

var RequiredGuestModules = []KernelModuleSpec{
	{Name: "rng-core.ko", RPMPath: "kernel/drivers/char/hw_random/rng-core.ko.zst"},
	{Name: "virtio_ring.ko", RPMPath: "kernel/drivers/virtio/virtio_ring.ko.zst"},
	{Name: "virtio.ko", RPMPath: "kernel/drivers/virtio/virtio.ko.zst"},
	{Name: "virtio_pci_legacy_dev.ko", RPMPath: "kernel/drivers/virtio/virtio_pci_legacy_dev.ko.zst"},
	{Name: "virtio_pci_modern_dev.ko", RPMPath: "kernel/drivers/virtio/virtio_pci_modern_dev.ko.zst"},
	{Name: "virtio_pci.ko", RPMPath: "kernel/drivers/virtio/virtio_pci.ko.zst"},
	{Name: "vsock.ko", RPMPath: "kernel/net/vmw_vsock/vsock.ko.zst"},
	{Name: "vmw_vsock_virtio_transport_common.ko", RPMPath: "kernel/net/vmw_vsock/vmw_vsock_virtio_transport_common.ko.zst"},
	{Name: "vmw_vsock_virtio_transport.ko", RPMPath: "kernel/net/vmw_vsock/vmw_vsock_virtio_transport.ko.zst"},
	{Name: "nsm.ko", RPMPath: "kernel/drivers/misc/nsm.ko.zst"},
}

type GuestKernelAssets struct {
	KernelPath    string
	Modules       map[string]string
	KernelVersion string
}

type Measurements struct {
	PCR0 string
	PCR1 string
	PCR2 string
	PCR6 string
}

type Section struct {
	Type    uint16
	Payload []byte
}

type Built struct {
	Data         []byte
	SHA256       string
	Flags        uint16
	Measurements Measurements
}

type Parsed struct {
	Version      uint16
	Flags        uint16
	DefaultMem   uint64
	DefaultCPUs  uint64
	Sections     []Section
	CRC32        uint32
	Measurements Measurements
}

type BuildOptions struct {
	MatchedFlags  uint16
	ARM64         bool
	DefaultMem    uint64
	DefaultCPUs   uint64
	ImageName     string
	ImageVersion  string
	KernelVersion string
	BuildTime     string
}

type InitramfsEntry struct {
	Path  string
	Mode  uint32
	Data  []byte
	Nlink uint32
}

type LegacyInitramfsConfig struct {
	Vault           string
	IssuerHex       string
	GuestInitBytes  []byte
	CloudguestBytes []byte
	RecipientBytes  []byte
	CACertsBytes    []byte
	KernelModules   map[string][]byte
	VsockPort       int
	HealthPort      int
	TmpfsMiB        int
	MaxLineBytes    int
}

type PooledInitramfsConfig struct {
	IssuerHex             string
	PolicySignerHex       string
	DeliveryGatePubKeyHex string
	BundleDigest          string
	GuestInitBytes        []byte
	CloudguestBytes       []byte
	RecipientBytes        []byte
	CACertsBytes          []byte
	KernelModules         map[string][]byte
	VsockPort             int
	HealthPort            int
	TmpfsMiB              int
	MaxInFrameBytes       int
	MaxOutFrameBytes      int
}
