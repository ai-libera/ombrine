//go:build !unix

package main

import "os"

const outputFlags = 0

func outputRegular(info os.FileInfo) bool { return info.Mode().IsRegular() }
