package tray

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kpfaulkner/tapo/internal/appicon"
)

func TestSetText(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"Fridge":                "Fridge",
		"1234567890":            "1234567",
		"123456\U0001F9CA":      "123456", // half of it would fit
		strings.Repeat("é", 20): strings.Repeat("é", 7),
	} {
		var dst [8]uint16
		setText(dst[:], in)
		if got := windows.UTF16ToString(dst[:]); got != want {
			t.Errorf("%q gave %q, want %q", in, got, want)
		}
	}
}

// Windows checks the size, and would refuse anything else.
func TestDataSize(t *testing.T) {
	if size := unsafe.Sizeof(notifyIconData{}); size != 976 {
		t.Errorf("got %d bytes", size)
	}
}

func TestMakeIcon(t *testing.T) {
	for _, size := range []int{16, 20, 24, 32, 48, 64} { // as at 100 to 200 %
		for _, mark := range []appicon.Mark{appicon.None, appicon.Problem, appicon.Alert} {
			icon := makeIcon(size, mark)
			if icon == 0 {
				t.Errorf("Windows refuses mark %d at size %d", mark, size)
			}
			destroyIcon(icon)
		}
	}
	if size := iconSize(smCxSmallIcon); size < 16 {
		t.Errorf("size %d", size)
	}
}

func TestMenuText(t *testing.T) {
	if got, want := menuText("Tom & Jerry's\tTV"), "Tom && Jerry's TV"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Windows sends messages about changed settings to every program and can deliver
// them while the thread of the icon waits for Explorer, holding t.mu.
func TestSettingsChangeDoesNotWait(t *testing.T) {
	restarted, _ := windows.UTF16PtrFromString("TaskbarCreated")
	created, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(restarted)))
	for _, msg := range []uintptr{wmSettingChange, wmDisplayChange, created} {
		// A new one each time, as what a message leaves for later does wait.
		icon := New("tapo test", false, Actions{Open: func() {}, Problem: func(err error) { t.Error(err) }})
		var result uintptr
		icon.mu.Lock()
		ok, _, _ := user32.NewProc("SendMessageTimeoutW").Call(uintptr(icon.hwnd), msg, 0, 0, 0, 2000,
			uintptr(unsafe.Pointer(&result)))
		icon.mu.Unlock()
		if ok == 0 {
			t.Errorf("message %#x waits for the lock", msg)
		}
		icon.Close()
	}
}
