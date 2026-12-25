package main

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// TestMain lets the test program stand in for the recorder, which the app starts
// as this same program with -record. It only records simulated plugs.
func TestMain(m *testing.M) {
	keyring.MockInit() // not the real credential store
	if !slices.Contains(os.Args, "-record") {
		os.Exit(m.Run())
	}
	s, _, _ := parse(os.Args)
	s.simulate = true
	db, err := s.open()
	if err != nil {
		log.Fatal(err)
	}
	lock, err := recorder.Lock(s.db)
	if err != nil {
		log.Fatal(err)
	}
	err = record(context.Background(), s, recorder.Config{DB: db, Interval: s.interval, Log: silent}, nil)
	_ = lock.Close()
	_ = db.Close()
	if err != nil {
		log.Fatal(err)
	}
}

var silent = log.New(io.Discard, "", 0)

func openTestDB(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tapo.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

// The recorder must work on the same database and plugs as the app that starts
// it, whatever they are.
func TestRecorderGetsTheSameSettings(t *testing.T) {
	for _, s := range []settings{
		{db: `C:\my data\tapo.db`, interval: 5 * time.Second},
		{db: "/home/me/-odd name.db", interval: 1500 * time.Millisecond, simulate: true},
		{db: "x.db", interval: time.Minute, hosts: []string{"192.0.2.1", "192.0.2.2"}},
	} {
		command := s.recordCommand("tapo.exe")
		got, record, stop := parse(command)
		if len(got.hosts) == 0 {
			got.hosts = nil
		}
		if command[0] != "tapo.exe" || !record || stop || !reflect.DeepEqual(got, s) {
			t.Errorf("%q gives %+v, record %t, stop %t, want %+v", command, got, record, stop, s)
		}
	}
	if s, record, stop := parse([]string{"tapo"}); record || stop || s.simulate || s.db != "" || s.interval != 5*time.Second {
		t.Errorf("without options: %+v, record %t, stop %t", s, record, stop)
	}
}

// Changing the login asks the recorder to stop, so that it starts again with the
// new one. One that has only just read the old login must notice as well.
func TestLoginChangedWhileStarting(t *testing.T) {
	db, path := openTestDB(t)
	watcher := recorder.NewWatcher(db, path, nil)
	s := settings{db: path, interval: time.Hour, hosts: []string{"192.0.2.1"}} // not a real address
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := record(ctx, s, recorder.Config{DB: db, Interval: s.interval, Log: silent}, func() (plug.Credentials, error) {
		old := plug.Credentials{Username: "me", Password: "old"}
		return old, watcher.Restart(t.Context()) // the user saves a new one right now
	})
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Error("the recorder goes on with the old login")
	}
}

// Clicks on the icon show the window. They start the app if there is none, but
// only once while it is starting.
func TestOpener(t *testing.T) {
	window, starts := false, 0
	ended := make(chan error)
	var startErr error
	o := &opener{
		show:  func() bool { return window },
		start: func() (func() error, error) { starts++; return func() error { return <-ended }, startErr },
	}
	open := func(want int) {
		t.Helper()
		if err := o.open(); !errors.Is(err, startErr) || starts != want {
			t.Fatalf("started %d times, want %d, error %v", starts, want, err)
		}
	}
	open(1)
	open(1) // a double click
	window = true
	open(1)
	window = false
	ended <- nil // it was closed
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		o.mu.Lock()
		gone := o.started.IsZero()
		o.mu.Unlock()
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("it does not notice that the app has ended")
		}
	}
	startErr = errors.New("no such file")
	open(2)
	open(3) // so a failure can be tried again
}

func TestFixedTargets(t *testing.T) {
	live := []store.Live{{Address: "192.0.2.2", Device: store.Device{MAC: "f", Name: "Freezer"}}}
	got := fixedTargets([]string{"192.0.2.2", "192.0.2.1", "192.0.2.2"}, live, func(string) monitor.Device { return nil })
	if len(got) != 2 || got[0].Addr != "192.0.2.1" || got[0].Info.MAC != "" || got[1].Info.MAC != "f" || got[1].Info.Name != "Freezer" {
		t.Errorf("got %+v", got)
	}
}
