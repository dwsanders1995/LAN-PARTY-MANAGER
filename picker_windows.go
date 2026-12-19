package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")
	ole32   = syscall.NewLazyDLL("ole32.dll")
	user32  = syscall.NewLazyDLL("user32.dll")

	procSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	procCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	procCoUninitialize       = ole32.NewProc("CoUninitialize")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	procGetForegroundWindow  = user32.NewProc("GetForegroundWindow")
)

// browseInfo is the Windows BROWSEINFOW structure.
type browseInfo struct {
	owner       uintptr
	root        uintptr
	displayName *uint16
	title       *uint16
	flags       uint32
	callback    uintptr
	param       uintptr
	image       int32
}

const (
	bifReturnOnlyFSDirs = 0x0001
	bifNewDialogStyle   = 0x0040
	bifNoNewFolder      = 0x0200
)

// pickFolder shows the Windows folder picker in front of the lobby window
// and returns the chosen folder, or "" if the player cancelled. It calls the
// Windows shell directly, so no helper program is started.
func pickFolder(title string) (string, error) {
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		// The picker needs a single-threaded COM apartment on its own OS thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
		defer procCoUninitialize.Call()

		owner, _, _ := procGetForegroundWindow.Call() // the lobby window the player just clicked in
		name := make([]uint16, 260)
		t, _ := syscall.UTF16PtrFromString(title)
		bi := browseInfo{
			owner:       owner,
			displayName: &name[0],
			title:       t,
			flags:       bifReturnOnlyFSDirs | bifNewDialogStyle | bifNoNewFolder,
		}
		pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			done <- result{} // cancelled
			return
		}
		defer procCoTaskMemFree.Call(pidl)
		path := make([]uint16, 32768)
		ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&path[0])))
		if ok == 0 {
			done <- result{err: errPickNotFolder}
			return
		}
		done <- result{path: syscall.UTF16ToString(path)}
	}()
	r := <-done
	return r.path, r.err
}
