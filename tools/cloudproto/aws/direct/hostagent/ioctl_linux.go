//go:build linux

package hostagent

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func QuerySupportedFlags(devPath string) (uint32, error) {
	fd, err := syscall.Open(devPath, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = syscall.Close(fd) }()

	var flags uint32
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(NEGetSupportedFlagsIoctl),
		uintptr(unsafe.Pointer(&flags)),
	)
	if errno != 0 {
		return 0, errno
	}
	return flags, nil
}

func HostKernelRelease() string {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
