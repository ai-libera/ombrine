//go:build linux

package frames

import "syscall"

func release(b []byte) { _ = syscall.Madvise(b, syscall.MADV_REMOVE) }
