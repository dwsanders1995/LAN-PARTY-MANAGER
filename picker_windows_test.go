package main

import (
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func unsafePointer(p *uint16) unsafe.Pointer { return unsafe.Pointer(p) }

// TestPickFolderOpens opens the real folder picker and closes it again.
// It shows a window, so it only runs when LAN_TEST_PICKER=1.
func TestPickFolderOpens(t *testing.T) {
	if os.Getenv("LAN_TEST_PICKER") != "1" {
		t.Skip("set LAN_TEST_PICKER=1 to open the folder picker")
	}
	findWindow := user32.NewProc("FindWindowW")
	postMessage := user32.NewProc("PostMessageW")
	class, _ := syscall.UTF16PtrFromString("#32770")
	seen := make(chan bool, 1)
	go func() {
		for i := 0; i < 50; i++ {
			time.Sleep(100 * time.Millisecond)
			if hwnd, _, _ := findWindow.Call(uintptr(unsafePointer(class)), 0); hwnd != 0 {
				postMessage.Call(hwnd, 0x0010, 0, 0) // WM_CLOSE
				seen <- true
				return
			}
		}
		seen <- false
	}()
	path, err := pickFolder("Test picker")
	if !<-seen {
		t.Fatal("the folder picker window never appeared")
	}
	if err != nil || path != "" {
		t.Fatalf("closing the picker = %q, %v; want a cancel", path, err)
	}
}
