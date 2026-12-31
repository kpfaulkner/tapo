package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// lockFor keeps the database at path locked for a while.
func lockFor(t *testing.T, path string, length time.Duration) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1) // a transaction belongs to a connection
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	time.AfterFunc(length, func() {
		defer close(done)
		_, _ = db.Exec("ROLLBACK")
		_ = db.Close()
	})
	t.Cleanup(func() { <-done })
}

// newKeepingApp starts an app whose recorder goes on when the window closes. The
// window then doesn't wait for that, which would hide that it must wait for saves.
func newKeepingApp(t *testing.T) (a *testApp, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("changes the programs that run at login")
	}
	path = filepath.Join(t.TempDir(), "tapo.db")
	a = newTestApp(t, path)
	a.waitFor("Fridge")
	a.entry = "tapo-test-close"
	t.Cleanup(func() { _ = autostart.Remove(a.entry) })
	if err := a.setKeep(true); err != nil {
		t.Fatal(err)
	}
	return a, path
}

// stopKept stops the recorder that an app left running.
func stopKept(t *testing.T, path string) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := recorder.NewWatcher(db, path, nil).Stop(); err != nil {
		t.Error(err)
	}
}

func TestCloseWhileSaving(t *testing.T) {
	a, path := newKeepingApp(t)
	a.click("Costs")
	a.click("Prices")
	a.click("0.25") // the placeholder of the price
	a.h.TypeText("0.3").Step()

	lockFor(t, path, time.Second)
	a.h.HoldAsync(true)
	a.click("Save")
	if err := a.finish(); err != nil {
		t.Fatal(err)
	}
	// Right now, as the program would have ended. store.Open would wait for the lock.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var lists int
	err = db.QueryRow("SELECT count(*) FROM price_list").Scan(&lists)
	_ = db.Close()
	if err != nil || lists != 1 {
		t.Errorf("%d lists of prices are saved, want 1; error %v", lists, err)
	}
	stopKept(t, path)
}

// The recorder is asked to stop to use a new login. If the window closes before it
// was started again, recording must go on all the same.
func TestCloseWhileSavingLogin(t *testing.T) {
	a, path := newKeepingApp(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.showLogin(ctx, "")
	a.click("Email")
	a.h.TypeText("me").Step()
	a.click("Password")
	a.h.TypeText("second").Step()

	lockFor(t, path, time.Second)
	a.h.HoldAsync(true)
	a.click("Save")
	cancel() // as when the window closes
	if err := a.finish(); err != nil {
		t.Error(err)
	}
	wantLogin(t, plug.Credentials{Username: "me", Password: "second"})

	// The old recorder ends within a second or so.
	time.Sleep(3 * time.Second)
	if l, err := recorder.TryLock(path); err == nil {
		_ = l.Close()
		t.Error("nothing records any more")
	} else if !errors.Is(err, recorder.ErrLocked) {
		t.Error(err)
	}
	stopKept(t, path)
}
