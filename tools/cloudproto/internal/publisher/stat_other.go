//go:build unix && !darwin && !freebsd && !netbsd && !openbsd && !linux

package publisher

import "syscall"

func statCtimeNS(*syscall.Stat_t) int64 {
	return 0
}
