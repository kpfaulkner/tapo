package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
	"github.com/kpfaulkner/tapo/internal/tray"
	"github.com/kpfaulkner/tapo/internal/version"
)

// TestMain lets the test program stand in for the recorder, which the app starts
// as this same program with -record. It only records simulated plugs.
func TestMain(m *testing.M) {
	keyring.MockInit() // not the real credential store
	if !slices.Contains(os.Args, "-record") {
		os.Exit(m.Run())
	}
	s, _, _ := parse(os.Args)
	if os.Getenv("TAPO_TEST_REAL") != "" { // see startReal
		if err := runRecorder(context.Background(), s); err != nil {
			log.Fatal(err)
		}
		return
	}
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

// startReal starts the recorder as it really runs, but with simulated plugs.
func startReal(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	s := settings{db: path, interval: 50 * time.Millisecond, simulate: true}
	c := s.recordCommand(os.Args[0])
	cmd := exec.Command(c[0], c[1:]...)
	cmd.Env = append(os.Environ(), "TAPO_TEST_REAL=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil { // the test failed before it ended
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return cmd
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(path), "recorder.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOneRecorderUntilStopped(t *testing.T) {
	db, path := openTestDB(t)
	if err := db.SetIcon(t.Context(), store.Icon{Shown: false}); err != nil { // not on the real taskbar
		t.Fatal(err)
	}
	first := startReal(t, path)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if live, err := db.Live(t.Context()); err == nil && len(live) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing is recorded")
		}
	}
	if build, err := db.RecorderBuild(t.Context()); err != nil || build != version.Build() {
		t.Errorf("build %q, error %v; want %q", build, err, version.Build())
	}

	// Another one ends by itself, without disturbing the first.
	if err := startReal(t, path).Wait(); err != nil {
		t.Errorf("the second recorder: %v", err)
	}
	if text := readLog(t, path); strings.Count(text, "recorder started") != 1 || strings.Contains(text, "recorder stopped") {
		t.Errorf("log: %s", text)
	}
	if seen, message, err := db.Recorder(t.Context()); err != nil || message != "" || time.Since(seen) > 10*time.Second {
		t.Errorf("the first was last seen at %v, message %q, error %v", seen, message, err)
	}

	// This is what tapo -stop does. It waits until the recorder has ended.
	if err := stopRecorder(settings{db: path}); err != nil {
		t.Fatal(err)
	}
	if err := first.Wait(); err != nil {
		t.Error(err)
	}
	if text := readLog(t, path); !strings.Contains(text, "recorder stopped") {
		t.Errorf("log: %s", text)
	}
	if err := stopRecorder(settings{db: path}); err != nil {
		t.Errorf("without a recorder: %v", err)
	}
}

// When it is started at login, the log is the only place that says what is wrong.
func TestLogsWhyItCannotStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 9999"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if err := startReal(t, path).Wait(); err == nil {
		t.Error("it ended as if all was well")
	}
	if text := readLog(t, path); !strings.Contains(text, "could not start") || !strings.Contains(text, "newer version of the app") {
		t.Errorf("log: %s", text)
	}
}

// The same goes for problems after the database was opened.
func TestLogsProblemsAfterOpeningTheDatabase(t *testing.T) {
	for _, tt := range []struct {
		name  string
		spoil func(db *sql.DB, path string) error
		want  string
	}{
		{"lock", func(_ *sql.DB, path string) error { return os.Mkdir(path+".lock", 0o700) }, "tapo.db.lock"},
		{"icon", func(db *sql.DB, _ string) error { _, err := db.Exec("DROP TABLE icon"); return err }, "no such table: icon"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "icon" && !tray.Supported {
				t.Skip("there is no icon on this system")
			}
			_, path := openTestDB(t)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			err = tt.spoil(db, path)
			_ = db.Close()
			if err != nil {
				t.Fatal(err)
			}
			if err := startReal(t, path).Wait(); err == nil {
				t.Error("it ended as if all was well")
			}
			if text := readLog(t, path); !strings.Contains(text, "could not start") || !strings.Contains(text, tt.want) {
				t.Errorf("log: %s", text)
			}
		})
	}
}

// Without a login, the app must be able to say so.
func TestRecorderWithoutLogin(t *testing.T) {
	db, path := openTestDB(t)
	err := record(t.Context(), settings{db: path}, recorder.Config{DB: db, Log: silent}, func() (plug.Credentials, error) {
		return plug.Credentials{}, creds.ErrNone
	})
	if !errors.Is(err, creds.ErrNone) {
		t.Errorf("error %v", err)
	}
	seen, message, err := db.Recorder(t.Context())
	if err != nil || time.Since(seen) < time.Hour || message != "The recorder could not start: "+creds.ErrNone.Error() {
		t.Errorf("seen %v, message %q, error %v", seen, message, err)
	}
}

func TestEnergyPlugs(t *testing.T) {
	addr := netip.MustParseAddr
	got := energyPlugs([]plug.Found{
		{Addr: addr("192.0.2.1"), Model: "P110M(AU)", MAC: "a"},
		{Addr: addr("192.0.2.2"), Model: "L530", MAC: "bulb"},
		{Addr: addr("192.0.2.3"), Model: "P115"}, // doesn't say which it is
	})
	want := []recorder.Plug{{Key: "a", Addr: "192.0.2.1"}, {Key: "192.0.2.3", Addr: "192.0.2.3"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestFixedTargets(t *testing.T) {
	live := []store.Live{{Address: "192.0.2.2", Device: store.Device{MAC: "f", Name: "Freezer"}}}
	got := fixedTargets([]string{"192.0.2.2", "192.0.2.1", "192.0.2.2"}, live, func(string) monitor.Device { return nil })
	if len(got) != 2 || got[0].Addr != "192.0.2.1" || got[0].Info.MAC != "" || got[1].Info.MAC != "f" || got[1].Info.Name != "Freezer" {
		t.Errorf("got %+v", got)
	}
}
