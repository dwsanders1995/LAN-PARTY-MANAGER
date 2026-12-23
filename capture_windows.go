package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Capturing Spotify's sound on the host, so players on other PCs hear the
// music. Windows 10 version 2004 and later can capture the sound of one
// program (and the programs it starts) with process loopback, so game
// sounds, Discord and system sounds stay out of the stream.

var (
	modMmdevapi                 = windows.NewLazySystemDLL("Mmdevapi.dll")
	procActivateAudioInterfaceA = modMmdevapi.NewProc("ActivateAudioInterfaceAsync")
)

var (
	iidIUnknown       = mustGUID("{00000000-0000-0000-C000-000000000046}")
	iidIAgileObject   = mustGUID("{94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90}")
	iidCompletion     = mustGUID("{41D949AB-9862-444A-80F6-C261334DA5EB}") // IActivateAudioInterfaceCompletionHandler
	iidIAudioClient   = mustGUID("{1CB9AD4C-DBFA-4C32-B178-C2F568A703B2}")
	iidCaptureClient  = mustGUID("{C8ADBD64-E71E-48A0-A4DE-185C395CD317}")
	processLoopbackID = "VAD\\Process_Loopback"
)

const (
	audclntStreamflagsLoopback      = 0x00020000
	audclntStreamflagsEventCallback = 0x00040000
	audclntStreamflagsSrcDefault    = 0x08000000
	audclntStreamflagsAutoConvert   = 0x80000000
	audclntBufferflagsSilent        = 0x2
	activationTypeProcessLoopback   = 1
	loopbackIncludeProcessTree      = 0
	vtBlob                          = 65
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	Size           uint16
}

type activationParams struct {
	ActivationType  uint32
	TargetProcessID uint32
	LoopbackMode    uint32
}

// propVariantBlob is a PROPVARIANT holding a BLOB, laid out for 64-bit Windows.
type propVariantBlob struct {
	VT       uint16
	_        [3]uint16
	Size     uint32
	_        uint32
	BlobData uintptr
}

// comObj is any COM interface pointer: its first word points at its methods.
type comObj struct{ vtbl *[32]uintptr }

func (o *comObj) call(method int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comObj) release() {
	if o != nil {
		o.call(2)
	}
}

func hresultErr(what string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s failed (0x%08X)", what, uint32(hr))
}

// ptrFromUintptr turns a pointer that Windows passed to a callback (or returned
// from a COM call) as a uintptr back into a Go pointer. Going through the
// address of the local variable keeps the conversion valid for go vet.
func ptrFromUintptr[T any](p uintptr) *T {
	return *(**T)(unsafe.Pointer(&p))
}

// The completion handler ActivateAudioInterfaceAsync calls when it's done.
// One handler serves every capture; done carries the finished operation.
type completionHandler struct {
	vtbl *[4]uintptr
	done chan *comObj
}

var (
	handlerOnce  sync.Once
	handlerVtbl  [4]uintptr
	handler      *completionHandler
	activateLock sync.Mutex // one activation at a time shares the handler
)

func completion() *completionHandler {
	handlerOnce.Do(func() {
		handlerVtbl = [4]uintptr{
			syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
				g := *ptrFromUintptr[windows.GUID](riid)
				if g == iidIUnknown || g == iidIAgileObject || g == iidCompletion {
					*ptrFromUintptr[uintptr](ppv) = this
					return 0
				}
				*ptrFromUintptr[uintptr](ppv) = 0
				return 0x80004002 // E_NOINTERFACE
			}),
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // AddRef
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // Release
			syscall.NewCallback(func(this, op uintptr) uintptr { // ActivateCompleted
				o := ptrFromUintptr[comObj](op)
				o.call(1) // keep the operation until we read it
				select {
				case handler.done <- o:
				default:
					o.release()
				}
				return 0
			}),
		}
		handler = &completionHandler{vtbl: &handlerVtbl, done: make(chan *comObj, 1)}
	})
	return handler
}

// spotifyPID finds the main Spotify.exe: the one not started by another Spotify.exe.
func spotifyPID() uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	spotify := map[uint32]uint32{} // pid -> parent
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "Spotify.exe") {
			spotify[e.ProcessID] = e.ParentProcessID
		}
	}
	best := uint32(0)
	for pid, parent := range spotify {
		if _, child := spotify[parent]; !child && (best == 0 || pid < best) {
			best = pid
		}
	}
	return best
}

