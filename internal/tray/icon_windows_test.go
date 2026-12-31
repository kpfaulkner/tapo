package tray

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kpfaulkner/tapo/internal/appicon"
	"github.com/kpfaulkner/tapo/internal/traymenu"
)

// explorer stands in for the part of Windows that shows the icon, so that tests
// show nothing on the real taskbar. Like the real one, it refuses to add an icon
// twice or to change one that is not there.
type explorer struct {
	mu            sync.Mutex
	gone          bool // it is not running
	off           bool // notifications are switched off
	there         bool // the icon is
	tip           string
	icon          windows.Handle
	adds, changes int
	notifications []string
	opened, stops int
	problems      []string

	// Called without the lock.
	menu     func(items []string, x, y int32) (chosen uintptr)
	question func(title, question string) bool
}

func (e *explorer) notifyIcon(action uintptr, d *notifyIconData) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	refused := errors.New("refused")
	if e.gone || d.hwnd == 0 || d.id != 1 || e.there == (action == nimAdd) {
		return refused
	}
	switch action {
	case nimAdd:
		if d.flags&nifMessage == 0 || d.callbackMessage != wmIcon {
			return refused // clicks would do nothing
		}
		e.there = true
		e.adds++
	case nimDelete:
		e.there = false
	case nimModify:
		e.changes++
	case nimSetVersion:
		if d.version != notifyIconVersion4 {
			return refused
		}
	}
	if d.flags&nifTip != 0 {
		e.tip = windows.UTF16ToString(d.tip[:])
	}
	if d.flags&nifIcon != 0 {
		e.icon = d.icon
	}
	if d.flags&nifInfo != 0 {
		e.changes--
		e.notifications = append(e.notifications, windows.UTF16ToString(d.infoTitle[:])+": "+windows.UTF16ToString(d.info[:]))
	}
	return nil
}

func (e *explorer) choose(_ windows.HWND, menu uintptr, x, y int32) uintptr {
	count, _, _ := user32.NewProc("GetMenuItemCount").Call(menu)
	var items []string
	for i := range count {
		var text [200]uint16
		const byPosition = 0x400
		_, _, _ = user32.NewProc("GetMenuStringW").Call(menu, i, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), byPosition)
		items = append(items, windows.UTF16ToString(text[:]))
	}
	return e.menu(items, x, y)
}

// set changes the state while the icon may be using it.
func (e *explorer) set(change func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	change()
}

// want checks whether the icon is there, and how often it was added and changed.
func (e *explorer) want(t *testing.T, what string, there bool, adds, changes int) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.there != there || e.adds != adds || e.changes != changes {
		t.Errorf("%s: there %t, added %d times, changed %d times; want %t, %d, %d",
			what, e.there, e.adds, e.changes, there, adds, changes)
	}
}

func start(t *testing.T, e *explorer, shown bool) *Tray {
	t.Helper()
	count := func(n *int) func() { return func() { e.set(func() { *n++ }) } }
	icon := newTray("Tapo", shown, Actions{
		Open: count(&e.opened), Stop: count(&e.stops),
		StopNote: func() string { return "Nothing is recorded then." },
		Problem:  func(err error) { e.set(func() { e.problems = append(e.problems, err.Error()) }) },
	}, system{
		notifyIcon:  e.notifyIcon,
		switchedOff: func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.off },
		choose:      e.choose,
		ask:         func(title, question string) bool { return e.question(title, question) },
	})
	t.Cleanup(icon.Close)
	return icon
}

// send gives the window a message and waits until it was handled.
func send(t *testing.T, icon *Tray, msg, wParam, lParam uintptr) {
	t.Helper()
	icon.mu.Lock()
	hwnd := icon.hwnd
	icon.mu.Unlock()
	if hwnd == 0 {
		t.Fatal("there is no window")
	}
	_, _, _ = user32.NewProc("SendMessageW").Call(uintptr(hwnd), msg, wParam, lParam)
}

func eventually(t *testing.T, what string, e *explorer, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		e.mu.Lock()
		done := ok()
		e.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for: " + what)
		}
	}
}

