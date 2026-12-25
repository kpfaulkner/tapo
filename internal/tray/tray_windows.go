// Package tray shows an icon beside the Windows clock, and notifications.
package tray

import (
	_ "embed"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Supported says whether this system can show the icon and notifications.
const Supported = true

//go:embed icon.png
var iconPNG []byte

const className = "TapoEnergyMonitorTray"

// From the Windows headers.
const (
	wmDestroy = 0x0002
	wmClose   = 0x0010
	wmUser    = 0x0400
	wmIcon    = 0x8000 + 1 // our own: something happened to the icon

	ninSelect           = wmUser + 0
	ninKeySelect        = wmUser + 1
	ninBalloonUserClick = wmUser + 5

	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4

	nifMessage = 0x01
	nifIcon    = 0x02
	nifTip     = 0x04
	nifInfo    = 0x10
	nifShowTip = 0x80

	niifUser             = 0x04
	niifLargeIcon        = 0x20
	niifRespectQuietTime = 0x80

	notifyIconVersion4 = 4

	smCxIcon      = 11
	smCxSmallIcon = 49
	swRestore     = 9
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procShellNotifyIcon          = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClassEx          = user32.NewProc("RegisterClassExW")
	procUnregisterClass          = user32.NewProc("UnregisterClassW")
	procCreateWindowEx           = user32.NewProc("CreateWindowExW")
	procDefWindowProc            = user32.NewProc("DefWindowProcW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procPostMessage              = user32.NewProc("PostMessageW")
	procGetMessage               = user32.NewProc("GetMessageW")
	procDispatchMessage          = user32.NewProc("DispatchMessageW")
	procRegisterWindowMessage    = user32.NewProc("RegisterWindowMessageW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procFindWindow               = user32.NewProc("FindWindowW")
	procIsIconic                 = user32.NewProc("IsIconic")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
)

type wndClassEx struct {
	size, style            uint32
	wndProc                uintptr
	clsExtra, wndExtra     int32
	instance, icon, cursor windows.Handle
	background             windows.Handle
	menuName, className    *uint16
	iconSmall              windows.Handle
}

type message struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
}

type notifyIconData struct {
	size             uint32
	hwnd             windows.HWND
	id               uint32
	flags            uint32
	callbackMessage  uint32
	icon             windows.Handle
	tip              [128]uint16
	state, stateMask uint32
	info             [256]uint16
	version          uint32
	infoTitle        [64]uint16
	infoFlags        uint32
	guid             windows.GUID
	balloonIcon      windows.Handle
}

// Tray is an icon beside the clock.
type Tray struct {
	name    string
	onClick func()
	onError func(error)
	done    chan struct{} // closed when the thread has ended

	icon, largeIcon windows.Handle
	created         uint32 // message that Explorer has started

	mu    sync.Mutex
	hwnd  windows.HWND // zero if it could not be made, or is gone
	added bool         // the icon is there
	err   error        // why there is no window
}

// New shows an icon with a name. onClick is called when it or a notification is
// clicked, and onError with problems. Neither may take long. A problem does not
// stop the rest of the program.
func New(name string, onClick func(), onError func(error)) *Tray {
	t := &Tray{name: name, onClick: onClick, onError: onError, done: make(chan struct{})}
	ready := make(chan struct{})
	go t.run(ready)
	<-ready
	return t
}

// run owns the window, which belongs to the thread that made it.
func (t *Tray) run(ready chan<- struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)
	class, _ := windows.UTF16PtrFromString(className)
	err := t.open(class)
	if err != nil {
		t.err = fmt.Errorf("icon beside the clock: %w", err)
		t.onError(t.err)
	}
	close(ready)
	if err != nil {
		return
	}
	var m message
	for {
		// It returns 0 to quit, and -1 for an error.
		if r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			break
		}
		_, _, _ = procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	_, _, _ = procUnregisterClass.Call(uintptr(unsafe.Pointer(class)), 0)
	for _, icon := range []windows.Handle{t.icon, t.largeIcon} {
		if icon != 0 {
			_, _, _ = procDestroyIcon.Call(uintptr(icon))
		}
	}
}

func (t *Tray) open(class *uint16) error {
	for _, dll := range []*windows.LazyDLL{user32, shell32} {
		if err := dll.Load(); err != nil {
			return err
		}
	}
	t.icon, t.largeIcon = loadIcon(smCxSmallIcon), loadIcon(smCxIcon)
	created, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(created)))
	t.created = uint32(r)

	c := wndClassEx{wndProc: windows.NewCallback(t.handle), className: class}
	c.size = uint32(unsafe.Sizeof(c))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return err
	}
	// It is never shown. It can't be a message-only window, as those are not told
	// when Explorer has started.
	title, _ := windows.UTF16PtrFromString(className)
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hwnd = windows.HWND(hwnd)
	// This fails if Explorer has not started yet, and is then done when it has.
	_ = t.add()
	return nil
}

