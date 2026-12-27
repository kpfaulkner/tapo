package recorder

import (
	"context"
	"errors"
	"io"
	"log"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
)

// The recorder must look for plugs by itself, and more often while there are none
// or while one is missing.
func TestLooksForPlugs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // which has its own clock
		db, _ := openDB(t)
		began := time.Now()
		var at []time.Duration // of each search
		lamp := &fakePlug{mac: "a"}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, Config{DB: db, Interval: 5 * time.Second, Log: log.New(io.Discard, "", 0),
				Connect: func(string) monitor.Device { return lamp },
				Find: func(context.Context) ([]Plug, error) {
					at = append(at, time.Since(began).Round(5*time.Second))
					time.Sleep(3 * time.Second) // as long as a real one takes
					switch len(at) {
					case 1:
						return nil, errors.New("no network")
					case 2:
						return nil, nil
					}
					return []Plug{{Key: "a", Addr: "1"}}, nil
				}})
		}()
		message := func(want string) {
			t.Helper()
			if _, got, err := db.Recorder(t.Context()); err != nil || got != want {
				t.Errorf("after %v: message %q, error %v; want %q", time.Since(began), got, err, want)
			}
		}
		time.Sleep(10 * time.Second)
		message("Could not look for plugs: no network")
		time.Sleep(15 * time.Second)
		message("No plugs found yet, still looking.")
		time.Sleep(25 * time.Second)
		message("")
		if got := addresses(t, db); got != "1=a" {
			t.Errorf("polls %q", got)
		}
		time.Sleep(10 * time.Minute)
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if len(at) != 5 || at[0] != 0 {
			t.Fatalf("searched at %v", at)
		}
		for i, want := range []time.Duration{findIntervalNone, findIntervalNone, findInterval, findInterval} {
			if gap := at[i+1] - at[i]; gap < want || gap > want+10*time.Second {
				t.Errorf("search %d came %v after the one before, want about %v", i+2, gap, want)
			}
		}
	})
}

func TestLooksForMissingPlugMoreOften(t *testing.T) {
	r := &recorder{polls: map[string]*polling{"a": {}, "b": {}}}
	r.polls["b"].missing.Store(true)
	if got := r.findDelay(); got != findIntervalMissing {
		t.Errorf("next search in %v, want %v", got, findIntervalMissing)
	}
}

// With fixed addresses there is nothing to look for.
func TestFixedPlugsAreNotLookedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, _ := openDB(t)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		err := Run(ctx, Config{DB: db, Interval: time.Minute, Log: log.New(io.Discard, "", 0),
			Fixed: []monitor.Target{{Addr: "1", Device: fakePlug{err: plug.ErrAuthRejected}}},
			Find: func(context.Context) ([]Plug, error) {
				t.Error("looked for plugs")
				return nil, nil
			}})
		if err != nil {
			t.Error(err)
		}
	})
}

// A recorder that can't be started is tried a few times, and then the user is told.
func TestGivesUpStartingTheRecorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, path := openDB(t)
		began := time.Now()
		var at []time.Duration // of each start
		w := NewWatcher(db, path, func() *exec.Cmd {
			at = append(at, time.Since(began).Round(time.Second))
			return exec.Command(filepath.Join(filepath.Dir(path), "no such program"))
		})
		ctx, cancel := context.WithCancel(t.Context())
		var messages []string
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.Run(ctx, func(s Snapshot) { messages = append(messages, s.Message) })
		}()
		time.Sleep(5 * time.Minute)
		cancel()
		<-done
		if want := []time.Duration{0, startWait, 2 * startWait}; !slices.Equal(at, want) {
			t.Errorf("started at %v, want %v", at, want)
		}
		const last = "The recorder keeps stopping. See recorder.log beside the database."
		if !slices.Contains(messages, "Starting the recorder...") || messages[len(messages)-1] != last ||
			messages[0] == messages[1] || slices.Index(messages, last) < int(3*startWait/watchInterval)-2 {
			t.Errorf("messages %q", slices.Compact(messages))
		}
	})
}
