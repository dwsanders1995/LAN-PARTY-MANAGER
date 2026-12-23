//go:build windows

package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gwUser32             = windows.NewLazySystemDLL("user32.dll")
	procFindWindowEx     = gwUser32.NewProc("FindWindowExW")
	procSetForeground    = gwUser32.NewProc("SetForegroundWindow")
	procGetForeground    = gwUser32.NewProc("GetForegroundWindow")
	procShowWindow       = gwUser32.NewProc("ShowWindow")
	procIsIconic         = gwUser32.NewProc("IsIconic")
	procKeybdEvent       = gwUser32.NewProc("keybd_event")
	procGetWindowRect    = gwUser32.NewProc("GetWindowRect")
	procPostMessage      = gwUser32.NewProc("PostMessageW")
	procMapVirtualKey    = gwUser32.NewProc("MapVirtualKeyW")
	procThreadDPIContext = gwUser32.NewProc("SetThreadDpiAwarenessContext")
	procXInputGetState   = windows.NewLazySystemDLL("xinput1_4.dll").NewProc("XInputGetState")
	procTimeBeginPeriod  = windows.NewLazySystemDLL("winmm.dll").NewProc("timeBeginPeriod")
	procTimeEndPeriod    = windows.NewLazySystemDLL("winmm.dll").NewProc("timeEndPeriod")
)

// joinPeriod is how long game windows are brought forward to finish joining.
const joinPeriod = 2 * time.Minute

// managedWindow is one player's game window while it is open.
type managedWindow struct {
	*seatWindow
	hwnd     uintptr
	fronted  bool
	turn     time.Time // when it was last brought forward to join
	placed   uintptr   // the windowed-mode window already moved onto its monitor
	placedAt time.Time // when it was first moved there
	joined   bool
	top      bool
	bridge   *padBridge
}

// manageGameWindows keeps every player's borderless game window in its place, sends each controller to its own window, and brings windows forward
// while they join: Call of Duty 4 never finishes joining a match until its
// window has been in front. It returns once stop is closed.
func manageGameWindows(ready <-chan *seatWindow, seats int, server string, stop <-chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procThreadDPIContext.Find() == nil {
		const perMonitorAwareV2 = ^uintptr(3) // -4: positions are real pixels
		procThreadDPIContext.Call(perMonitorAwareV2)
	}
	var wins []*managedWindow
	defer func() {
		for _, w := range wins {
			w.bridge.close()
		}
	}()
	joinEnd := time.Now().Add(joinPeriod)
	joining := true
	var handOver time.Time // until when to give the keyboard player the front
	var nextCheck time.Time
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case s := <-ready:
			wins = append(wins, &managedWindow{seatWindow: s})
			joinEnd = time.Now().Add(joinPeriod)
		case <-tick.C:
		}
		for _, w := range wins {
			hwnd := findGameWindow(w.pid)
			if hwnd != w.hwnd {
				w.bridge.close()
				w.hwnd, w.bridge, w.top = hwnd, nil, false
				if hwnd != 0 && w.seat.Pad != noPad {
					w.bridge = startPadBridge(w.seat.Pad, hwnd)
				}
			}
			switch {
			case hwnd == 0:
			case w.screen.mode == displayModeBorderless:
				makeBorderless(hwnd, w.screen.rect)
			case w.screen.mode == displayModeWindowed && (w.placed != hwnd || time.Since(w.placedAt) < windowedSettle):
				// Windowed: keep the title bar and borders, just open on the chosen monitor.
				// For a few seconds after that, move it back if the game moves it itself.
				if placeWindowed(hwnd, w.screen.rect) && w.placed != hwnd {
					w.placed, w.placedAt = hwnd, time.Now()
				}
			}
		}
		if len(wins) == 0 {
			continue
		}
		if !wins[0].fronted && wins[0].hwnd != 0 {
			wins[0].fronted = bringToFront(wins[0].hwnd)
		}
		if joining && time.Now().After(nextCheck) {
			nextCheck = time.Now().Add(1500 * time.Millisecond)
			if seats > 1 {
				joining = helpJoin(wins, seats, server) && time.Now().Before(joinEnd)
			} else {
				joining = !wins[0].fronted && time.Now().Before(joinEnd)
			}
			if !joining && seats > 1 { // the keyboard goes to whoever plays on it
				handOver = time.Now().Add(10 * time.Second)
			}
		}
		if time.Now().Before(handOver) {
			front := wins[0]
			for _, w := range wins {
				if w.seat.Pad == noPad {
					front = w
					break
				}
			}
			if front.hwnd == 0 || bringToFront(front.hwnd) {
				handOver = time.Time{}
			}
		}
		if seats > 1 {
			coverTaskbar(wins, joining)
		}
	}
}

