//go:build !windows

package tools

import "syscall"

var crossDevErrno error = syscall.EXDEV
