package gpu

import (
	"syscall"
	"unsafe"
)

// Adapter is a graphics card as DirectML numbers them.
type Adapter struct {
	Index       int
	Name        string
	VideoMemory uint64
}

// adapterDesc is DXGI_ADAPTER_DESC1.
type adapterDesc struct {
	Description                                 [128]uint16
	VendorID, DeviceID, SubSysID, Revision      uint32
	DedicatedVideoMemory, DedicatedSystemMemory uintptr
	SharedSystemMemory                          uintptr
	LUIDLow                                     uint32
	LUIDHigh                                    int32
	Flags                                       uint32
}

const softwareAdapter = 2 // DXGI_ADAPTER_FLAG_SOFTWARE

// Positions in the COM method tables.
const (
	comRelease    = 2
	getDesc1      = 10
	enumAdapters1 = 12
)

var iidFactory1 = syscall.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}

// method returns the i-th entry of the object's method table.
func method(obj unsafe.Pointer, i int) uintptr {
	table := *(**[enumAdapters1 + 1]uintptr)(obj)
	return table[i]
}

// Adapters lists the hardware adapters.
func Adapters() []Adapter {
	create := syscall.NewLazyDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	if create.Find() != nil {
		return nil
	}
	var factory unsafe.Pointer
	if r, _, _ := create.Call(uintptr(unsafe.Pointer(&iidFactory1)), uintptr(unsafe.Pointer(&factory))); r != 0 || factory == nil {
		return nil
	}
	defer syscall.SyscallN(method(factory, comRelease), uintptr(factory))
	var out []Adapter
	for i := 0; ; i++ {
		var a unsafe.Pointer
		if r, _, _ := syscall.SyscallN(method(factory, enumAdapters1), uintptr(factory), uintptr(i), uintptr(unsafe.Pointer(&a))); r != 0 || a == nil {
			return out
		}
		var d adapterDesc
		r, _, _ := syscall.SyscallN(method(a, getDesc1), uintptr(a), uintptr(unsafe.Pointer(&d)))
		syscall.SyscallN(method(a, comRelease), uintptr(a))
		if r == 0 && d.Flags&softwareAdapter == 0 {
			out = append(out, Adapter{Index: i, Name: syscall.UTF16ToString(d.Description[:]), VideoMemory: uint64(d.DedicatedVideoMemory)})
		}
	}
}
