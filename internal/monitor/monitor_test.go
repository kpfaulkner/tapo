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
		Run(ctx, []Target{{Addr: "a", Device: d}}, time.Second, func(s Status) { got = append(got, s) })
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

func TestEnergyOfAnEarlierDayIsLeftOut(t *testing.T) {
	read := time.Date(2026, 12, 30, 23, 50, 0, 0, time.Local)
	usage := &plug.Usage{TodayWh: 3100, MonthWh: 9000}
	s := Status{Reading: plug.Reading{Usage: usage}}
	for _, tt := range []struct {
		later        time.Duration
		today, month int
	}{{5 * time.Minute, 3100, 9000}, {time.Hour, 0, 9000}, {25 * time.Hour, 0, 0}} {
		s.Time = read.Add(tt.later)
		if u := s.Outdated(read).Reading.Usage; u.TodayWh != tt.today || u.MonthWh != tt.month {
			t.Errorf("after %s: %+v", tt.later, u)
		}
	}
	if usage.TodayWh != 3100 {
		t.Error("it changed the original")
	}
}

// A plug that was used and then unplugged used nothing the next day.
func TestUnpluggedOvernight(t *testing.T) {
	offline := map[int]error{}
	for i := 2; i < 100; i++ {
		offline[i] = errors.New("offline")
	}
	d := &todayDevice{fakeDevice{errs: offline}}
	var got []Status
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Hour)
		defer cancel()
		Run(ctx, []Target{{Addr: "a", Device: d, Info: plug.Info{MAC: "m"}}}, time.Hour, func(s Status) { got = append(got, s) })
	})
	if n := got[0].Reading.Usage.TodayWh; n != 3100 {
		t.Errorf("%d Wh while it was read", n)
	}
	if n := got[len(got)-1].Reading.Usage.TodayWh; n != 0 {
		t.Errorf("%d Wh the next day", n)
	}
}

type todayDevice struct{ fakeDevice }

func (d *todayDevice) Read(context.Context) (plug.Reading, error) {
	return plug.Reading{Usage: &plug.Usage{TodayWh: 3100}}, nil
}

// What is known about a plug is reported until it answers.
func TestKnownInfo(t *testing.T) {
	d := &fakeDevice{errs: map[int]error{1: errors.New("offline")}}
	var got []Status
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		Run(ctx, []Target{{Addr: "a", Device: d, Info: plug.Info{MAC: "m", Name: "Freezer"}}}, time.Second, func(s Status) { got = append(got, s) })
	})
	if len(got) != 2 || got[0].Info.MAC != "m" || got[0].Err == nil || got[1].Info.Name != "Lamp" {
		t.Errorf("got %+v", got)
	}
}

// This can't lock the plug, so it is tried again.
func TestWrongPasswordKeepsPolling(t *testing.T) {
	d := &fakeDevice{errs: map[int]error{1: fmt.Errorf("login: %w", plug.ErrWrongPassword)}}
	if got := runFor(t, d, 1500*time.Millisecond); len(got) != 2 || got[0].Err == nil || got[1].Err != nil {
		t.Errorf("got %+v, want a failure and then a reading", got)
	}
}

func TestRejectedCredentialsStopPolling(t *testing.T) {
	d := &fakeDevice{errs: map[int]error{1: fmt.Errorf("login: %w", plug.ErrAuthRejected)}}
	if got := runFor(t, d, 10*time.Second); len(got) != 1 || d.polls != 1 {
		t.Errorf("got %d reports from %d polls, want 1 of each", len(got), d.polls)
	}
}
