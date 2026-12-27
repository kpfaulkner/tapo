package backup

import (
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

var now = time.Date(2026, 12, 25, 9, 30, 0, 0, time.UTC)

func open(t *testing.T, path string) *store.Store {
	t.Helper()
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func fill(t *testing.T, s *store.Store, minutes int) {
	t.Helper()
	for i := range minutes {
		m := store.Minute{Start: now.Add(time.Duration(i) * time.Minute), Samples: 1, TodayWh: new(i)}
		if err := s.Save(t.Context(), store.Device{MAC: "a", Name: "Lamp"}, m); err != nil {
			t.Fatal(err)
		}
	}
}

func readings(t *testing.T, s *store.Store) int {
	t.Helper()
	m, err := s.Minutes(t.Context(), "a", now, now.Add(time.Hour*24))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

func list(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBackUpAndRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tapo.db")
	s := open(t, path)
	fill(t, s, 50) // still in the -wal file, as the database is open
	if warning, err := Make(t.Context(), s, path, "", now); err != nil || warning != "" {
		t.Fatalf("warning %q, error %v", warning, err)
	}
	if got := list(t, DefaultFolder(path)); !slices.Equal(got, []string{ownerOf(path).name(now)}) {
		t.Errorf("folder has %q", got)
	}
	from := filepath.Join(DefaultFolder(path), ownerOf(path).name(now))

	// On another computer, with 5 readings of its own.
	other := filepath.Join(t.TempDir(), "new", "tapo.db")
	o := open(t, other)
	fill(t, o, 5)
	info, err := Prepare(t.Context(), from, other)
	if err != nil || info.Readings != 50 || !info.First.Equal(now) || !info.Last.Equal(now.Add(49*time.Minute)) {
		t.Fatalf("got %+v, error %v", info, err)
	}
	if n := readings(t, o); n != 5 {
		t.Errorf("preparing changed the history to %d readings", n)
	}
	_ = o.Close()
	old, undo, err := Replace(other, now)
	if err != nil {
		t.Fatal(err)
	}
	r := open(t, other)
	if n := readings(t, r); n != 50 {
		t.Errorf("restored %d readings", n)
	}
	_ = r.Close()
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	r = open(t, other)
	if n := readings(t, r); n != 5 {
		t.Errorf("after undoing: %d readings", n)
	}
	_ = r.Close()

	// The one that was set aside can be restored in the same way.
	if _, err := Prepare(t.Context(), from, other); err != nil {
		t.Fatal(err)
	}
	if old, _, err = Replace(other, now); err != nil {
		t.Fatal(err)
	}
	if info, err := Prepare(t.Context(), old, other); err != nil || info.Readings != 5 {
		t.Errorf("set aside: %+v, error %v", info, err)
	}
	if err := Discard(other); err != nil {
		t.Error(err)
	}
	for _, name := range list(t, filepath.Dir(other)) {
		if strings.Contains(name, tempSuffix) {
			t.Errorf("%s is left", name)
		}
	}
}

// An unpacked database that was not closed still has readings in its -wal file.
func TestRestoresUnclosedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	fill(t, s, 20)
	if info, err := Prepare(t.Context(), path, filepath.Join(t.TempDir(), "tapo.db")); err != nil || info.Readings != 20 {
		t.Errorf("got %+v, error %v", info, err)
	}
}

func TestRefusesBadBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tapo.db")
	s := open(t, path)
	fill(t, s, 500)
	copied := filepath.Join(dir, "copy.db")
	if err := s.CopyTo(t.Context(), copied); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(copied)
	if err != nil {
		t.Fatal(err)
	}
	newer := slices.Clone(good)
	newer[63] = 99 // where SQLite keeps user_version
	damaged := slices.Clone(good)
	for i := 4096; i < len(damaged); i += 4096 {
		copy(damaged[i:], strings.Repeat("x", 200))
	}
	var zipped strings.Builder
	z := gzip.NewWriter(&zipped)
	_, _ = z.Write(good)
	_ = z.Close()
	for name, contents := range map[string]string{
		"empty": "", "text": "Dear diary", "cut short": string(good[:len(good)/2]),
		"damaged": string(damaged), "newer": string(newer), "gzip cut short": zipped.String()[:zipped.Len()/2],
	} {
		bad := filepath.Join(t.TempDir(), "bad.db")
		write(t, bad, contents)
		_, err := Prepare(t.Context(), bad, path)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if name == "newer" && !strings.Contains(err.Error(), "newer version") {
			t.Errorf("newer: %v", err)
		}
		if _, err := os.Stat(unpacked(path)); err == nil {
			t.Errorf("%s: a file is left", name)
		}
	}
	if _, err := Prepare(t.Context(), filepath.Join(dir, "missing"), path); err == nil {
		t.Error("a missing file was accepted")
	}
	if n := readings(t, s); n != 500 {
		t.Errorf("%d readings are left", n)
	}
}

func TestReplaceFailsCleanly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	write(t, path, "mine")
	if _, _, err := Replace(path, now); err == nil {
		t.Error("no error, although nothing was prepared")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "mine" {
		t.Errorf("the database now holds %q, error %v", b, err)
	}
}

// If a file can't be moved, those that were must go back, or the history would be
// split over two names.
func TestReplaceUndoesHalfAMove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	files := map[string]string{path: "mine", path + "-wal": "newest", unpacked(path): "backup"}
	for name, text := range files {
		write(t, name, text)
	}
	// A folder that is in the way of the second file.
	blocked := strings.TrimSuffix(path, ".db") + "-before-restore-2026-12-25-093000.db-wal"
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Replace(path, now); err == nil {
		t.Fatal("no error")
	}
	for name, text := range files {
		if b, err := os.ReadFile(name); err != nil || string(b) != text {
			t.Errorf("%s now holds %q, error %v; want %q", filepath.Base(name), b, err, text)
		}
	}
	if _, err := os.Stat(strings.TrimSuffix(blocked, "-wal")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("part of the history is still aside: %v", err)
	}

	// The old history also goes back if the backup can't take its place.
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		return // other systems also move files that are open
	}
	f, err := os.Open(unpacked(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, _, err := Replace(path, now); err == nil {
		t.Fatal("no error although the backup is open")
	}
	for name, text := range files {
		if b, err := os.ReadFile(name); err != nil || string(b) != text {
			t.Errorf("backup open: %s now holds %q, error %v; want %q", filepath.Base(name), b, err, text)
		}
	}
}

func TestKeepsAllIfReadingsAreMissing(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	fill(t, s, 10)
	for i := range 12 {
		if warning, err := Make(t.Context(), s, path, folder, now.AddDate(0, 0, i-30)); err != nil || warning != "" {
			t.Fatalf("warning %q, error %v", warning, err)
		}
	}
	before := list(t, folder) // 7 days and 1 or 2 months
	small := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	fill(t, small, 3)
	for i := range 9 { // also when a smaller one is already there
		warning, err := Make(t.Context(), small, path, folder, now.AddDate(0, 0, i))
		if err != nil || warning == "" {
			t.Errorf("warning %q, error %v", warning, err)
		}
	}
	if after := list(t, folder); len(after) != len(before)+9 {
		t.Errorf("%d backups, want %d", len(after), len(before)+9)
	}
}

// Databases that share a folder leave each other's backups alone, also with
// fewer readings.
func TestSharedFolder(t *testing.T) {
	folder, dir := t.TempDir(), t.TempDir()
	big, small := filepath.Join(dir, "home.db"), filepath.Join(dir, "shed.db")
	a, b := open(t, big), open(t, small)
	fill(t, a, 10)
	fill(t, b, 3)
	for i := range 12 {
		for path, s := range map[string]*store.Store{big: a, small: b} {
			if warning, err := Make(t.Context(), s, path, folder, now.AddDate(0, 0, i-20)); err != nil || warning != "" {
				t.Fatalf("warning %q, error %v", warning, err)
			}
		}
	}
	count := map[int64]int{}
	for _, name := range list(t, folder) {
		count[countIn(filepath.Join(folder, name))]++
	}
	if count[10] < keepDays || count[10] != count[3] {
		t.Errorf("backups by number of readings: %v", count)
	}
}

// Backups from before the names said whose they are still count.
func TestEarlierNames(t *testing.T) {
	folder, path := t.TempDir(), filepath.Join(t.TempDir(), "tapo.db")
	for d := range 20 {
		write(t, filepath.Join(folder, "tapo-"+now.AddDate(0, 0, d-20).Format(timeLayout)+nameEnd), "x")
	}
	s := open(t, path)
	fill(t, s, 1)
	if _, err := Make(t.Context(), s, path, folder, now); err != nil {
		t.Fatal(err)
	}
	if got := list(t, folder); len(got) != keepDays+1 { // and the first of December
		t.Errorf("left %q", got)
	}
}

func TestUnneeded(t *testing.T) {
	var names []string
	for d := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC); !d.After(now); d = d.AddDate(0, 0, 1) {
		names = append(names, "tapo-"+d.Format(timeLayout)+nameEnd)
	}
	names = append(names, "tapo-2026-12-25-2100.db.gz") // two on one day
	delete := owner("tapo-PC-1a2b").unneeded(names)
	var kept []string
	for _, n := range names {
		if !slices.Contains(delete, n) {
			kept = append(kept, strings.TrimSuffix(strings.TrimPrefix(n, "tapo-2026-"), ".db.gz"))
		}
	}
	want := []string{"10-01-0900", "11-01-0900", "12-01-0900", "12-19-0900", "12-20-0900", "12-21-0900", "12-22-0900",
		"12-23-0900", "12-24-0900", "12-25-2100"}
	if !slices.Equal(kept, want) {
		t.Errorf("kept %q, want %q", kept, want)
	}
}