func processAlive(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

func captureSupported() bool {
	maj, _, build := windows.RtlGetNtVersionNumbers()
	build &= 0xffff
	return maj > 10 || (maj == 10 && build >= 19041)
}

var errNoSpotify = errors.New("Spotify isn't open on the host's PC")

// startCapture captures Spotify's sound as 16-bit stereo PCM at
// streamRate and hands it to emit in small chunks. emit gets an empty chunk
// about every second while Spotify is quiet, and nil when Spotify closes;
// capture stops once emit returns false. startCapture returns once capture
// has started, or why it couldn't.
func startCapture(emit func([]byte) bool) error {
	if !captureSupported() {
		return errors.New("streaming the music needs Windows 10 version 2004 or later on the host's PC")
	}
	if err := modMmdevapi.Load(); err != nil {
		return err
	}
	pid := spotifyPID()
	if pid == 0 {
		return errNoSpotify
	}
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
		defer windows.CoUninitialize()
		client, capture, event, err := openCapture(pid)
		if err != nil {
			started <- err
			return
		}
		defer windows.CloseHandle(event)
		defer client.release()
		defer capture.release()
		if err := hresultErr("Starting the capture", client.call(10)); err != nil {
			started <- err
			return
		}
		defer client.call(11) // Stop
		started <- nil
		captureLoop(pid, capture, event, emit)
	}()
	return <-started
}

func openCapture(pid uint32) (client, capture *comObj, event windows.Handle, err error) {
	h := completion()
	activateLock.Lock()
	defer activateLock.Unlock()
	select { // an activation that finished after we gave up on it
	case old := <-h.done:
		old.release()
	default:
	}
	params := activationParams{ActivationType: activationTypeProcessLoopback, TargetProcessID: pid, LoopbackMode: loopbackIncludeProcessTree}
	pv := propVariantBlob{VT: vtBlob, Size: uint32(unsafe.Sizeof(params)), BlobData: uintptr(unsafe.Pointer(&params))}
	path, _ := windows.UTF16PtrFromString(processLoopbackID)
	var op *comObj
	hr, _, _ := procActivateAudioInterfaceA.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&iidIAudioClient)),
		uintptr(unsafe.Pointer(&pv)), uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(&params)
	if err = hresultErr("Opening Spotify's sound", hr); err != nil {
		return
	}
	var done *comObj
	select {
	case done = <-h.done:
	case <-time.After(10 * time.Second):
		op.release()
		return nil, nil, 0, errors.New("Windows didn't open Spotify's sound in time")
	}
	defer done.release()
	defer op.release()
	var result uintptr
	var unk *comObj
	if err = hresultErr("Opening Spotify's sound", done.call(3, uintptr(unsafe.Pointer(&result)), uintptr(unsafe.Pointer(&unk)))); err != nil {
		return
	}
	if err = hresultErr("Opening Spotify's sound", result); err != nil {
		return
	}
	client = unk
	format := waveFormatEx{FormatTag: 1, Channels: streamChannels, SamplesPerSec: streamRate,
		BitsPerSample: 16, BlockAlign: streamChannels * 2, AvgBytesPerSec: streamRate * streamChannels * 2}
	flags := uintptr(audclntStreamflagsLoopback | audclntStreamflagsEventCallback | audclntStreamflagsAutoConvert | audclntStreamflagsSrcDefault)
	const bufferDuration = 2_000_000 // 200 ms, in 100 ns units
	if err = hresultErr("Setting up the capture", client.call(3, 0, flags, bufferDuration, 0, uintptr(unsafe.Pointer(&format)), 0)); err != nil {
		client.release()
		return nil, nil, 0, err
	}
	if event, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		client.release()
		return nil, nil, 0, err
	}
	if err = hresultErr("Setting up the capture", client.call(13, uintptr(event))); err != nil {
		windows.CloseHandle(event)
		client.release()
		return nil, nil, 0, err
	}
	if err = hresultErr("Setting up the capture", client.call(14, uintptr(unsafe.Pointer(&iidCaptureClient)), uintptr(unsafe.Pointer(&capture)))); err != nil {
		windows.CloseHandle(event)
		client.release()
		return nil, nil, 0, err
	}
	return client, capture, event, nil
}

func captureLoop(pid uint32, capture *comObj, event windows.Handle, emit func([]byte) bool) {
	quiet := time.Now()
	for {
		windows.WaitForSingleObject(event, 200)
		got := false
		for {
			var packet uint32
			if int32(capture.call(5, uintptr(unsafe.Pointer(&packet)))) < 0 {
				emit(nil)
				return
			}
			if packet == 0 {
				break
			}
			var data uintptr
			var frames, flags uint32
			if int32(capture.call(3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0)) < 0 {
				emit(nil)
				return
			}
			n := int(frames) * streamChannels * 2
			chunk := make([]byte, n)
			if flags&audclntBufferflagsSilent == 0 && data != 0 && n > 0 {
				copy(chunk, unsafe.Slice(ptrFromUintptr[byte](data), n))
			}
			capture.call(4, uintptr(frames))
			if n > 0 {
				got = true
				if !emit(chunk) {
					return
				}
			}
		}
		if got {
			quiet = time.Now()
		} else if time.Since(quiet) > time.Second {
			quiet = time.Now()
			if !processAlive(pid) {
				emit(nil)
				return
			}
			if !emit([]byte{}) {
				return
			}
		}
	}
}
