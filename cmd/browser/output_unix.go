//go:build unix && !linux

package main

import (
	"os"
	"syscall"
)

const outputFlags = syscall.O_NONBLOCK | syscall.O_NOCTTY

func outputRegular(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink == 1
}
