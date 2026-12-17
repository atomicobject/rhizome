//go:build darwin || freebsd || netbsd || openbsd

package publisher

import "syscall"

func statCtimeNS(st *syscall.Stat_t) int64 {
	return st.Ctimespec.Nano()
}
