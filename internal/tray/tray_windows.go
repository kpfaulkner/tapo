package tray

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/kpfaulkner/tapo/internal/appicon"
	"github.com/kpfaulkner/tapo/internal/traymenu"
)

// Supported says whether this system can show the icon and notifications.
const Supported = true

const className = "TapoEnergyMonitorTray"

// From the Windows headers.
const (
	wmNull          = 0x0000
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmSettingChange = 0x001a
	wmContextMenu   = 0x007b
	wmDisplayChange = 0x007e
	wmTimer         = 0x0113
	wmDPIChanged    = 0x02e0
	wmUser          = 0x0400
	wmIcon          = 0x8000 + 1 // our own: something happened to the icon
	wmUpdate        = 0x8000 + 2 // our own: there may be something new to show
	wmAddAgain      = 0x8000 + 3 // our own: Explorer has started

	ninSelect           = wmUser + 0
	ninKeySelect        = wmUser + 1
	ninBalloonHide      = wmUser + 3
	ninBalloonTimeout   = wmUser + 4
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

	perMonitorAwareV2 = ^uintptr(3) // -4

	// How long an icon that is switched off stays for a notification, if Windows
	// does not say that it is gone.
	notificationTime = time.Minute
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
	procSetTimer                 = user32.NewProc("SetTimer")
	procKillTimer                = user32.NewProc("KillTimer")

	// Windows 10 has had these since 2016.
	procSetThreadDpiAwarenessContext = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetDpiForWindow              = user32.NewProc("GetDpiForWindow")
	procGetSystemMetricsForDpi       = user32.NewProc("GetSystemMetricsForDpi")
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

// system is what the icon asks of Windows that shows on the screen. Tests replace
// it.
type system struct {
	notifyIcon  func(action uintptr, d *notifyIconData) error
	switchedOff func() bool
	// choose shows a menu at a place on the screen, and returns what is chosen, or 0.
	choose func(hwnd windows.HWND, menu uintptr, x, y int32) uintptr
	ask    func(title, question string) bool
}

// Tray is an icon beside the clock.
type Tray struct {
	system
	name    string
	actions Actions
	done    chan struct{} // closed when the thread has ended
	created uint32        // message that Explorer has started
	inMenu  bool          // the menu or its question is open. Only for the thread.

	// What to show. It has its own lock, as the other can be held for as long as
	// Explorer takes to answer, and Show must not wait for that.
	wantMu sync.Mutex
	menu   traymenu.Menu
	shown  bool

	mu        sync.Mutex
	hwnd      windows.HWND // zero if it could not be made, or is gone
	err       error        // why there is no window
	added     bool         // the icon is there
	notifying time.Time    // a notification may show until then
	icon      windows.Handle
	iconSize  int
	iconMark  appicon.Mark
	tip       string
}

// New makes an icon with a name, which is there if shown is true. A problem does
// not stop the rest of the program.
func New(name string, shown bool, a Actions) *Tray {
	return newTray(name, shown, a, system{notifyIcon, switchedOff, choose, ask})
}

func newTray(name string, shown bool, a Actions, s system) *Tray {
	t := &Tray{system: s, name: name, shown: shown, actions: a, done: make(chan struct{})}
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
		t.actions.Problem(t.err)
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
	destroyIcon(t.icon)
}

func (t *Tray) open(class *uint16) error {
	for _, dll := range []*windows.LazyDLL{user32, shell32} {
		if err := dll.Load(); err != nil {
			return err
		}
	}
	if procSetThreadDpiAwarenessContext.Find() == nil {
		// Without this, Windows gives sizes for 100 % and stretches the result.
		_, _, _ = procSetThreadDpiAwarenessContext.Call(perMonitorAwareV2)
	}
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
	t.hwnd = windows.HWND(hwnd)
	t.mu.Unlock()
	// This fails if Explorer has not started yet, and is then done when it has.
	_ = t.update()
	return nil
}

// iconSize returns the size in pixels of a system metric, on the screen with the
// clock.
func iconSize(metric uintptr) int {
	if procGetSystemMetricsForDpi.Find() == nil && procGetDpiForWindow.Find() == nil {
		class, _ := windows.UTF16PtrFromString("Shell_TrayWnd")
		if taskbar, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(class)), 0); taskbar != 0 {
			if dpi, _, _ := procGetDpiForWindow.Call(taskbar); dpi != 0 {
				if size, _, _ := procGetSystemMetricsForDpi.Call(metric, dpi); size != 0 {
					return min(int(size), 256)
				}
			}
		}
	}
	size, _, _ := procGetSystemMetrics.Call(metric)
	return min(cmp.Or(int(size), 16), 256)
}

// makeIcon returns the icon as Windows wants it, or zero.
func makeIcon(size int, mark appicon.Mark) windows.Handle {
	png := appicon.PNG(size, mark)
	const version = 0x00030000
	icon, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&png[0])), uintptr(len(png)),
		1, version, uintptr(size), uintptr(size), 0)
	return windows.Handle(icon)
}

func destroyIcon(icon windows.Handle) {
	if icon != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(icon))
	}
}

// Show changes what the icon and its menu show, and whether the icon is there.
// It does not wait for that to happen.
func (t *Tray) Show(m traymenu.Menu, shown bool) {
	t.wantMu.Lock()
	changed := shown != t.shown || !reflect.DeepEqual(m, t.menu)
	t.menu, t.shown = m, shown
	t.wantMu.Unlock()
	if changed {
		t.post(wmUpdate)
	}
}

// post sends a message to the window, if there is one. t.mu may be held for as
// long as Explorer takes, so this does not wait for it.
func (t *Tray) post(msg uintptr) {
	go func() {
		t.mu.Lock()
		hwnd := t.hwnd
		t.mu.Unlock()
		if hwnd != 0 {
			_, _, _ = procPostMessage.Call(uintptr(hwnd), msg, 0, 0)
		}
	}()
}