func TestLeavesOtherFilesAlone(t *testing.T) {
	folder := t.TempDir()
	others := []string{"notes.txt", "tapo-2020-01-01-0000.db.gz.txt", "tapo-2020-01-01.db.gz", "tapo.db", "my tapo-2020-01-01-0000.db.gz", "other.tmp"}
	for _, name := range others {
		write(t, filepath.Join(folder, name), "x")
	}
	write(t, filepath.Join(folder, "tapo-2020-01-01-0000.db.gz.tmp"), "unfinished")
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	fill(t, s, 1)
	for i := range 12 {
		if _, err := Make(t.Context(), s, path, folder, now.AddDate(0, 0, i-20)); err != nil {
			t.Fatal(err)
		}
	}
	got := list(t, folder)
	for _, name := range others {
		if !slices.Contains(got, name) {
			t.Errorf("%s was deleted", name)
		}
	}
	if slices.Contains(got, "tapo-2020-01-01-0000.db.gz.tmp") {
		t.Error("the unfinished backup is still there")
	}
}

func TestMakeFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	fill(t, s, 1)
	missing := filepath.Join(t.TempDir(), "gone")
	if _, err := Make(t.Context(), s, path, missing, now); err == nil {
		t.Error("made a backup in a missing folder")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the folder was created")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Make(ctx, s, path, "", now); err == nil {
		t.Error("not stopped")
	}
	if got := list(t, DefaultFolder(path)); len(got) != 0 {
		t.Errorf("left %q", got)
	}
}
