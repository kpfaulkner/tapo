package history

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
)

type fakeSaver struct {
	rows map[string][]store.Minute // by MAC address
	err  error
}

func (f *fakeSaver) Save(_ context.Context, d store.Device, m store.Minute) error {
	if f.err != nil {
		return f.err
	}
	f.rows[d.MAC] = append(f.rows[d.MAC], m)
	return nil
}

var start = time.Unix(1_800_000_000, 0)

func poll(mac string, second, milliwatts, todayWh int) monitor.Status {
	return monitor.Status{
		Time: start.Add(time.Duration(second) * time.Second),
		Info: plug.Info{MAC: mac},
		Reading: plug.Reading{
			Usage: &plug.Usage{TodayWh: todayWh, MonthWh: todayWh},
			Meter: &plug.Meter{PowerMilliwatts: milliwatts, VoltageMillivolts: 240000, CurrentMilliamps: 10},
		},
	}
}

func row(minute, samples, avg, peak, todayWh int) store.Minute {
	return store.Minute{Start: start.Add(time.Duration(minute) * time.Minute), Samples: samples,
		PowerAvgMilliwatts: avg, PowerMaxMilliwatts: peak, VoltageAvgMillivolts: new(240000),
		CurrentAvgMilliamps: new(10), TodayWh: new(todayWh), MonthWh: new(todayWh)}
}

func TestCombinesPollsByMinute(t *testing.T) {
	f := &fakeSaver{rows: map[string][]store.Minute{}}
	r := NewRecorder(f)
	failed := poll("a", 65, 9000, 9)
	failed.Err = errors.New("offline")
	for _, s := range []monitor.Status{
		poll("a", 0, 1000, 1), poll("b", 1, 500, 7), poll("a", 59, 3000, 2),
		failed, // ends the first minute, but is not recorded itself
		poll("a", 185, 4000, 3),
	} {
		if _, err := r.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string][]store.Minute{"a": {row(0, 2, 2000, 3000, 2)}, "b": {row(0, 1, 500, 500, 7)}}
	if !reflect.DeepEqual(f.rows, want) {
		t.Errorf("got %+v, want %+v", f.rows, want)
	}

	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	want["a"] = append(want["a"], row(3, 1, 4000, 4000, 3))
	if !reflect.DeepEqual(f.rows, want) {
		t.Errorf("after Flush: got %+v, want %+v", f.rows, want)
	}
}

func TestReportsProblems(t *testing.T) {
	full := errors.New("disk full")
	r := NewRecorder(&fakeSaver{err: full})
	if _, err := r.Add(poll("a", 0, 1000, 1)); err != nil {
		t.Fatal(err)
	}
	if saved, err := r.Add(poll("a", 60, 1000, 1)); saved != 0 || !errors.Is(err, full) {
		t.Errorf("got %d saved, error %v; want %v", saved, err, full)
	}
	if _, err := r.Add(poll("", 61, 1000, 1)); err == nil {
		t.Error("no MAC address: want an error")
	}
}

// When the clock is set back, the minutes from before that must not wait until it
// has caught up, or everything until then ends up in one of them.
func TestClockSetBack(t *testing.T) {
	f := &fakeSaver{rows: map[string][]store.Minute{}}
	r := NewRecorder(f)
	const hour = 3600
	for _, s := range []monitor.Status{
		poll("a", 2*hour, 1000, 1), poll("gone", 2*hour, 500, 7),
		poll("a", 0, 2000, 2), poll("a", 30, 4000, 3), // two hours back
		poll("a", 60, 5000, 4),
	} {
		if _, err := r.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string][]store.Minute{
		"a":    {row(120, 1, 1000, 1000, 1), row(0, 2, 3000, 4000, 3)},
		"gone": {row(120, 1, 500, 500, 7)}, // although it doesn't answer any more
	}
	if !reflect.DeepEqual(f.rows, want) {
		t.Errorf("got %+v, want %+v", f.rows, want)
	}
}

// Plugs are polled at the same time, so a poll from just before a minute ends can
// arrive after one from the next. That is not a clock that was set back.
func TestPollsAcrossTheEndOfAMinute(t *testing.T) {
	f := &fakeSaver{rows: map[string][]store.Minute{}}
	r := NewRecorder(f)
	for _, s := range []monitor.Status{poll("a", 60, 1000, 1), poll("b", 59, 500, 7), poll("a", 65, 3000, 2)} {
		if _, err := r.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string][]store.Minute{"b": {row(0, 1, 500, 500, 7)}}
	if !reflect.DeepEqual(f.rows, want) {
		t.Errorf("got %+v, want %+v", f.rows, want)
	}
}
