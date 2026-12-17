//go:build unix

package readerclient

import "syscall"

const noFollow = syscall.O_NOFOLLOW
