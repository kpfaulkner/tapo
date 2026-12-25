package tray

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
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

func TestIcon(t *testing.T) {
	if loadIcon(smCxIcon) == 0 {
		t.Error("the icon does not load")
	}
}