// loadIcon returns the icon at the size of a system metric, or zero.
func loadIcon(metric uintptr) windows.Handle {
	size, _, _ := procGetSystemMetrics.Call(metric)
	const version = 0x00030000
	icon, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&iconPNG[0])), uintptr(len(iconPNG)),
		1, version, size, size, 0)
	return windows.Handle(icon)
}

// handle is the window procedure.
func (t *Tray) handle(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch {
	case msg == wmIcon:
		switch uint32(lParam & 0xffff) {
		case ninSelect, ninKeySelect, ninBalloonUserClick:
			t.onClick()
		}
		return 0
	case msg == t.created && msg != 0:
		t.mu.Lock()
		t.added = false
		err := t.add()
		t.mu.Unlock()
		if err != nil {
			t.onError(fmt.Errorf("icon beside the clock: %w", err))
		}
		return 0
	case msg == wmClose:
		t.mu.Lock()
		d := t.data()
		_ = notifyIcon(nimDelete, &d)
		t.hwnd, t.added = 0, false
		t.mu.Unlock()
		_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
		return 0
	case msg == wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

func (t *Tray) data() notifyIconData {
	d := notifyIconData{hwnd: t.hwnd, id: 1}
	d.size = uint32(unsafe.Sizeof(d))
	return d
}

// add adds the icon if it is not there. t.mu must be held.
func (t *Tray) add() error {
	if t.added {
		return nil
	}
	d := t.data()
	d.flags = nifMessage | nifIcon | nifTip | nifShowTip
	d.callbackMessage, d.icon = wmIcon, t.icon
	setText(d.tip[:], t.name)
	if err := notifyIcon(nimAdd, &d); err != nil {
		return err
	}
	t.added = true
	d = t.data()
	d.version = notifyIconVersion4
	return notifyIcon(nimSetVersion, &d)
}

var errSwitchedOff = errors.New("they are switched off in Windows. Turn them on in Settings, System, Notifications")

// switchedOff reports whether the user has switched off notifications for all
// programs. Windows then ignores them without an error. It does not say if that
// was done for this program only.
func switchedOff() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\PushNotifications`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer func() { _ = k.Close() }()
	enabled, _, err := k.GetIntegerValue("ToastEnabled")
	return err == nil && enabled == 0
}

// Notify shows a notification.
func (t *Tray) Notify(title, text string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	if t.hwnd == 0 {
		return errors.New("the icon beside the clock is gone")
	}
	if err := t.add(); err != nil {
		return err
	}
	d := t.data()
	d.flags = nifInfo
	d.infoFlags = niifUser | niifLargeIcon | niifRespectQuietTime
	d.balloonIcon = t.largeIcon
	setText(d.infoTitle[:], title)
	setText(d.info[:], text)
	if err := notifyIcon(nimModify, &d); err != nil {
		return err
	}
	if switchedOff() {
		return errSwitchedOff
	}
	return nil
}

// Close removes the icon.
func (t *Tray) Close() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessage.Call(uintptr(hwnd), wmClose, 0, 0)
	}
	<-t.done
}

func notifyIcon(action uintptr, d *notifyIconData) error {
	if ok, _, _ := procShellNotifyIcon.Call(action, uintptr(unsafe.Pointer(d))); ok == 0 {
		return errors.New("Windows refused it") // it gives no reason
	}
	return nil
}

// setText puts as much of s in dst as fits with the zero at the end.
func setText(dst []uint16, s string) {
	n := 0
	for _, r := range s {
		u := utf16.AppendRune(nil, r)
		if n+len(u) >= len(dst) {
			break
		}
		n += copy(dst[n:], u)
	}
	dst[n] = 0
}

// ShowWindow brings the window with a title to the front, and reports whether
// there is one.
func ShowWindow(title string) bool {
	p, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return false
	}
	hwnd, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(p)))
	if hwnd == 0 {
		return false
	}
	if minimised, _, _ := procIsIconic.Call(hwnd); minimised != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	return true
}
