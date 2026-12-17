//go:build linux

package publisher

import "syscall"

func statCtimeNS(st *syscall.Stat_t) int64 {
	return st.Ctim.Nano()
}