// helpJoin brings the next window that is still joining to the front, and
// reports whether anyone is.
func helpJoin(wins []*managedWindow, seats int, server string) bool {
	pings := cod4Pings(server)
	var next *managedWindow
	left := seats - len(wins)
	for _, w := range wins {
		if ping, ok := pings[cod4StatusName(w.seat.Name)]; ok {
			w.joined = w.joined || ping < cod4Loading
			if !w.joined && w.hwnd != 0 && (next == nil || w.turn.Before(next.turn)) {
				next = w
			}
		}
		if !w.joined {
			left++
		}
	}
	if next != nil {
		bringToFront(next.hwnd)
		next.turn = time.Now()
	}
	return left > 0
}

// coverTaskbar keeps split screen windows above the taskbar while one of them
// is in use, and lets other windows cover them after switching away.
func coverTaskbar(wins []*managedWindow, joining bool) {
	fg, _, _ := procGetForeground.Call()
	top := joining
	for _, w := range wins {
		if w.hwnd != 0 && w.hwnd == fg {
			top = true
		}
	}
	for _, w := range wins {
		if w.hwnd == 0 || w.top == top {
			continue
		}
		after := ^uintptr(1) // HWND_NOTOPMOST
		if top {
			after = ^uintptr(0) // HWND_TOPMOST
		}
		const noSizeMoveActivate = 0x1 | 0x2 | 0x10 | 0x4000
		procSetWindowPos.Call(w.hwnd, after, 0, 0, 0, 0, noSizeMoveActivate)
		w.top = top
	}
}

// findGameWindow returns the visible Call of Duty 4 window of a program, or 0.
func findGameWindow(pid int) uintptr {
	class, _ := windows.UTF16PtrFromString("CoD4")
	var hwnd uintptr
	for {
		hwnd, _, _ = procFindWindowEx.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return 0
		}
		var owner uint32
		windows.GetWindowThreadProcessId(windows.HWND(hwnd), &owner)
		if visible, _, _ := procIsWindowVisible.Call(hwnd); owner == uint32(pid) && visible != 0 {
			return hwnd
		}
	}
}

// makeBorderless keeps the window without a frame and on t. The game puts both
// back when it changes its display settings, so this is called again and again.
func makeBorderless(hwnd uintptr, t ScreenRect) {
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 || t.W <= 0 || t.H <= 0 {
		return
	}
	const frame, noZOrderFrameChangedAsync = 0x00CF0000, 0x4 | 0x10 | 0x20 | 0x4000
	style, _, _ := procGetWindowLongW.Call(hwnd, gwlStyle)
	var r struct{ L, T, R, B int32 }
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if style&frame == 0 && int(r.L) == t.X && int(r.T) == t.Y && int(r.R-r.L) == t.W && int(r.B-r.T) == t.H {
		return
	}
	procSetWindowLongW.Call(hwnd, gwlStyle, style&^uintptr(frame))
	procSetWindowPos.Call(hwnd, 0, uintptr(t.X), uintptr(t.Y), uintptr(t.W), uintptr(t.H), noZOrderFrameChangedAsync)
}