func TestIconShowsTheMenu(t *testing.T) {
	e := &explorer{}
	icon := start(t, e, true)
	e.want(t, "at first", true, 1, 0)
	if e.tip != "Tapo" || e.icon == 0 {
		t.Errorf("at first: tip %q, icon %d", e.tip, e.icon)
	}
	// Show leaves the work to the thread. The message makes sure that it is done.
	show := func(m traymenu.Menu, shown bool) {
		t.Helper()
		icon.Show(m, shown)
		send(t, icon, wmUpdate, 0, 0)
	}
	show(traymenu.Menu{Tip: "412 W now"}, true)
	e.want(t, "new text", true, 1, 1)
	if e.tip != "412 W now" {
		t.Errorf("tip %q", e.tip)
	}
	show(traymenu.Menu{Tip: "412 W now"}, true)
	show(traymenu.Menu{Tip: "412 W now", Plugs: []traymenu.Plug{{Name: "Lamp", Power: "7 W"}}}, true)
	e.want(t, "only the menu is different", true, 1, 1)
	show(traymenu.Menu{Tip: "412 W now", Mark: appicon.Alert}, true)
	e.want(t, "a mark", true, 1, 2)

	// With the same text, as an update that is still waiting could show a new one
	// just before.
	show(traymenu.Menu{Tip: "412 W now", Mark: appicon.Alert}, false)
	e.want(t, "switched off", false, 1, 2)
	show(traymenu.Menu{Tip: "6 W now"}, true)
	e.want(t, "switched on", true, 2, 2)
	if e.tip != "6 W now" {
		t.Errorf("switched on: tip %q", e.tip)
	}
	icon.Close()
	e.want(t, "closed", false, 2, 2)
	if len(e.problems) > 0 {
		t.Errorf("problems: %q", e.problems)
	}
}

func TestIconComesBack(t *testing.T) {
	e := &explorer{gone: true} // at login, it can start later
	icon := start(t, e, true)
	e.want(t, "without Explorer", false, 0, 0)
	if len(e.problems) > 0 {
		t.Errorf("problems, although it only has to wait: %q", e.problems)
	}
	e.set(func() { e.gone = false })
	send(t, icon, uintptr(icon.created), 0, 0)
	eventually(t, "Explorer started", e, func() bool { return e.there && e.adds == 1 })

	e.set(func() { e.there = false }) // it crashed
	send(t, icon, uintptr(icon.created), 0, 0)
	eventually(t, "Explorer started again", e, func() bool { return e.there && e.adds == 2 })

	// It also says so when only the scaling has changed. The icon is then still there.
	send(t, icon, uintptr(icon.created), 0, 0)
	eventually(t, "the scaling changed", e, func() bool { return e.there && e.adds == 3 })

	// Windows did not say that it is gone.
	e.set(func() { e.there = false })
	icon.Show(traymenu.Menu{Tip: "new"}, true)
	eventually(t, "a change of an icon that is gone", e, func() bool { return e.there && e.adds == 4 && e.tip == "new" })

	e.set(func() { e.gone = true })
	send(t, icon, wmAddAgain, 0, 0)
	if want := []string{"icon beside the clock: refused"}; !slices.Equal(e.problems, want) {
		t.Errorf("problems %q, want %q", e.problems, want)
	}
}

func TestNotify(t *testing.T) {
	e := &explorer{}
	icon := start(t, e, false)
	e.want(t, "switched off", false, 0, 0)

	// Windows needs an icon for a notification, so it is there for that long.
	for i, end := range []uintptr{ninBalloonHide, ninBalloonTimeout, ninBalloonUserClick} {
		if err := icon.Notify("Lamp", fmt.Sprint("alert ", i)); err != nil {
			t.Fatal(err)
		}
		send(t, icon, wmUpdate, 0, 0)
		e.want(t, "during a notification", true, i+1, 0)
		send(t, icon, wmIcon, 0, end)
		e.want(t, "after a notification", false, i+1, 0)
	}
	if want := []string{"Lamp: alert 0", "Lamp: alert 1", "Lamp: alert 2"}; !slices.Equal(e.notifications, want) {
		t.Errorf("shown %q, want %q", e.notifications, want)
	}
	if e.opened != 1 {
		t.Errorf("opened the app %d times, want 1, for the click", e.opened)
	}

	// Windows does not always say when it is over.
	if err := icon.Notify("Lamp", "on"); err != nil {
		t.Fatal(err)
	}
	icon.mu.Lock()
	icon.notifying = time.Now().Add(-time.Second)
	icon.mu.Unlock()
	send(t, icon, wmTimer, 1, 0)
	e.want(t, "when the time is over", false, 4, 0)

	e.set(func() { e.off = true })
	if err := icon.Notify("Lamp", "on"); !errors.Is(err, errSwitchedOff) {
		t.Errorf("switched off in Windows: error %v", err)
	}
	send(t, icon, wmUpdate, 0, 0)
	e.want(t, "after one that did not show", false, 5, 0)

	e.set(func() { e.gone = true })
	if err := icon.Notify("Lamp", "on"); err == nil {
		t.Error("without Explorer: no error")
	}
	icon.Close()
	if err := icon.Notify("Lamp", "on"); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("after closing: error %v", err)
	}
}

