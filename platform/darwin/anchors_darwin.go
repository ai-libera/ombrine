//go:build darwin && !ios

package darwin

import "github.com/ebitengine/purego"

// VisitAnchors lends each DER buffer to visit until it returns.
func VisitAnchors(visit func([]byte)) {
	sec, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	defer purego.Dlclose(sec)
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	defer purego.Dlclose(cf)
	var anchors func(*uintptr) int32
	var data func(uintptr) uintptr
	var count, length func(uintptr) int
	var get func(uintptr, int) uintptr
	var ptr func(uintptr) *byte
	var drop func(uintptr)
	purego.RegisterLibFunc(&anchors, sec, "SecTrustCopyAnchorCertificates")
	purego.RegisterLibFunc(&data, sec, "SecCertificateCopyData")
	purego.RegisterLibFunc(&count, cf, "CFArrayGetCount")
	purego.RegisterLibFunc(&get, cf, "CFArrayGetValueAtIndex")
	purego.RegisterLibFunc(&length, cf, "CFDataGetLength")
	purego.RegisterLibFunc(&ptr, cf, "CFDataGetBytePtr")
	purego.RegisterLibFunc(&drop, cf, "CFRelease")
	var array uintptr
	if anchors(&array) != 0 || array == 0 {
		return
	}
	defer drop(array)
	for i := range min(count(array), 4096) {
		d := data(get(array, i))
		if d == 0 {
			continue
		}
		if n := length(d); n > 0 && n <= 64<<10 {
			if p := ptr(d); p != nil {
				visit(anchorBytes(p, n))
			}
		}
		drop(d)
	}
}
