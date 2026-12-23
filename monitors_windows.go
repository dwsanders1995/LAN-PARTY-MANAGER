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
	list []Monitor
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
	return sortMonitors(e.list)
}
