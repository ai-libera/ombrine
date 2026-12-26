package netcost

import (
	"context"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	ole            = syscall.NewLazyDLL("ole32.dll")
	initialize     = ole.NewProc("CoInitializeEx")
	uninitialize   = ole.NewProc("CoUninitialize")
	createInstance = ole.NewProc("CoCreateInstance")
	query          = make(chan struct{}, 1)
)

// Bound the wait and the number of threads a stalled COM server can tie up.
func desktopMetered(ctx context.Context) bool {
	select {
	case query <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	result := make(chan bool, 1)
	go func() {
		defer func() { <-query }()
		result <- networkCost()
	}()
	select {
	case v := <-result:
		return v
	case <-ctx.Done():
		return false
	}
}

func networkCost() bool {
	if initialize.Find() != nil || uninitialize.Find() != nil || createInstance.Find() != nil {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := initialize.Call(0, 0) // COINIT_MULTITHREADED
	if int32(hr) < 0 {
		return false
	}
	defer uninitialize.Call()

	// NetworkListManager and INetworkCostManager (netlistmgr.h).
	clsid := syscall.GUID{
		Data1: 0xdcb00c01, Data2: 0x570f, Data3: 0x4a9b,
		Data4: [8]byte{0x8d, 0x69, 0x19, 0x9f, 0xdb, 0xa5, 0x72, 0x3b},
	}
	iid := clsid
	iid.Data1 = 0xdcb00008
	var manager *struct{ vtable *[4]uintptr }
	hr, _, _ = createInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1|4,
		uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&manager)))
	if int32(hr) < 0 || manager == nil || manager.vtable == nil || manager.vtable[2] == 0 || manager.vtable[3] == 0 {
		return false
	}
	defer syscall.SyscallN(manager.vtable[2], uintptr(unsafe.Pointer(manager))) // Release
	var cost uint32
	// GetCost with no destination queries the default Internet connection.
	hr, _, _ = syscall.SyscallN(manager.vtable[3], uintptr(unsafe.Pointer(manager)), uintptr(unsafe.Pointer(&cost)), 0)
	const fixed, variable, overLimit, roaming, nearLimit = 2, 4, 0x10000, 0x40000, 0x80000
	return int32(hr) >= 0 && cost&(fixed|variable|overLimit|roaming|nearLimit) != 0
}
