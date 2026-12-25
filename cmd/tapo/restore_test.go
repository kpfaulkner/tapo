package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/backup"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestSwap(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	fill := func(path string, minutes int) *store.Store {
		t.Helper()
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		for i := range minutes {
			m := store.Minute{Start: now.Add(time.Duration(-i) * time.Minute), Samples: 1}
			if err := db.Save(t.Context(), store.Device{MAC: "a"}, m); err != nil {
				t.Fatal(err)
			}
		}
		return db
	}
	count := func(path string) int {
		t.Helper()
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		m, err := db.Minutes(t.Context(), "a", now.Add(-time.Hour), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return len(m)
	}

	source := filepath.Join(t.TempDir(), "source.db")
	folder := t.TempDir()
	db := fill(source, 30)
	if err := db.SetBackup(t.Context(), false, "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if err := db.StartRecorder(t.Context(), ""); err != nil { // as when a recorder made it
		t.Fatal(err)
	}
	if _, err := backup.Make(t.Context(), db, source, folder, now); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	files, _ := os.ReadDir(folder)
	from := filepath.Join(folder, files[0].Name())

	path := filepath.Join(t.TempDir(), "tapo.db")
	_ = fill(path, 3).Close()
	if _, err := backup.Prepare(t.Context(), from, path); err != nil {
		t.Fatal(err)
	}
	lock, err := recorder.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := swap(path, store.Backup{}, store.Icon{}); err == nil || count(path) != 3 {
		t.Errorf("replaced it while a recorder is running: %v", err)
	}
	_ = lock.Close()

	state := store.Backup{Enabled: true, Folder: "mine", LastAt: now}
	old, err := swap(path, state, store.Icon{Hinted: true})
	if err != nil {
		t.Fatal(err)
	}
	if a, b := count(path), count(old); a != 30 || b != 3 {
		t.Errorf("%d readings restored and %d set aside", a, b)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got, err := db.Backup(t.Context()); err != nil || !got.LastAt.Equal(now) || got.Folder != "mine" || !got.Enabled {
		t.Errorf("settings %+v, error %v", got, err)
	}
	if got, err := db.Icon(t.Context()); err != nil || got.Shown || !got.Hinted {
		t.Errorf("icon %+v, error %v", got, err)
	}
	if seen, _, err := db.Recorder(t.Context()); err != nil || time.Since(seen) < time.Hour {
		t.Errorf("a recorder seems to be running: %v, %v", seen, err)
	}
}

// A database that can't be opened is replaced as well.
func TestSwapDamaged(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.db")
	db, err := store.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	path := filepath.Join(dir, "tapo.db")
	if err := os.WriteFile(path, []byte("this is not a database at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	if db, err := store.Open(path); err == nil {
		_ = db.Close()
		t.Fatal("it could be opened")
	}
	if _, err := backup.Prepare(t.Context(), source, path); err != nil {
		t.Fatal(err)
	}
	old, err := swap(path, store.Backup{Enabled: true}, store.Icon{Shown: true})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(old); err != nil || string(b) != "this is not a database at all" {
		t.Errorf("set aside %q, error %v", b, err)
	}
}
