package recorder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/history"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
)

type fakePlug struct {
	mac string
	err error
}

func (f fakePlug) Info(context.Context) (plug.Info, error) {
	return plug.Info{MAC: f.mac, Name: f.mac, On: true}, f.err
}

func (f fakePlug) Read(context.Context) (plug.Reading, error) {
	return plug.Reading{Usage: &plug.Usage{PowerMilliwatts: 5000, TodayWh: 7, MonthWh: 8}}, nil
}

func openDB(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tapo.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for: " + what)
		}
	}
}

// addresses returns the live plugs as "address=mac problem", in order.
func addresses(t *testing.T, db *store.Store) string {
	t.Helper()
	live, err := db.Live(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range live {
		out = append(out, strings.TrimSpace(l.Address+"="+l.Device.MAC+" "+l.Problem))
	}
	return strings.Join(out, ", ")
}

func TestRecordsUntilAskedToStop(t *testing.T) {
	db, _ := openDB(t)
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), Config{DB: db, Interval: 10 * time.Millisecond, Log: log.New(io.Discard, "", 0),
			Fixed: []monitor.Target{
				{Addr: "1", Device: fakePlug{mac: "a"}},
				{Addr: "2", Device: fakePlug{mac: "b", err: plug.ErrAuthRejected}},
				{Addr: "3", Device: fakePlug{mac: "c", err: errors.New("timeout")}},
			}})
	}()
	eventually(t, "live values", func() bool { return addresses(t, db) == "1=a, 2= rejected, 3= unreachable" })

	if err := db.RequestStop(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop")
	}
	if newest, err := db.Newest(context.Background()); err != nil || newest.IsZero() {
		t.Errorf("the unfinished minute was not saved: %v, %v", newest, err)
	}
	if seen, _, _ := db.Recorder(context.Background()); time.Since(seen) < time.Hour {
		t.Error("still marked as running")
	}
}

func TestFollowsPlugsToNewAddresses(t *testing.T) {
	db, _ := openDB(t)
	at := map[string]string{} // MAC by address
	r := &recorder{polls: map[string]*polling{}, Config: Config{DB: db, Interval: time.Hour,
		Log: log.New(io.Discard, "", 0), Connect: func(addr string) monitor.Device { return fakePlug{mac: at[addr]} }}}
	ctx, cancel := context.WithCancel(context.Background())
	r.history = history.NewRecorder(db)
	defer func() {
		cancel()
		for _, p := range r.polls {
			<-p.done
		}
	}()
	find := func(want string, plugs ...Plug) {
		t.Helper()
		for _, p := range plugs {
			at[p.Addr] = p.Key
		}
		r.found(ctx, plugs, nil)
		eventually(t, want, func() bool { return addresses(t, db) == want })
	}

	find("")
	if r.message() == "" || r.findDelay() != findIntervalNone {
		t.Errorf("no plugs: message %q, next search in %v", r.message(), r.findDelay())
	}
	find("1=a, 2=b", Plug{"a", "1"}, Plug{"b", "2"})
	if r.message() != "" || r.findDelay() != findInterval {
		t.Errorf("found: message %q, next search in %v", r.message(), r.findDelay())
	}
	find("1=a, 2=b", Plug{"a", "1"})                 // b did not answer
	find("1=b, 2=a", Plug{"a", "2"}, Plug{"b", "1"}) // swapped
	find("1=c, 2=a", Plug{"c", "1"})                 // b is gone and c has its address
}

func TestSaysWhenMacOSMayBlockPlugs(t *testing.T) {
	defer func(was string) { goos = was }(goos)
	noRoute := fmt.Errorf("login: %w", errors.Join(errors.New("TPAP"), &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}))
	polled := func(errs ...error) map[string]*polling {
		polls := map[string]*polling{}
		for i, err := range errs {
			p := &polling{}
			p.blocked.Store(maybeBlocked(err))
			polls[fmt.Sprint(i)] = p
		}
		return polls
	}
	for _, tt := range []struct {
		name, goos string
		find       error
		plugs      []error
		blocked    bool
	}{
		{"cannot search", "darwin", noRoute, nil, true},
		{"cannot search on Windows", "windows", noRoute, nil, false},
		{"another problem", "darwin", errors.New("no network"), nil, false},
		{"none found", "darwin", nil, nil, false},
		{"no plug can be reached", "darwin", nil, []error{noRoute, noRoute}, true},
		{"one plug is off", "darwin", nil, []error{noRoute, nil}, false},
		{"all off on Windows", "windows", nil, []error{noRoute}, false},
	} {
		goos = tt.goos
		r := &recorder{polls: polled(tt.plugs...), Config: Config{Log: log.New(io.Discard, "", 0)}}
		r.found(t.Context(), nil, tt.find)
		if got := r.message(); (got == blockedMessage) != tt.blocked {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
}

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	l, err := TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLock(path); !errors.Is(err, ErrLocked) {
		t.Errorf("second lock: %v", err)
	}
	_ = l.Close()
	l, err = TryLock(path)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	_ = l.Close()
}

// TestMain lets the test program stand in for the recorder.
func TestMain(m *testing.M) {
	if path := os.Getenv("TAPO_TEST_RECORDER"); path != "" {
		l, err := Lock(path)
		if err != nil {
			os.Exit(0)
		}
		defer func() { _ = l.Close() }()
		db, err := store.Open(path)
		if err != nil {
			os.Exit(1)
		}
		_ = Run(context.Background(), Config{DB: db, Interval: 50 * time.Millisecond, Log: log.New(io.Discard, "", 0),
			Fixed: []monitor.Target{{Addr: "1", Device: fakePlug{mac: "a"}}}})
		return
	}
	os.Exit(m.Run())
}

func TestWatcherStartsAndStopsRecorder(t *testing.T) {
	db, path := openDB(t)
	w := NewWatcher(db, path, func() *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "TAPO_TEST_RECORDER="+path)
		return cmd
	})
	ctx, cancel := context.WithCancel(context.Background())
	shown := make(chan Snapshot, 100)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx, func(s Snapshot) { shown <- s })
	}()
	eventually(t, "live values from the recorder", func() bool {
		s := <-shown
		return len(s.Plugs) == 1 && s.Plugs[0].Err == nil && s.Plugs[0].Info.MAC == "a" && s.Message == ""
	})
	if _, err := TryLock(path); !errors.Is(err, ErrLocked) {
		t.Errorf("the recorder does not hold the lock: %v", err)
	}
	cancel()
	<-done
	if err := w.Stop(); err != nil {
		t.Fatal(err)
	}
	if w.children.Load() != 0 {
		t.Error("the recorder is still running")
	}
}

func TestStaleRecorderShowsNoLiveValues(t *testing.T) {
	db, path := openDB(t)
	if err := db.SaveLive(t.Context(), liveOf(monitor.Status{Addr: "1", Time: time.Now()})); err != nil {
		t.Fatal(err)
	}
	s, running, err := NewWatcher(db, path, nil).snapshot(t.Context())
	if err != nil || running || len(s.Plugs) != 1 || !errors.Is(s.Plugs[0].Err, ErrNotRunning) {
		t.Errorf("got %+v, running %t, error %v", s, running, err)
	}
}

func TestLogStartsAgainWhenBig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recorder.log")
	l, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.f.Close() }()
	for _, n := range []int{maxLogSize, 10} {
		if _, err := l.Write(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
	}
	for p, want := range map[string]int64{path: 10, path + ".old": maxLogSize} {
		if info, err := os.Stat(p); err != nil || info.Size() != want {
			t.Errorf("%s: %v, %v", p, info, err)
		}
	}
}
