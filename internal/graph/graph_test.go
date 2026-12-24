package graph

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

// A zone that is not a whole number of hours from UTC.
var zone = time.FixedZone("ACST", 9*3600+1800)

func at(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, zone) }

type reading struct {
	mac       string
	at        time.Time
	watts, wh int
}

func load(t *testing.T, mac string, r Range, now time.Time, readings ...reading) Data {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, r := range readings {
		m := store.Minute{Start: r.at, Samples: 1, PowerAvgMilliwatts: r.watts * 1000, TodayWh: new(r.wh)}
		if err := s.Save(t.Context(), store.Device{MAC: r.mac, Name: r.mac}, m); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Load(t.Context(), s, mac, r, now)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// want checks the periods that have readings, given by start time.
func want(t *testing.T, name string, got []Point, want map[time.Time]float64) {
	t.Helper()
	n := 0
	for _, p := range got {
		v, ok := want[p.Start]
		if ok {
			n++
		}
		if ok != p.OK || math.Abs(v-p.Value) > 1e-9 {
			t.Errorf("%s at %v: got %v, %t; want %v, %t", name, p.Start, p.Value, p.OK, v, ok)
		}
	}
	if n != len(want) {
		t.Errorf("%s: only %d of %d wanted periods exist", name, n, len(want))
	}
}

func TestPeriods(t *testing.T) {
	now := at(24, 16, 47)
	for r, w := range map[Range]struct {
		points, bars       int
		firstPoint, lastPt time.Time
		firstBar, lastBar  time.Time
	}{
		LastHour:  {60, 12, at(24, 15, 48), at(24, 16, 47), at(24, 15, 50), at(24, 16, 45)},
		LastDay:   {288, 24, at(23, 16, 50), at(24, 16, 45), at(23, 17, 0), at(24, 16, 0)},
		LastWeek:  {336, 7, at(17, 17, 0), at(24, 16, 30), at(18, 0, 0), at(24, 0, 0)},
		LastMonth: {360, 30, at(-6, 18, 0), at(24, 16, 0), at(-5, 0, 0), at(24, 0, 0)},
	} {
		d := load(t, "", r, now)
		if len(d.Power) != w.points || !d.Power[0].Start.Equal(w.firstPoint) || !d.Power[w.points-1].Start.Equal(w.lastPt) {
			t.Errorf("%s power: %d points from %v to %v", ranges[r].name, len(d.Power), d.Power[0].Start, d.Power[len(d.Power)-1].Start)
		}
		if len(d.Energy) != w.bars || !d.Energy[0].Start.Equal(w.firstBar) || !d.Energy[w.bars-1].Start.Equal(w.lastBar) {
			t.Errorf("%s energy: %d bars from %v to %v", ranges[r].name, len(d.Energy), d.Energy[0].Start, d.Energy[len(d.Energy)-1].Start)
		}
	}
}

func TestCombinesPlugs(t *testing.T) {
	readings := []reading{
		// Within one 5 minute point, a has two readings and b only one.
		{"a", at(24, 12, 0), 100, 50}, {"a", at(24, 12, 1), 200, 53}, {"b", at(24, 12, 2), 1000, 400},
		{"a", at(24, 13, 0), 60, 60},
	}
	d := load(t, "", LastDay, at(24, 16, 0), readings...)
	want(t, "power", d.Power, map[time.Time]float64{at(24, 12, 0): 1150, at(24, 13, 0): 60})
	want(t, "energy", d.Energy, map[time.Time]float64{at(24, 12, 0): 0.453, at(24, 13, 0): 0.007})
	if len(d.Devices) != 2 {
		t.Errorf("devices: %v", d.Devices)
	}

	d = load(t, "a", LastDay, at(24, 16, 0), readings...)
	want(t, "power of a", d.Power, map[time.Time]float64{at(24, 12, 0): 150, at(24, 13, 0): 60})
	want(t, "energy of a", d.Energy, map[time.Time]float64{at(24, 12, 0): 0.053, at(24, 13, 0): 0.007})
}

func TestEnergyAcrossDays(t *testing.T) {
	d := load(t, "a", LastWeek, at(24, 16, 0),
		reading{"a", at(20, 23, 58), 0, 900}, reading{"a", at(20, 23, 59), 0, 910},
		reading{"a", at(21, 0, 0), 0, 911}, // the plug's clock is a little slow
		reading{"a", at(21, 0, 1), 0, 1},
		reading{"a", at(21, 9, 0), 0, 100},
		// Closed until the next evening, by when the total is higher.
		reading{"a", at(22, 18, 0), 0, 300},
		// Closed for part of a day.
		reading{"a", at(22, 21, 0), 0, 450},
	)
	want(t, "energy", d.Energy, map[time.Time]float64{
		at(20, 0, 0): 0.910, at(21, 0, 0): 0.101, at(22, 0, 0): 0.450})
}

func TestEnergyUsesReadingBeforeRange(t *testing.T) {
	d := load(t, "a", LastHour, at(24, 16, 0),
		reading{"a", at(24, 14, 59), 0, 500}, reading{"a", at(24, 15, 30), 0, 520})
	want(t, "energy", d.Energy, map[time.Time]float64{at(24, 15, 30): 0.020})
}
