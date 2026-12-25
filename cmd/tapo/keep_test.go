package main

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/creds"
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
	if got := movedCommand([]string{missing, "-record", "-db", "x"}, "new", false); !slices.Equal(got, []string{"new", "-record", "-db", "x"}) {
		t.Errorf("moved: %q", got)
	}
	if got := movedCommand([]string{existing, "-record"}, "new", false); got != nil {
		t.Errorf("another copy: %q", got)
	}
	if got := movedCommand([]string{existing, "-record"}, "new", true); !slices.Equal(got, []string{"new", "-record"}) {
		t.Errorf("another copy that can't open the database: %q", got)
	}
	if got := movedCommand([]string{existing, "-record"}, existing, true); got != nil {
		t.Errorf("this copy: %q", got)
	}
	if got := movedCommand(nil, "new", true); got != nil {
		t.Errorf("not kept: %q", got)
	}
}

func TestKeepRecording(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("changes the programs that run at login")
	}
	t.Setenv("TAPO_USERNAME", "")
	t.Setenv("TAPO_PASSWORD", "")
	const entry = "tapo-test-keep" // not the one of the real app
	t.Cleanup(func() { _ = autostart.Remove(entry) })
	a := &application{settings: settings{db: `C:\my data\tapo.db`, interval: 7 * time.Second}, program: `C:\no such dir\tapo.exe`, entry: entry}
	other := &application{settings: settings{db: `C:\other\tapo.db`}, program: a.program, entry: entry}
	command := func() []string {
		t.Helper()
		c, err := autostart.Get(entry)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if a.keeps() {
		t.Error("on before it was chosen")
	}
	if err := a.setKeep(true); err != nil {
		t.Fatal(err)
	}
	if got, want := command(), a.settings.recordCommand(a.program); !a.keeps() || !slices.Equal(got, want) {
		t.Errorf("runs %q at login, want %q", got, want)
	}
	if other.keeps() {
		t.Error("the choice for one database counts for another")
	}

	// The program was moved, but the options stay.
	moved := &application{settings: a.settings, program: `C:\new\tapo.exe`, entry: entry}
	moved.settings.db = `c:\My Data\TAPO.db` // the same to Windows
	other.followMove(true)
	if got := command(); got[0] != a.program {
		t.Errorf("the app for another database changed it to %q", got)
	}
	moved.followMove(false)
	if got, want := command(), a.settings.recordCommand(moved.program); !slices.Equal(got, want) {
		t.Errorf("after moving: runs %q at login, want %q", got, want)
	}
	if err := a.setKeep(false); err != nil {
		t.Fatal(err)
	}
	if a.keeps() || command() != nil {
		t.Error("still on after it was turned off")
	}

	// A login from the environment is saved, as it may not be there next time.
	t.Setenv("TAPO_USERNAME", "me")
	t.Setenv("TAPO_PASSWORD", "secret")
	if err := a.setKeep(true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAPO_USERNAME", "")
	t.Setenv("TAPO_PASSWORD", "")
	t.Cleanup(keyring.MockInit) // forgets it again
	if c, err := creds.Load(); err != nil || c.Username != "me" || c.Password != "secret" {
		t.Errorf("the login was not saved: %v", err)
	}
}
