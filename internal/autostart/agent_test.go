package autostart

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAgent(t *testing.T) {
	a := agent{dir: filepath.Join(t.TempDir(), "LaunchAgents"), label: BundleID + ".recorder"}
	check := func(want []string) {
		t.Helper()
		if got, err := a.get(); err != nil || !slices.Equal(got, want) {
			t.Errorf("got %q, error %v; want %q", got, err, want)
		}
	}
	check(nil)
	for _, command := range [][]string{
		{"/Applications/Tapo Energy Monitor.app/Contents/MacOS/tapo", "-record", "-db",
			"/Users/me/Library/Application Support/tapo/tapo.db", "-interval", "5s"},
		{"/Users/Zoë/a & <b> \"c\" 'd'/tapo", "", "-record"}, // replaces the first
	} {
		if err := a.set(command); err != nil {
			t.Fatal(err)
		}
		check(command)
	}
	for range 2 { // removing nothing is fine
		if err := a.remove(); err != nil {
			t.Error(err)
		}
	}
	check(nil)

	for _, broken := range []string{"", "bplist00", "<plist><dict></dict></plist>", "<plist><dict><key>Program"} {
		if err := os.WriteFile(a.path(), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := a.get(); err == nil {
			t.Errorf("%q: got %q, want an error", broken, got)
		}
	}
}

func TestAppHasTheSameBundleID(t *testing.T) {
	b, err := os.ReadFile("../../build/macos/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "<string>"+BundleID+"</string>") {
		t.Error("Info.plist has another identifier")
	}
}
