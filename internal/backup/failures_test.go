package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var errStopped = errors.New("stopped")

// stopWhen is a context that is done as soon as something is true.
type stopWhen struct {
	context.Context
	when func() bool
}

func (s stopWhen) Err() error {
	if s.when() {
		return errStopped
	}
	return s.Context.Err()
}

// block puts something at path that can't be replaced or deleted as a file.
func block(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// Whatever goes wrong, the earlier backups stay and nothing half finished is left.
func TestFailedBackupLeavesTheOthers(t *testing.T) {
	ctx := t.Context()
	never := func(string) bool { return false }
	for name, tt := range map[string]struct {
		prepare func(path, name string) // name is the full name of the new backup
		stop    func(temp string) bool
		want    string
		blocked bool // the preparation leaves something in the folder
	}{
		"copy is blocked":    {prepare: func(path, _ string) { block(t, path+".backup"+tempSuffix) }, stop: never, want: ".backup.tmp"},
		"backup is blocked":  {prepare: func(_, name string) { block(t, name+tempSuffix) }, stop: never, want: "write the backup", blocked: true},
		"name is taken":      {prepare: func(_, name string) { block(t, name) }, stop: never, want: nameEnd, blocked: true},
		"stopped in writing": {stop: func(temp string) bool { _, err := os.Stat(temp); return err == nil }, want: "write the backup: stopped"},
		"stopped in checking": {stop: func(temp string) bool { return verify(ctx, temp) == nil },
			want: "check the backup: stopped"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tapo.db")
			s := open(t, path)
			fill(t, s, 3)
			// More than are kept, so that deleting some would show.
			folder := t.TempDir()
			for d := range 20 {
				write(t, filepath.Join(folder, ownerOf(path).name(now.AddDate(0, 0, d-20))), "x")
			}
			before := list(t, folder)
			full := filepath.Join(folder, ownerOf(path).name(now))
			if tt.prepare != nil {
				tt.prepare(path, full)
			}
			_, err := Make(stopWhen{ctx, func() bool { return tt.stop(full + tempSuffix) }}, s, path, folder, now)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
			after := list(t, folder)
			if tt.blocked {
				after = slices.DeleteFunc(after, func(n string) bool { return strings.HasPrefix(n, filepath.Base(full)) })
			}
			if !slices.Equal(after, before) {
				t.Errorf("the folder has %q, want %q", after, before)
			}
			if info, err := os.Stat(path + ".backup" + tempSuffix); err == nil && !info.IsDir() {
				t.Error("the copy is left")
			}
		})
	}
}

func TestBackupOfClosedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	_ = s.Close()
	if _, err := Make(t.Context(), s, path, "", now); err == nil || !strings.Contains(err.Error(), "copy the database") {
		t.Errorf("error %v", err)
	}
	if got := list(t, DefaultFolder(path)); len(got) != 0 {
		t.Errorf("left %q", got)
	}
}

func TestFolderThatIsAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	file := filepath.Join(t.TempDir(), "file")
	write(t, file, "mine")
	if _, err := Make(t.Context(), s, path, file, now); err == nil || !strings.Contains(err.Error(), "can't be found") {
		t.Errorf("chosen folder: error %v", err)
	}
	write(t, DefaultFolder(path), "mine")
	if _, err := Make(t.Context(), s, path, "", now); err == nil {
		t.Error("usual folder: no error")
	}
}

func TestVerifyNoticesDamage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	fill(t, s, 100)
	if _, err := Make(t.Context(), s, path, "", now); err != nil {
		t.Fatal(err)
	}
	made := filepath.Join(DefaultFolder(path), ownerOf(path).name(now))
	if err := verify(t.Context(), made); err != nil {
		t.Fatalf("a good backup: %v", err)
	}
	b, err := os.ReadFile(made)
	if err != nil {
		t.Fatal(err)
	}
	flipped := slices.Clone(b)
	flipped[len(b)-6] ^= 1 // in the checksum
	for name, contents := range map[string]string{"empty": "", "text": "Dear diary", "cut short": string(b[:len(b)/2]),
		"without its end": string(b[:len(b)-1]), "one bit": string(flipped)} {
		write(t, made, contents)
		if err := verify(t.Context(), made); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := verify(t.Context(), made+"x"); err == nil {
		t.Error("missing: no error")
	}
	if n := countIn(made + "x"); n != 0 {
		t.Errorf("a missing backup has %d readings", n)
	}
}

// The new backup is fine, so that is not an error, but the user is told.
func TestOldBackupThatCannotBeDeleted(t *testing.T) {
	folder := t.TempDir()
	o := owner("tapo-PC-1a2b")
	for d := range 20 {
		write(t, filepath.Join(folder, o.name(now.AddDate(0, 0, d-19))), "x")
	}
	stuck := o.name(now.AddDate(0, 0, -10))
	if runtime.GOOS == "windows" {
		f, err := os.Open(filepath.Join(folder, stuck))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
	} else {
		if os.Geteuid() == 0 {
			t.Skip("root can delete everything")
		}
		if err := os.Chmod(folder, 0o500); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(folder, 0o700) }()
	}
	warning, err := o.prune(folder, o.name(now), 1)
	if err != nil || !strings.Contains(warning, "Old backups could not be deleted") || !strings.Contains(warning, stuck) {
		t.Errorf("warning %q, error %v", warning, err)
	}
	got := list(t, folder)
	if !slices.Contains(got, stuck) || !slices.Contains(got, o.name(now)) {
		t.Errorf("left %q", got)
	}
	if runtime.GOOS == "windows" && len(got) != keepDays+2 { // the first of December, and the stuck one
		t.Errorf("%d are left, so it stopped at the first problem: %q", len(got), got)
	}
}

func TestPrepareFails(t *testing.T) {
	from := filepath.Join(t.TempDir(), "tapo.db")
	fill(t, open(t, from), 3)

	path := filepath.Join(t.TempDir(), "tapo.db")
	block(t, unpacked(path))
	if _, err := Prepare(t.Context(), from, path); err == nil {
		t.Error("something is in the way: no error")
	}

	// Without what is in the -wal file, the newest readings would be missing.
	copied := filepath.Join(t.TempDir(), "copy.db")
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	write(t, copied, string(b))
	write(t, copied+"-wal", "\x1f\x8bnot really compressed")
	path = filepath.Join(t.TempDir(), "tapo.db")
	if _, err := Prepare(t.Context(), copied, path); err == nil || !strings.Contains(err.Error(), "read the backup") {
		t.Errorf("unreadable -wal file: error %v", err)
	}
	if got := list(t, filepath.Dir(path)); len(got) != 0 {
		t.Errorf("left %q", got)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Prepare(ctx, from, path); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: error %v", err)
	}
}