// windowedSettle is how long after placing a windowed game window it is moved
// back if the game moves it while starting up. After that the player may move it.
const windowedSettle = 5 * time.Second

// placeWindowed moves a windowed game window onto t without changing its
// style, so its title bar and borders stay. It reports whether it is done: the
// window is on t (or was just moved there). A minimized window is left alone
// and tried again later, and once placed the player can move it freely.
func placeWindowed(hwnd uintptr, t ScreenRect) bool {
	if t.W <= 0 || t.H <= 0 {
		return true
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return false
	}
	var r struct{ L, T, R, B int32 }
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if int(r.L) == t.X && int(r.T) == t.Y && int(r.R-r.L) == t.W && int(r.B-r.T) == t.H {
		return true
	}
	const noZOrderNoActivate = 0x4 | 0x10 // SWP_NOZORDER | SWP_NOACTIVATE
	procSetWindowPos.Call(hwnd, 0, uintptr(int32(t.X)), uintptr(int32(t.Y)), uintptr(t.W), uintptr(t.H), noZOrderNoActivate)
	return true
}

func bringToFront(hwnd uintptr) bool {
	if fg, _, _ := procGetForeground.Call(); fg == hwnd {
		return true
	}
	const vkMenu, keyUp, swRestore = 0x12, 2, 9
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	// Windows lets a program change the front window only right after input,
	// so tap Alt around the call.
	procKeybdEvent.Call(vkMenu, 0, 0, 0)
	procSetForeground.Call(hwnd)
	procKeybdEvent.Call(vkMenu, 0, keyUp, 0)
	time.Sleep(200 * time.Millisecond)
	fg, _, _ := procGetForeground.Call()
	return fg == hwnd
}

// closeGameWindow asks a program's game window to close, as its X would.
func closeGameWindow(pid int) {
	const wmClose = 0x10
	if hwnd := findGameWindow(pid); hwnd != 0 {
		procPostMessage.Call(hwnd, wmClose, 0, 0)
	}
}

// xinputState is XINPUT_STATE.
type xinputState struct {
	Packet         uint32
	Buttons        uint16
	LT, RT         uint8
	LX, LY, RX, RY int16
}

func readPad(slot int) (xinputState, bool) {
	var s xinputState
	if procXInputGetState.Find() != nil {
		return s, false
	}
	r, _, _ := procXInputGetState.Call(uintptr(slot), uintptr(unsafe.Pointer(&s)))
	return s, r == 0
}

// connectedPads lists the Xbox-type controllers Windows sees.
func connectedPads() []int {
	var out []int
	for i := 0; i < 4; i++ {
		if _, ok := readPad(i); ok {
			out = append(out, i)
		}
	}
	return out
}

// padKeys is what each controller button types; the profile's bindings in
// cod4PadBinds give the keys their meaning. A also presses Enter and the
// direction pad the arrow keys, which is how the game's menus are used.
var padKeys = []struct {
	button uint16
	key    byte
}{
	{0x1000, ' '}, {0x1000, 0x0D}, // A: jump, select
	{0x2000, 'C'}, {0x4000, 'R'}, {0x8000, '1'}, // B, X, Y: crouch, use or reload, weapon
	{0x0200, 'G'}, {0x0100, 'Q'}, // RB, LB: grenades
	{0x0040, 0x10}, {0x0080, 'E'}, // sticks: sprint, melee
	{0x0010, 0x1B}, {0x0020, 0x09}, // Start, Back: menu, scores
	{0x0001, 0x26}, {0x0002, 0x28}, {0x0004, 0x25}, {0x0008, 0x27}, // direction pad
}

// padBridge types one controller's input into one game window.
type padBridge struct {
	slot int
	hwnd uintptr
	stop atomic.Bool
	done chan struct{}
	down [256]bool
}

