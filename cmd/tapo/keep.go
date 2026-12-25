package main

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/creds"
)

// autostartName is what the command to run at login is stored under.
func autostartName() string {
	if runtime.GOOS == "darwin" {
		return autostart.BundleID + ".recorder"
	}
	return "TapoEnergyMonitor"
}

// keepsFrom reports whether program can be left running and started at login. If
// not, note may say what to do about it.
func keepsFrom(goos, program string) (ok bool, note string) {
	switch {
	case isGoRun(program):
		return false, ""
	case goos != "darwin":
		return true, ""
	case strings.Contains(program, "/AppTranslocation/"):
		// macOS runs a downloaded app from a temporary copy until it is moved.
		return false, "To keep recording when this window is closed, move the app to Applications and open it there."
	}
	// macOS only lets a real app use the local network after login.
	return strings.Contains(program, ".app/Contents/MacOS/"), ""
}

// isGoRun reports whether program was built by "go run", which deletes it
// afterwards.
func isGoRun(program string) bool { return strings.Contains(program, "go-build") }

// kept returns the command that runs at login if it is for this database, and
// otherwise nil.
func (a *application) kept() []string {
	command, err := autostart.Get(a.entry)
	if err != nil {
		log.Print("read the login programs: ", err)
	}
	i := slices.Index(command, "-db")
	if i >= 0 && i+1 < len(command) && strings.EqualFold(command[i+1], a.settings.db) {
		return command
	}
	return nil
}

// keeps reports whether the recorder for this database is left running, which is
// the case if it also starts at login.
func (a *application) keeps() bool { return a.kept() != nil }

func (a *application) setKeep(on bool) error {
	if !on {
		return autostart.Remove(a.entry)
	}
	// The environment may be different at the next login.
	if c, ok := creds.FromEnv(); ok {
		if err := creds.Save(c); err != nil {
			return err
		}
	}
	return autostart.Set(a.entry, a.settings.recordCommand(a.program))
}

// followMove corrects the command that runs at login if this program was moved,
// or if it has just upgraded the database, which the program there can't open.
func (a *application) followMove(upgraded bool) {
	command := movedCommand(a.kept(), a.program, upgraded)
	if command == nil {
		return
	}
	if err := autostart.Set(a.entry, command); err != nil {
		log.Print("correct the login programs: ", err)
	}
}

// movedCommand returns the command with program in place of the one it names, or
// nil if that still exists. It may then be another copy that was chosen on
// purpose, unless it no longer works.
func movedCommand(command []string, program string, broken bool) []string {
	if len(command) == 0 || command[0] == program {
		return nil
	}
	if _, err := os.Stat(command[0]); !broken && !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return append([]string{program}, command[1:]...)
}
