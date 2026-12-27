package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/backup"
	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// testApp is the app without a real window. It starts real recorders, of
// simulated plugs (see TestMain).
type testApp struct {
	*application
	t *testing.T
	h *guitest.Harness
}

// newTestApp starts the app for the database at path.
func newTestApp(t *testing.T, path string) *testApp {
	t.Helper()
	t.Setenv("TAPO_USERNAME", "")
	t.Setenv("TAPO_PASSWORD", "")
	if err := creds.Save(plug.Credentials{Username: "me", Password: "secret"}); err != nil { // not really, see TestMain
		t.Fatal(err)
	}
	h := guitest.New(1100, 760)
	a := &testApp{t: t, h: h, application: &application{app: h.App, program: os.Args[0], entry: "tapo-test-none",
		settings: settings{db: path, interval: 50 * time.Millisecond}}}
	if err := a.open(); err != nil {
		a.showFailure(t.Context(), err)
	} else {
		a.begin(t.Context(), "")
	}
	t.Cleanup(func() {
		if err := a.finish(); err != nil {
			t.Error(err)
		}
		if l, err := recorder.TryLock(path); err != nil {
			t.Errorf("a recorder is still running: %v", err)
		} else {
			_ = l.Close()
		}
	})
	return a
}

// waitFor waits until a text that contains want is drawn.
func (a *testApp) waitFor(want string) {
	a.t.Helper()
	for deadline := time.Now().Add(40 * time.Second); !a.h.Step().TextContaining(want); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			a.t.Fatalf("%q is not shown; texts = %q", want, a.h.Frame().Texts())
		}
	}
}

// restoreFrom restores a backup, as if chosen and confirmed in the window.
func (a *testApp) restoreFrom(file string) {
	a.t.Helper()
	r := a.restorer(a.t.Context())
	if _, err := r.Prepare(a.t.Context(), file); err != nil {
		a.t.Fatal(err)
	}
	r.Restore()
}

// readings returns how many minutes plug "a" has in the open database.
func readings(t *testing.T, db *store.Store) int {
	t.Helper()
	m, err := db.Minutes(t.Context(), "a", time.Unix(0, 0), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// makeDB makes a database at path with a number of readings of plug "a".
func makeDB(t *testing.T, path string, minutes int) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for i := range minutes {
		m := store.Minute{Start: time.Now().Truncate(time.Minute).Add(time.Duration(-i) * time.Minute), Samples: 1}
		if err := db.Save(t.Context(), store.Device{MAC: "a", Name: "Lamp"}, m); err != nil {
			t.Fatal(err)
		}
	}
}

// makeBackup makes a backup with a number of readings, and returns the file.
func makeBackup(t *testing.T, minutes int) string {
	t.Helper()
	path, folder := filepath.Join(t.TempDir(), "source.db"), t.TempDir()
	makeDB(t, path, minutes)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := backup.Make(t.Context(), db, path, folder, time.Now()); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 1 {
		t.Fatalf("backups %v, error %v", files, err)
	}
	return filepath.Join(folder, files[0].Name())
}

func TestRestoreWhileRecording(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	makeDB(t, path, 3)
	file := makeBackup(t, 30)
	a := newTestApp(t, path)
	a.waitFor("Fridge") // so the recorder works
	if err := a.db.SetBackup(t.Context(), true, "mine"); err != nil {
		t.Fatal(err)
	}

	a.restoreFrom(file)
	a.waitFor("Restoring the backup...")
	a.waitFor("Restored. The earlier history was kept in ")
	a.waitFor("Fridge") // it records again
	if n := readings(t, a.db); n != 30 {
		t.Errorf("%d readings, want the 30 of the backup", n)
	}
	if b, err := a.db.Backup(t.Context()); err != nil || b.Folder != "mine" {
		t.Errorf("backup settings %+v, error %v, want this computer's", b, err)
	}
	kept, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*before*"))
	if err != nil || len(kept) == 0 {
		files, _ := os.ReadDir(filepath.Dir(path))
		t.Fatalf("the earlier history is gone, files %v", files)
	}
}

func TestRestoreThatFailsKeepsHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	makeDB(t, path, 3)
	a := newTestApp(t, path)
	a.waitFor("Fridge")
	a.restore(t.Context(), t.TempDir()) // nothing was prepared
	a.waitFor("Not restored: ")
	a.waitFor("Fridge")
	if n := readings(t, a.db); n != 3 {
		t.Errorf("%d readings, want the 3 it had", n)
	}
}