func startPadBridge(slot int, hwnd uintptr) *padBridge {
	b := &padBridge{slot: slot, hwnd: hwnd, done: make(chan struct{})}
	go b.run()
	return b
}

func (b *padBridge) close() {
	if b != nil {
		b.stop.Store(true)
		<-b.done
	}
}

func (b *padBridge) set(key byte, on bool) {
	if b.down[key] == on {
		return
	}
	b.down[key] = on
	const mapToScan, wmKeyDown, wmKeyUp = 0, 0x100, 0x101
	scan, _, _ := procMapVirtualKey.Call(uintptr(key), mapToScan)
	l := uintptr(1) | scan<<16
	if key >= 0x21 && key <= 0x2E {
		l |= 1 << 24
	}
	msg := uintptr(wmKeyDown)
	if !on {
		msg, l = wmKeyUp, l|0xC0000000
	}
	procPostMessage.Call(b.hwnd, msg, uintptr(key), l)
}

func (b *padBridge) release() {
	for k := range b.down {
		b.set(byte(k), false)
	}
}

// lookShare is how much of the time the look key is held for a stick
// position, from -1 to 1. Small pushes turn slowly.
func lookShare(v int16) float64 {
	const dead = 0.22
	a := float64(v) / 32767
	m := math.Abs(a)
	if m < dead {
		return 0
	}
	return math.Copysign(math.Pow(math.Min(1, (m-dead)/(1-dead)), 1.5), a)
}

func (b *padBridge) run() {
	defer close(b.done)
	defer b.release()
	procTimeBeginPeriod.Call(1)
	defer procTimeEndPeriod.Call(1)
	const push, trigger = 12000, 60
	const pulse = 24 * time.Millisecond
	start := time.Now()
	for !b.stop.Load() {
		s, ok := readPad(b.slot)
		if !ok { // unplugged: let go of everything until it is back
			b.release()
			time.Sleep(500 * time.Millisecond)
			continue
		}
		b.set('W', s.LY > push)
		b.set('S', s.LY < -push)
		b.set('D', s.LX > push)
		b.set('A', s.LX < -push)
		phase := float64(time.Since(start)%pulse) / float64(pulse)
		x, y := lookShare(s.RX), lookShare(s.RY)
		b.set('L', x > phase)
		b.set('J', -x > phase)
		b.set('I', y > phase)
		b.set('K', -y > phase)
		b.set(0x78, s.RT > trigger) // F9
		b.set(0x79, s.LT > trigger) // F10
		for _, k := range padKeys {
			b.set(k.key, s.Buttons&k.button != 0)
		}
		time.Sleep(3 * time.Millisecond)
	}
}

// linkFolder makes dst a junction to the folder src. Unlike a symbolic link,
// it needs no special rights.
func linkFolder(src, dst string) error {
	target, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dst, 0o755); err != nil {
		return err
	}
	fail := func(err error) error {
		os.Remove(dst)
		return &os.PathError{Op: "link", Path: dst, Err: err}
	}
	path, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return fail(err)
	}
	h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fail(err)
	}
	defer windows.CloseHandle(h)
	real := utf16.Encode([]rune(`\??\` + target))
	shown := utf16.Encode([]rune(target))
	names := append(append(append(real, 0), shown...), 0)
	le := binary.LittleEndian
	buf := le.AppendUint32(nil, windows.IO_REPARSE_TAG_MOUNT_POINT)
	for _, v := range []int{8 + 2*len(names), 0, 0, 2 * len(real), 2 * (len(real) + 1), 2 * len(shown)} {
		buf = le.AppendUint16(buf, uint16(v))
	}
	for _, c := range names {
		buf = le.AppendUint16(buf, c)
	}
	var n uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &n, nil); err != nil {
		windows.CloseHandle(h)
		return fail(err)
	}
	return nil
}

func isFolderLink(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	return err == nil && attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
