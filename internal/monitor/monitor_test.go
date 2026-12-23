package monitor

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
)

type fakeDevice struct {
	polls int
	errs  map[int]error // by poll number, from 1
}

func (f *fakeDevice) Info(context.Context) (plug.Info, error) {
	f.polls++
	return plug.Info{Name: "Lamp"}, f.errs[f.polls]
}

func (f *fakeDevice) Read(context.Context) (plug.Reading, error) {
	return plug.Reading{Usage: &plug.Usage{PowerMilliwatts: f.polls * 1000}}, nil
}

// runFor polls d every second for the given time, on a fake clock.
func runFor(t *testing.T, d Device, length time.Duration) []Status {
	t.Helper()
	var got []Status
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), length)
		defer cancel()
		Run(ctx, []Target{{"a", d}}, time.Second, func(s Status) { got = append(got, s) })
	})
	return got
}

func TestFailureKeepsLastReadingAndRecovers(t *testing.T) {
	offline := errors.New("offline")
	got := runFor(t, &fakeDevice{errs: map[int]error{2: offline}}, 2500*time.Millisecond)
	if len(got) != 3 {
		t.Fatalf("got %d reports, want 3", len(got))
	}
	if !errors.Is(got[1].Err, offline) || got[1].Info.Name != "Lamp" || got[1].Reading.PowerWatts() != 1 {
		t.Errorf("failed poll: got %+v, want the error with the first reading", got[1])
	}
	if got[2].Err != nil || got[2].Reading.PowerWatts() != 3 {
		t.Errorf("after recovery: got %+v", got[2])
	}
}

func TestRejectedCredentialsStopPolling(t *testing.T) {
	d := &fakeDevice{errs: map[int]error{1: fmt.Errorf("login: %w", plug.ErrAuthRejected)}}
	if got := runFor(t, d, 10*time.Second); len(got) != 1 || d.polls != 1 {
		t.Errorf("got %d reports from %d polls, want 1 of each", len(got), d.polls)
	}
}
