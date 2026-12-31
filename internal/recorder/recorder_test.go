package recorder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/appicon"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
	"github.com/kpfaulkner/tapo/internal/traymenu"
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
				{Addr: "4", Device: fakePlug{mac: "d", err: fmt.Errorf("login: %w", plug.ErrWrongPassword)}},
			}})
	}()
	eventually(t, "live values", func() bool { return addresses(t, db) == "1=a, 2= rejected, 3= unreachable, 4= rejected" })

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
	r := newRecorder(Config{DB: db, Interval: time.Hour,
		Log: log.New(io.Discard, "", 0), Connect: func(addr string) monitor.Device { return fakePlug{mac: at[addr]} }})
	ctx, cancel := context.WithCancel(context.Background())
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
		if err := db.StartRecorder(context.Background(), os.Getenv("TAPO_TEST_BUILD")); err != nil {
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

// After an update, the old recorder is still running.
func TestOtherVersionOfTheRecorderIsReplaced(t *testing.T) {
	db, path := openDB(t)
	recorderOf := func(build string) *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "TAPO_TEST_RECORDER="+path, "TAPO_TEST_BUILD="+build)
		return cmd
	}
	old := NewWatcher(db, path, func() *exec.Cmd { return recorderOf("") }) // one that doesn't say
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the old recorder", func() bool {
		seen, _, err := db.Recorder(t.Context())
		return err == nil && time.Since(seen) < staleAfter
	})
	w := NewWatcher(db, path, func() *exec.Cmd { return recorderOf("new") })
	w.Build = "new"
	watch := func(until func(Snapshot) bool) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		shown, done := make(chan Snapshot, 100), make(chan struct{})
		go func() {
			defer close(done)
			w.Run(ctx, func(s Snapshot) { shown <- s })
		}()
		eventually(t, "the recorder", func() bool { return until(<-shown) })
		cancel()
		<-done
	}
	watch(func(s Snapshot) bool {
		build, err := db.RecorderBuild(t.Context())
		return err == nil && build == "new" && len(s.Plugs) == 1 && s.Plugs[0].Err == nil
	})
	eventually(t, "the old one to end", func() bool { return old.children.Load() == 0 })

	// The same version is left alone.
	n := 0
	watch(func(s Snapshot) bool {
		if s.Message != "" {
			t.Errorf("message %q", s.Message)
		}
		n++
		return n == 4
	})
	if w.children.Load() != 1 || w.starts.Load() != 0 {
		t.Errorf("%d recorders, %d starts", w.children.Load(), w.starts.Load())
	}
	if err := w.Stop(); err != nil {
		t.Fatal(err)
	}
}

// After the user stopped the recorder, the app leaves it at that until it is
// opened again.
func TestPausedRecorderIsNotStarted(t *testing.T) {
	db, path := openDB(t)
	w := NewWatcher(db, path, func() *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "TAPO_TEST_RECORDER="+path)
		return cmd
	})
	watch := func() (shown chan Snapshot, end func()) {
		ctx, cancel := context.WithCancel(context.Background())
		shown = make(chan Snapshot, 100)
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.Run(ctx, func(s Snapshot) { shown <- s })
		}()
		return shown, func() { cancel(); <-done }
	}
	runs := func(s Snapshot) bool { return len(s.Plugs) == 1 && s.Plugs[0].Err == nil }
	shown, end := watch()
	eventually(t, "the recorder", func() bool { return runs(<-shown) })
	if err := db.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	const stopped = "Recording was stopped. Close and open this window to go on."
	eventually(t, "the message", func() bool { return (<-shown).Message == stopped })
	eventually(t, "the recorder to end", func() bool { return w.children.Load() == 0 })
	time.Sleep(3 * watchInterval)
	if w.children.Load() != 0 || w.starts.Load() != 0 {
		t.Error("it was started again")
	}
	end()
	shown, end = watch() // as when the app is opened
	eventually(t, "the recorder again", func() bool { return runs(<-shown) })
	end()
	if err := w.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestShowsState(t *testing.T) {
	db, _ := openDB(t)
	var got traymenu.Menu
	shown := false
	r := newRecorder(Config{DB: db, Log: log.New(io.Discard, "", 0),
		Show: func(m traymenu.Menu, s bool) { got, shown = m, s }})
	r.save(monitor.Status{Addr: "1", Time: time.Now(), Info: plug.Info{MAC: "a", Name: "Lamp"},
		Reading: plug.Reading{Usage: &plug.Usage{PowerMilliwatts: 5000, TodayWh: 700}}})
	r.show(t.Context())
	if !shown || got.Tip != "5.0 W now, 0.7 kWh today. 1 of 1 plugs online." || got.Mark != appicon.None ||
		!slices.Equal(got.Plugs, []traymenu.Plug{{Name: "Lamp", Power: "5.0 W"}}) {
		t.Errorf("got %+v, shown %t", got, shown)
	}
	if err := db.SaveAlert(t.Context(), store.Alert{At: time.Now(), Title: "Lamp", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	r.show(t.Context())
	if got.Mark != appicon.Alert {
		t.Errorf("with an alert: %+v", got)
	}
	state, err := db.AlertState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.SeeAlerts(t.Context(), state.Newest), db.SetIcon(t.Context(), store.Icon{})); err != nil {
		t.Fatal(err)
	}
	r.show(t.Context())
	if got.Mark != appicon.None || shown {
		t.Errorf("seen and switched off: %+v, shown %t", got, shown)
	}
	_ = db.Close()
	r.show(t.Context())
	if got.Mark != appicon.Problem || !strings.Contains(got.Tip, "Could not read the database") || !shown {
		t.Errorf("without a database: %+v, shown %t", got, shown)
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

// After the clock was set back, a recorder that has ended was last seen in the
// future. It must be started again, and not when the clock has caught up.
func TestRecorderSeenInTheFuture(t *testing.T) {
	db, path := openDB(t)
	for _, tt := range []struct {
		ahead time.Duration
		want  bool
	}{{0, true}, {5 * time.Second, true}, {2 * time.Hour, false}, {-2 * time.Hour, false}} {
		if err := db.StartRecorder(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		change(t, path, "UPDATE recorder SET seen_at = seen_at + ?", int64(tt.ahead/time.Second))
		if _, running, err := NewWatcher(db, path, nil).snapshot(t.Context()); err != nil || running != tt.want {
			t.Errorf("seen %v ahead: running %t, error %v; want %t", tt.ahead, running, err, tt.want)
		}
	}
}

// change changes the database in a way that the store can't.
func change(t *testing.T, path, statement string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(statement, args...); err != nil {
		t.Fatal(err)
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
