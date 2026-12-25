package main

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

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
