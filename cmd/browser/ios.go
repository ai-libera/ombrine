//go:build ios

package main

/*
#include <stdint.h>
#include <string.h>
typedef const char ombrine_cchar;
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

// This file is the sole cgo exception in the repository (iOS only,
// owner decision 2026-12-25): Go cannot link for GOOS=ios without cgo
// and iOS apps cannot spawn a separate Go process. No untrusted web
// input crosses this boundary; only the Swift shell's startup arguments
// and memory notifications do. Build with:
//   go build -buildmode=c-archive -o libombrine.a ./cmd/browser

const (
	maxIOSDirLen  = 4096
	maxIOSLangLen = 1024
)

//export OmbrineStart
func OmbrineStart(fd C.int32_t, dataDir, cacheDir, lang *C.ombrine_cchar, memLimitBytes C.int64_t, scale C.double) (ret C.int32_t) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "ombrine: panic in OmbrineStart: %v\n", r)
			ret = -3
		}
	}()
	return C.int32_t(startIOS(
		int(fd),
		cGoStringBounded(dataDir, maxIOSDirLen),
		cGoStringBounded(cacheDir, maxIOSDirLen),
		cGoStringBounded(lang, maxIOSLangLen),
		int64(memLimitBytes),
		float64(scale),
	))
}

//export OmbrineMemoryWarning
func OmbrineMemoryWarning() {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "ombrine: panic in OmbrineMemoryWarning: %v\n", r)
		}
	}()
	iosMemoryWarning()
}

//export OmbrineSetMemLimit
func OmbrineSetMemLimit(memLimitBytes C.int64_t) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "ombrine: panic in OmbrineSetMemLimit: %v\n", r)
		}
	}()
	iosSetMemLimit(int64(memLimitBytes))
}

// cGoStringBounded copies a NUL-terminated C string of at most maxLen
// bytes using strnlen + GoStringN so a corrupted or unterminated pointer
// cannot trigger an unbounded scan or heap allocation.
func cGoStringBounded(p *C.ombrine_cchar, maxLen int) string {
	if p == nil || maxLen <= 0 {
		return ""
	}
	cp := (*C.char)(unsafe.Pointer(p))
	n := C.strnlen(cp, C.size_t(maxLen+1))
	if n == 0 || int(n) > maxLen {
		return ""
	}
	return C.GoStringN(cp, C.int(n))
}
