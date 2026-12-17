//go:build !linux

package hostagent

import "syscall"

func QuerySupportedFlags(devPath string) (uint32, error) {
	return 0, syscall.ENOTSUP
}

func HostKernelRelease() string {
	return ""
}
