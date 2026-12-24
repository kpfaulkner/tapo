package main

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestKeepsFrom(t *testing.T) {
	const bundle = "/Tapo Energy Monitor.app/Contents/MacOS/tapo"
	for _, tt := range []struct {
		goos, program string
		ok, note      bool
	}{
		{"windows", `C:\Apps\tapo.exe`, true, false},
		{"windows", `C:\Temp\go-build123\b001\exe\tapo.exe`, false, false},
		{"darwin", "/Applications" + bundle, true, false},
		{"darwin", "/Users/me/tapo/bin/tapo", false, false},
		{"darwin", "/private/var/folders/x/T/AppTranslocation/1234/d" + bundle, false, true},
	} {
		if ok, note := keepsFrom(tt.goos, tt.program); ok != tt.ok || (note != "") != tt.note {
			t.Errorf("%s: got %t, %q", tt.program, ok, note)
		}
	}
}

func TestMovedCommand(t *testing.T) {
	existing := t.TempDir()
	missing := filepath.Join(existing, "tapo.exe")
	if got := movedCommand([]string{missing, "-record", "-db", "x"}, "new"); !slices.Equal(got, []string{"new", "-record", "-db", "x"}) {
		t.Errorf("moved: %q", got)
	}
	if got := movedCommand([]string{existing, "-record"}, "new"); got != nil {
		t.Errorf("another copy: %q", got)
	}
	if got := movedCommand(nil, "new"); got != nil {
		t.Errorf("not kept: %q", got)
	}
}
