//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	procEnumDisplayMonitors  = user32Split.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW      = user32Split.NewProc("GetMonitorInfoW")
	procEnumDisplaySettingsW = user32Split.NewProc("EnumDisplaySettingsW")
)

type winRect struct{ Left, Top, Right, Bottom int32 }

type monitorInfoExW struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
	SzDevice  [32]uint16
}

const (
	monitorInfoFPrimary     = 1
	enumCurrentSettings     = 0xFFFFFFFF
	devmodePelsWidthOffset  = 172
	devmodePelsHeightOffset = 176
	devmodeFrequencyOffset  = 184
	devmodeSize             = 220
)

type monitorEnum struct {
	list    []Monitor
	handles []uintptr // each monitor's HMONITOR, parallel to list
}

var (
	monitorEnumMu     = make(chan struct{}, 1)
	monitorEnumActive *monitorEnum
	monitorEnumCb     = syscall.NewCallback(func(hmon, hdc, rect, lparam uintptr) uintptr {
		e := monitorEnumActive
		if e == nil {
			return 1
		}
		var mi monitorInfoExW
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); r == 0 {
			return 1
		}
		m := Monitor{
			ID:      syscall.UTF16ToString(mi.SzDevice[:]),
			X:       int(mi.RcMonitor.Left),
			Y:       int(mi.RcMonitor.Top),
			Width:   int(mi.RcMonitor.Right - mi.RcMonitor.Left),
			Height:  int(mi.RcMonitor.Bottom - mi.RcMonitor.Top),
			Primary: mi.DwFlags&monitorInfoFPrimary != 0,
		}
		var dm [devmodeSize]byte
		// dmSize at offset 68
		*(*uint16)(unsafe.Pointer(&dm[68])) = devmodeSize
		dev, err := syscall.UTF16PtrFromString(m.ID)
		if err == nil {
			if r, _, _ := procEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(dev)), enumCurrentSettings, uintptr(unsafe.Pointer(&dm[0]))); r != 0 {
				w := *(*uint32)(unsafe.Pointer(&dm[devmodePelsWidthOffset]))
				h := *(*uint32)(unsafe.Pointer(&dm[devmodePelsHeightOffset]))
				f := *(*uint32)(unsafe.Pointer(&dm[devmodeFrequencyOffset]))
				if w > 0 && h > 0 {
					m.Width, m.Height = int(w), int(h)
				}
				m.Refresh = int(f)
			}
		}
		e.list = append(e.list, m)
		e.handles = append(e.handles, hmon)
		return 1
	})
)

func enumerateMonitors() []Monitor {
	monitorEnumMu <- struct{}{}
	defer func() { <-monitorEnumMu }()
	e := &monitorEnum{}
	monitorEnumActive = e
	procEnumDisplayMonitors.Call(0, 0, monitorEnumCb, 0)
	monitorEnumActive = nil
	if len(e.list) == 0 {
		w, h := primaryScreenSize()
		return sortMonitors([]Monitor{{ID: `\\.\DISPLAY1`, Width: w, Height: h, Refresh: 60, Primary: true}})
	}
	assignD3DAdapters(e.list, e.handles)
	return sortMonitors(e.list)
}

var (
	d3d9DLL             = syscall.NewLazyDLL("d3d9.dll")
	procDirect3DCreate9 = d3d9DLL.NewProc("Direct3DCreate9")
)

const d3dSDKVersion = 32

// comMethod returns the address of method slot of a COM object's vtable.
func comMethod(obj unsafe.Pointer, slot uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, slot*unsafe.Sizeof(uintptr(0))))
}

// d3d9MonitorAdapters asks Direct3D 9 which adapter each monitor is, as a map
// from HMONITOR to 0-based adapter index. It returns nil when d3d9.dll isn't
// available or Direct3D can't be created.
//
// IDirect3D9 vtable: IUnknown takes slots 0-2 (QueryInterface, AddRef,
// Release); then 3 RegisterSoftwareDevice, 4 GetAdapterCount, ... and
// 15 GetAdapterMonitor.
func d3d9MonitorAdapters() map[uintptr]int {
	if procDirect3DCreate9.Find() != nil {
		return nil
	}
	d3d, _, _ := procDirect3DCreate9.Call(d3dSDKVersion)
	if d3d == 0 {
		return nil
	}
	obj := *(*unsafe.Pointer)(unsafe.Pointer(&d3d))
	defer syscall.SyscallN(*(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(obj), 2*unsafe.Sizeof(uintptr(0)))), d3d) // Release
	count, _, _ := syscall.SyscallN(comMethod(obj, 4), d3d)
	out := map[uintptr]int{}
	for i := uintptr(0); i < count && i < 64; i++ {
		if hmon, _, _ := syscall.SyscallN(comMethod(obj, 15), d3d, i); hmon != 0 {
			out[hmon] = int(i)
		}
	}
	return out
}

// assignD3DAdapters records each monitor's Direct3D 9 adapter index, matched
// by HMONITOR. Monitors Direct3D doesn't know keep Adapter nil and fall back
// to the launcher's order.
func assignD3DAdapters(ms []Monitor, handles []uintptr) {
	adapters := d3d9MonitorAdapters()
	if len(adapters) == 0 {
		return
	}
	for i := range ms {
		if i < len(handles) {
			if a, ok := adapters[handles[i]]; ok {
				adapter := a
				ms[i].Adapter = &adapter
			}
		}
	}
}
