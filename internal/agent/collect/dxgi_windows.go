//go:build windows

package collect

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DXGI adapter enumeration, used only to learn the PCI vendor of each
// adapter LUID the GPU Engine counters name. Documented interfaces:
// CreateDXGIFactory1, IDXGIFactory::EnumAdapters and IDXGIAdapter::GetDesc
// (DXGI_ADAPTER_DESC has VendorId and AdapterLuid).
// https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-createdxgifactory1
// https://learn.microsoft.com/en-us/windows/win32/api/dxgi/ns-dxgi-dxgi_adapter_desc

var (
	dxgiDLL                = windows.NewLazySystemDLL("dxgi.dll")
	procCreateDXGIFactory1 = dxgiDLL.NewProc("CreateDXGIFactory1")
)

// IID_IDXGIFactory1 {770aae78-f26f-4dba-a829-253c83d1b387}.
var iidIDXGIFactory1 = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba,
	Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}

const (
	dxgiErrorNotFound = 0x887A0002
	maxDXGIAdapters   = 16

	// vtable slots: IUnknown (0-2), IDXGIObject (3-6), then the interface.
	vtRelease          = 2
	vtFactoryEnumAdpts = 7 // IDXGIFactory::EnumAdapters
	vtAdapterGetDesc   = 8 // IDXGIAdapter::GetDesc
)

// dxgiAdapterDesc mirrors DXGI_ADAPTER_DESC on 64-bit Windows.
type dxgiAdapterDesc struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	LUIDLow               uint32
	LUIDHigh              int32
}

func comCall(obj unsafe.Pointer, slot int, args ...uintptr) uintptr {
	vtbl := *(**[16]uintptr)(obj)
	r, _, _ := syscall.SyscallN(vtbl[slot], append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

// luidKey spells a LUID the way GPU Engine counter instances do:
// luid_0x<HighPart>_0x<LowPart>.
func luidKey(high int32, low uint32) string {
	return fmt.Sprintf("0x%08X_0x%08X", uint32(high), low)
}

// dxgiAdapterVendors maps each adapter LUID to its PCI vendor id.
func dxgiAdapterVendors() (map[string]uint32, error) {
	if err := procCreateDXGIFactory1.Find(); err != nil {
		return nil, err
	}
	var factory unsafe.Pointer
	if hr, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory))); hr != 0 || factory == nil {
		return nil, fmt.Errorf("CreateDXGIFactory1: HRESULT 0x%08X", uint32(hr))
	}
	defer comCall(factory, vtRelease)
	out := map[string]uint32{}
	for i := 0; i < maxDXGIAdapters; i++ {
		var adapter unsafe.Pointer
		hr := comCall(factory, vtFactoryEnumAdpts, uintptr(i), uintptr(unsafe.Pointer(&adapter)))
		if uint32(hr) == dxgiErrorNotFound {
			break
		}
		if hr != 0 || adapter == nil {
			return out, fmt.Errorf("IDXGIFactory::EnumAdapters(%d): HRESULT 0x%08X", i, uint32(hr))
		}
		var d dxgiAdapterDesc
		hr = comCall(adapter, vtAdapterGetDesc, uintptr(unsafe.Pointer(&d)))
		comCall(adapter, vtRelease)
		if hr == 0 {
			out[luidKey(d.LUIDHigh, d.LUIDLow)] = d.VendorID
		}
	}
	return out, nil
}