// update makes the icon look as it should, and adds or removes it.
func (t *Tray) update() error {
	t.wantMu.Lock()
	shown := t.shown
	t.wantMu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hwnd == 0 {
		return nil
	}
	_, _, _ = procKillTimer.Call(uintptr(t.hwnd), 1)
	if !shown {
		left := time.Until(t.notifying)
		switch {
		case !t.added:
			return nil
		case left <= 0:
			t.remove()
			return nil
		}
		_, _, _ = procSetTimer.Call(uintptr(t.hwnd), 1, uintptr(left.Milliseconds()+1), 0)
	}

	changed, old := t.prepare()
	defer destroyIcon(old)
	if !t.added {
		return t.add()
	}
	if !changed {
		return nil
	}
	d := t.data()
	t.describe(&d)
	if err := t.notifyIcon(nimModify, &d); err != nil {
		// It is gone, for example as Explorer did not answer in time earlier.
		t.added = false
		return t.add()
	}
	return nil
}

// prepare makes the image and text of the icon. It reports whether they have
// changed, and returns the image that is to be destroyed after replacing it, or
// zero. t.mu must be held.
func (t *Tray) prepare() (changed bool, old windows.Handle) {
	t.wantMu.Lock()
	tip, mark := cmp.Or(t.menu.Tip, t.name), t.menu.Mark
	t.wantMu.Unlock()
	changed = tip != t.tip
	t.tip = tip
	size := iconSize(smCxSmallIcon)
	if t.icon != 0 && size == t.iconSize && mark == t.iconMark {
		return changed, 0
	}
	icon := makeIcon(size, mark)
	if icon == 0 {
		return changed, 0
	}
	old, t.icon, t.iconSize, t.iconMark = t.icon, icon, size, mark
	return true, old
}

// describe fills in how the icon looks. t.mu must be held.
func (t *Tray) describe(d *notifyIconData) {
	d.flags |= nifIcon | nifTip | nifShowTip
	d.icon = t.icon
	setText(d.tip[:], t.tip)
}

// remove removes the icon. t.mu must be held.
func (t *Tray) remove() {
	d := t.data()
	_ = t.notifyIcon(nimDelete, &d)
	t.added = false
}

// handle is the window procedure.
func (t *Tray) handle(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch {
	case msg == wmIcon:
		switch event := uint32(lParam & 0xffff); event {
		case ninSelect, ninKeySelect:
			t.actions.Open()
		case wmContextMenu:
			t.openMenu(hwnd, int32(int16(wParam)), int32(int16(wParam>>16)))
		case ninBalloonHide, ninBalloonTimeout, ninBalloonUserClick:
			if event == ninBalloonUserClick {
				t.actions.Open()
			}
			t.mu.Lock()
			t.notifying = time.Time{}
			t.mu.Unlock()
			t.updateOrReport()
		}
		return 0
	// Windows sends these to all programs, and such messages can arrive while
	// Shell_NotifyIcon waits for Explorer. t.mu is then held by this same thread, so
	// they only leave a message for later.
	case msg == t.created && msg != 0:
		_, _, _ = procPostMessage.Call(uintptr(hwnd), wmAddAgain, 0, 0)
		return 0
	case msg == wmDisplayChange, msg == wmSettingChange, msg == wmDPIChanged:
		_, _, _ = procPostMessage.Call(uintptr(hwnd), wmUpdate, 0, 0) // the size may be different
	case msg == wmAddAgain:
		t.mu.Lock()
		t.added = false
		t.mu.Unlock()
		t.updateOrReport()
		return 0
	case msg == wmUpdate, msg == wmTimer:
		// Explorer may just not be there. Then the icon is added when it is back.
		_ = t.update()
		return 0
	case msg == wmClose:
		t.mu.Lock()
		if t.added {
			t.remove()
		}
		t.hwnd = 0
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

func (t *Tray) updateOrReport() {
	if err := t.update(); err != nil {
		t.actions.Problem(fmt.Errorf("icon beside the clock: %w", err))
	}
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
	// Windows also says that the taskbar is new when only the scaling of the
	// screen has changed. The icon can then still be there, and adding it fails.
	d := t.data()
	_ = t.notifyIcon(nimDelete, &d)
	d.flags, d.callbackMessage = nifMessage, wmIcon
	t.describe(&d)
	if err := t.notifyIcon(nimAdd, &d); err != nil {
		return err
	}
	t.added = true
	d = t.data()
	d.version = notifyIconVersion4
	return t.notifyIcon(nimSetVersion, &d)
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

// Notify shows a notification. If the icon is switched off, it is there for as
// long as the notification.
func (t *Tray) Notify(title, text string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	if t.hwnd == 0 {
		return errors.New("the icon beside the clock is gone")
	}
	if !t.added {
		_, old := t.prepare()
		defer destroyIcon(old)
		if err := t.add(); err != nil {
			return err
		}
	}
	t.notifying = time.Now().Add(notificationTime)
	t.post(wmUpdate) // which removes the icon in time, if it is switched off
	icon := makeIcon(iconSize(smCxIcon), appicon.None)
	defer destroyIcon(icon)
	d := t.data()
	d.flags = nifInfo
	d.infoFlags = niifUser | niifLargeIcon | niifRespectQuietTime
	d.balloonIcon = icon
	setText(d.infoTitle[:], title)
	setText(d.info[:], text)
	err := t.notifyIcon(nimModify, &d)
	if err == nil && t.switchedOff() {
		err = errSwitchedOff
	}
	if err != nil {
		t.notifying = time.Time{}
		return err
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
