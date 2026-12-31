package tray

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// From the Windows headers.
const (
	mfGrayed    = 0x0001
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	mbYesNo         = 0x00000004
	mbQuestion      = 0x00000020
	mbDefaultNo     = 0x00000100
	mbSetForeground = 0x00010000
	mbTopMost       = 0x00040000 // as it has no window to be in front of
	idYes           = 6

	itemOpen = 1
	itemStop = 2
)

var (
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procAppendMenu         = user32.NewProc("AppendMenuW")
	procSetMenuDefaultItem = user32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenuEx   = user32.NewProc("TrackPopupMenuEx")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procMessageBox         = user32.NewProc("MessageBoxW")
)

// openMenu shows the menu at a place on the screen and does what is chosen. It
// returns when that is done, but the thread goes on handling messages meanwhile.
func (t *Tray) openMenu(hwnd windows.HWND, x, y int32) {
	if t.inMenu {
		return
	}
	t.inMenu = true
	defer func() { t.inMenu = false }()

	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	add := func(flags, id uintptr, text string) {
		p, err := windows.UTF16PtrFromString(text)
		if err == nil {
			_, _, _ = procAppendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
		}
	}
	t.wantMu.Lock()
	plugs := t.menu.Plugs
	t.wantMu.Unlock()
	add(0, itemOpen, "Open")
	_, _, _ = procSetMenuDefaultItem.Call(menu, itemOpen, 0)
	add(mfSeparator, 0, "")
	for _, p := range plugs {
		add(mfGrayed, 0, menuText(p.Name)+"\t"+menuText(p.Power))
	}
	if len(plugs) > 0 {
		add(mfSeparator, 0, "")
	}
	add(0, itemStop, "Stop recording...")

	chosen := t.choose(hwnd, menu, x, y)
	_, _, _ = procDestroyMenu.Call(menu)

	switch chosen {
	case itemOpen:
		t.actions.Open()
	case itemStop:
		if t.ask(t.name, "Stop recording?\n\n"+t.actions.StopNote()) {
			t.actions.Stop()
		}
	}
}

func choose(hwnd windows.HWND, menu uintptr, x, y int32) uintptr {
	// Without this and the message, the menu stays when the user clicks elsewhere.
	_, _, _ = procSetForegroundWindow.Call(uintptr(hwnd))
	chosen, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmNoNotify|tpmRightButton|tpmBottomAlign,
		uintptr(x), uintptr(y), uintptr(hwnd), 0)
	_, _, _ = procPostMessage.Call(uintptr(hwnd), wmNull, 0, 0)
	return chosen
}

// menuText returns s as it must be written to show in a menu. An & would
// underline the next letter, and a tab starts the next column.
func menuText(s string) string {
	return strings.NewReplacer("&", "&&", "\t", " ", "\x00", "").Replace(s)
}

// ask asks a question that is answered with yes or no.
func ask(title, question string) bool {
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return false
	}
	q, err := windows.UTF16PtrFromString(question)
	if err != nil {
		return false
	}
	answer, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(q)), uintptr(unsafe.Pointer(t)),
		mbYesNo|mbQuestion|mbDefaultNo|mbSetForeground|mbTopMost)
	return answer == idYes
}