func TestIconStaysAfterNotification(t *testing.T) {
	e := &explorer{}
	icon := start(t, e, true)
	if err := icon.Notify("Lamp", "on"); err != nil {
		t.Fatal(err)
	}
	send(t, icon, wmIcon, 0, ninBalloonTimeout)
	e.want(t, "after a notification", true, 1, 0)
}

func TestMenu(t *testing.T) {
	e := &explorer{}
	icon := start(t, e, true)
	icon.Show(traymenu.Menu{Tip: "7 W now", Plugs: []traymenu.Plug{{Name: "Tom & Jerry", Power: "7 W"}, {Name: "TV", Power: "not online"}}}, true)
	menus := 0
	open := func(chosen uintptr) {
		t.Helper()
		e.menu = func(items []string, x, y int32) uintptr {
			menus++
			if want := []string{"Open", "", "Tom && Jerry\t7 W", "TV\tnot online", "", "Stop recording..."}; !slices.Equal(items, want) {
				t.Errorf("menu %q, want %q", items, want)
			}
			if x != -5 || y != 700 { // on a screen to the left of the first
				t.Errorf("at %d, %d; want -5, 700", x, y)
			}
			icon.handle(icon.hwnd, wmIcon, 0, wmContextMenu) // another click must not open a second
			return chosen
		}
		send(t, icon, wmIcon, uintptr(700<<16|0xfffb), wmContextMenu)
	}
	want := func(what string, opened, stops int) {
		t.Helper()
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.opened != opened || e.stops != stops {
			t.Errorf("%s: opened %d times and stopped %d times, want %d and %d", what, e.opened, e.stops, opened, stops)
		}
	}
	e.question = func(string, string) bool { t.Error("asks something"); return true }
	open(0)
	want("clicked elsewhere", 0, 0)
	open(itemOpen)
	want("open", 1, 0)
	answer := false
	e.question = func(title, question string) bool {
		if title != "Tapo" || question != "Stop recording?\n\nNothing is recorded then." {
			t.Errorf("%s asks %q", title, question)
		}
		return answer
	}
	open(itemStop)
	want("stop, but no", 1, 0)
	answer = true
	open(itemStop)
	want("stop", 1, 1)
	if menus != 4 {
		t.Errorf("%d menus, want 4", menus)
	}
	send(t, icon, wmIcon, 0, ninSelect)
	send(t, icon, wmIcon, 0, ninKeySelect)
	want("clicks on the icon", 3, 1)

	icon.Show(traymenu.Menu{}, true)
	e.menu = func(items []string, _, _ int32) uintptr {
		if want := []string{"Open", "", "Stop recording..."}; !slices.Equal(items, want) {
			t.Errorf("without plugs: %q, want %q", items, want)
		}
		return 0
	}
	send(t, icon, wmIcon, 0, wmContextMenu)
}

// The recorder goes on without an icon if there can't be one.
func TestIconThatCannotBeMade(t *testing.T) {
	start(t, &explorer{}, true)
	e := &explorer{}
	second := start(t, e, true) // its class of window is taken by the first
	if len(e.problems) != 1 || !strings.Contains(e.problems[0], "icon beside the clock") {
		t.Errorf("problems %q", e.problems)
	}
	second.Show(traymenu.Menu{Tip: "7 W now"}, true)
	if err := second.Notify("Lamp", "on"); err == nil {
		t.Error("a notification gives no error")
	}
	second.Close()
	e.want(t, "without a window", false, 0, 0)
}

func TestShowWindowThatIsNotThere(t *testing.T) {
	for _, title := range []string{"no window of tapo has this title", "zero\x00inside"} {
		if ShowWindow(title) {
			t.Errorf("%q: found", title)
		}
	}
}