// A recorder that hangs keeps the database, so it can't be replaced.
func TestRestoreWhenRecorderWillNotStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	makeDB(t, path, 3)
	file := makeBackup(t, 30)
	lock, err := recorder.TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	stuck, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	beat := func() {
		if _, err := stuck.Beat(t.Context(), ""); err != nil { // ignoring that it should stop
			t.Error(err)
		}
	}
	beat()
	a := newTestApp(t, path)
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case <-time.After(time.Second):
				beat()
			}
		}
	}()
	t.Cleanup(func() { // before that of the app
		close(quit)
		<-done
		_ = stuck.Close()
		_ = lock.Close()
	})

	a.restoreFrom(file)
	a.waitFor("Not restored: the recorder did not stop in time")
	if n := readings(t, a.db); n != 3 {
		t.Errorf("%d readings, want the 3 it had", n)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "tapo.db") || strings.Contains(f.Name(), "before") {
			t.Errorf("left %s behind", f.Name())
		}
	}
}

func TestRestoreOverDamagedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	if err := os.WriteFile(path, []byte("this is not a database at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := makeBackup(t, 30)
	a := newTestApp(t, path)
	a.waitFor("Could not open the history")
	a.restoreFrom(file)
	a.waitFor("Restored. ")
	a.waitFor("Fridge")
	if n := readings(t, a.db); n != 30 {
		t.Errorf("%d readings, want the 30 of the backup", n)
	}
	// Backups go on where this one was.
	if b, err := a.db.Backup(t.Context()); err != nil || !b.Enabled || b.Folder != filepath.Dir(file) {
		t.Errorf("backup settings %+v, error %v", b, err)
	}
}

// Closing the window during a restore must not end recording that is to go on.
func TestCloseWhileRestoring(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("changes the programs that run at login")
	}
	path := filepath.Join(t.TempDir(), "tapo.db")
	makeDB(t, path, 3)
	file := makeBackup(t, 30)
	a := newTestApp(t, path)
	a.waitFor("Fridge")
	a.entry = "tapo-test-restore"
	t.Cleanup(func() { _ = autostart.Remove(a.entry) })
	if err := a.setKeep(true); err != nil {
		t.Fatal(err)
	}
	a.restoreFrom(file)
	if err := a.finish(); err != nil { // without the steps in which the app would go on
		t.Fatal(err)
	}
	if err := autostart.Remove(a.entry); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if live, err := db.Live(t.Context()); err == nil && len(live) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing records")
		}
	}
	if err := recorder.NewWatcher(db, path, nil).Stop(); err != nil {
		t.Error(err)
	}
}

// Opening an old database says so, as other copies of the app can't open it then.
func TestUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	for i, want := range []bool{false, false, true, false} {
		if i == 2 {
			old, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := old.Exec("DROP TABLE note; DROP TABLE gap_power; ALTER TABLE recorder DROP COLUMN build; DROP TABLE hour_use; DROP TABLE icon; ALTER TABLE recorder DROP COLUMN paused; PRAGMA user_version = 7"); err != nil {
				t.Fatal(err)
			}
			_ = old.Close()
		}
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if db.Upgraded() != want {
			t.Errorf("opened %d times: upgraded %t", i+1, !want)
		}
		_ = db.Close()
	}
}
