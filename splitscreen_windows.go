//go:build windows

package main

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32Split                  = syscall.NewLazyDLL("user32.dll")
	procGetSystemMetrics         = user32Split.NewProc("GetSystemMetrics")
	procEnumWindows              = user32Split.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32Split.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32Split.NewProc("IsWindowVisible")
	procGetWindowLongW           = user32Split.NewProc("GetWindowLongW")
	procSetWindowLongW           = user32Split.NewProc("SetWindowLongW")
	procSetWindowPos             = user32Split.NewProc("SetWindowPos")
	procGetWindow                = user32Split.NewProc("GetWindow")
)

const (
	smCXScreen = 0
	smCYScreen = 1

	gwlStyle   = ^uintptr(15) // -16
	gwlExStyle = ^uintptr(19) // -20
	gwOwner    = 4

	wsCaption     = 0x00C00000
	wsThickFrame  = 0x00040000
	wsMinimizeBox = 0x00020000
	wsMaximizeBox = 0x00010000
	wsSysMenu     = 0x00080000

	wsExDlgModalFrame = 0x00000001
	wsExClientEdge    = 0x00000200
	wsExStaticEdge    = 0x00020000

	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
)

func primaryScreenSize() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(smCXScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if w == 0 || h == 0 {
		return 1920, 1080
	}
	return int(w), int(h)
}

type enumWindowSearch struct {
	pid  uint32
	hwnd uintptr
}

var (
	enumMu       sync.Mutex
	enumActive   = map[uintptr]*enumWindowSearch{}
	enumNextID   uintptr
	enumCallback = syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
		enumMu.Lock()
		s := enumActive[lparam]
		enumMu.Unlock()
		if s == nil {
			return 0
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid != s.pid {
			return 1
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		owner, _, _ := procGetWindow.Call(hwnd, gwOwner)
		if owner != 0 {
			return 1
		}
		s.hwnd = hwnd
		return 0 // stop enumeration
	})
)

func findMainWindowForPID(pid int) uintptr {
	if pid <= 0 {
		return 0
	}
	search := &enumWindowSearch{pid: uint32(pid)}
	enumMu.Lock()
	enumNextID++
	id := enumNextID
	enumActive[id] = search
	enumMu.Unlock()
	defer func() {
		enumMu.Lock()
		delete(enumActive, id)
		enumMu.Unlock()
	}()
	procEnumWindows.Call(enumCallback, id)
	return search.hwnd
}

func applyBorderlessRect(hwnd uintptr, rect ScreenRect) {
	if hwnd == 0 {
		return
	}
	style, _, _ := procGetWindowLongW.Call(hwnd, gwlStyle)
	if style != 0 {
		newStyle := style &^ (wsCaption | wsThickFrame | wsMinimizeBox | wsMaximizeBox | wsSysMenu)
		if newStyle != style {
			procSetWindowLongW.Call(hwnd, gwlStyle, newStyle)
		}
	}
	exStyle, _, _ := procGetWindowLongW.Call(hwnd, gwlExStyle)
	if exStyle != 0 {
		newEx := exStyle &^ (wsExDlgModalFrame | wsExClientEdge | wsExStaticEdge)
		if newEx != exStyle {
			procSetWindowLongW.Call(hwnd, gwlExStyle, newEx)
		}
	}
	procSetWindowPos.Call(
		hwnd,
		0,
		uintptr(rect.X),
		uintptr(rect.Y),
		uintptr(rect.W),
		uintptr(rect.H),
		swpNoZOrder|swpNoActivate|swpFrameChanged,
	)
}

// tileProcessWindow polls briefly for the game process's visible top-level
// window, strips its title bar/borders, and places it at rect.
func tileProcessWindow(pid int, rect ScreenRect, stop <-chan struct{}) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-stop:
			return
		default:
		}
		if hwnd := findMainWindowForPID(pid); hwnd != 0 {
			applyBorderlessRect(hwnd, rect)
			// Re-apply once after the OpenGL context finishes initializing.
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-stop:
				return
			}
			if hwnd2 := findMainWindowForPID(pid); hwnd2 != 0 {
				applyBorderlessRect(hwnd2, rect)
			}
			return
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-stop:
			return
		}
	}
}

// placeProcessWindow polls briefly for the process's visible top-level window
// and moves it to rect, stripping its borders first when borderless is set.
func placeProcessWindow(pid int, rect ScreenRect, borderless bool, stop <-chan struct{}) {
	if pid <= 0 {
		return
	}
	if borderless {
		tileProcessWindow(pid, rect, stop)
		return
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-stop:
			return
		default:
		}
		if hwnd := findMainWindowForPID(pid); hwnd != 0 {
			procSetWindowPos.Call(hwnd, 0, uintptr(rect.X), uintptr(rect.Y), uintptr(rect.W), uintptr(rect.H), swpNoZOrder|swpNoActivate)
			return
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-stop:
			return
		}
	}
}
