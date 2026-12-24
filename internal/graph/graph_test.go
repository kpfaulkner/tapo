package graph

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/price"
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
		{"a", at(24, 0, 0), 0, 0}, {"b", at(24, 0, 0), 0, 0},
		// Within one 5 minute point, a has two readings and b only one.
		{"a", at(24, 0, 5), 100, 50}, {"a", at(24, 0, 6), 200, 53}, {"b", at(24, 0, 7), 1000, 400},
		{"a", at(24, 0, 10), 60, 60},
	}
	d := load(t, "", LastDay, at(24, 16, 0), readings...)
	want(t, "power", d.Power, map[time.Time]float64{at(24, 0, 0): 0, at(24, 0, 5): 1150, at(24, 0, 10): 60})
	want(t, "energy", d.Energy, map[time.Time]float64{at(24, 0, 0): 0.460})
	if len(d.Devices) != 2 || d.Priced {
		t.Errorf("devices %v, priced %t", d.Devices, d.Priced)
	}
	want(t, "cost without prices", d.Cost, nil)

	d = load(t, "a", LastDay, at(24, 16, 0), readings...)
	want(t, "power of a", d.Power, map[time.Time]float64{at(24, 0, 0): 0, at(24, 0, 5): 150, at(24, 0, 10): 60})
	want(t, "energy of a", d.Energy, map[time.Time]float64{at(24, 0, 0): 0.060})
}

func TestEnergyAcrossDays(t *testing.T) {
	d := load(t, "a", LastWeek, at(24, 16, 0),
		reading{"a", at(20, 23, 58), 0, 900}, reading{"a", at(20, 23, 59), 0, 910},
		reading{"a", at(21, 0, 0), 0, 911}, // the plug's clock is a little slow
		reading{"a", at(21, 0, 1), 0, 1},
		reading{"a", at(21, 9, 0), 0, 100},
		// Not recording until the next evening, by when the total is higher.
		reading{"a", at(22, 18, 0), 0, 300},
		reading{"a", at(22, 21, 0), 0, 450},
	)
	want(t, "energy", d.Energy, map[time.Time]float64{
		at(20, 0, 0): 0.910, at(21, 0, 0): 0.101, at(22, 0, 0): 0.450})
}

func TestEnergyIsSpreadOverGaps(t *testing.T) {
	// 40 Wh from 14:20 to 15:40, of which the last hour starts at 15:05.
	d := load(t, "a", LastHour, at(24, 16, 0),
		reading{"a", at(24, 14, 20), 0, 500}, reading{"a", at(24, 15, 40), 0, 540})
	w := map[time.Time]float64{at(24, 15, 40): 0.0005}
	for minute := 5; minute < 40; minute += 5 {
		w[at(24, 15, minute)] = 0.0025
	}
	want(t, "energy", d.Energy, w)

	// The first ever reading, and one after a night without: from midnight.
	d = load(t, "a", LastDay, at(24, 5, 0), reading{"a", at(24, 2, 59), 0, 180})
	want(t, "first energy", d.Energy, map[time.Time]float64{at(24, 0, 0): 0.060, at(24, 1, 0): 0.060, at(24, 2, 0): 0.060})
	d = load(t, "a", LastDay, at(24, 5, 0), reading{"a", at(23, 6, 0), 0, 0}, reading{"a", at(24, 2, 59), 0, 180})
	got := d.Energy[len(d.Energy)-6:] // from midnight
	want(t, "energy after a night", got, map[time.Time]float64{at(24, 0, 0): 0.060, at(24, 1, 0): 0.060, at(24, 2, 0): 0.060})
}

func TestCosts(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	// 60 Wh an hour from midnight to 23:59 on Friday to Monday, the 18th to the 21st.
	save := func(mac string, at time.Time, today, month int) {
		t.Helper()
		m := store.Minute{Start: at, Samples: 1, TodayWh: new(today), MonthWh: new(month)}
		if err := s.Save(t.Context(), store.Device{MAC: mac, Name: mac}, m); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		save("a", at(18+i, 23, 59), 1440, 5000)
	}
	save("b", at(21, 23, 59), 144, 144)
	// $0.10, then $0.20 from 12:00. At weekends $0.50. From the 21st $1.
	for _, l := range []price.List{
		{StartsOn: "2026-12-19", Weekday: price.Table{{Start: 0, Price: 100_000}, {Start: 720, Price: 200_000}},
			Weekend: price.Table{{Start: 0, Price: 500_000}}},
		{StartsOn: "2026-12-21", Weekday: price.Table{{Start: 0, Price: 1_000_000}}},
	} {
		if err := s.SavePrices(t.Context(), l, ""); err != nil {
			t.Fatal(err)
		}
	}
	friday, saturday, monday := 0.72*0.1+0.72*0.2, 1.44*0.5, 1.44
	for _, tt := range []struct {
		name                string
		p                   Period
		now                 time.Time
		aCost, bCost        float64
		aKWh, bKWh, counted float64
	}{
		{"Friday", Yesterday, at(19, 8, 0), friday, 0, 1.44, 0, 0},
		{"Saturday", Yesterday, at(20, 8, 0), saturday, 0, 1.44, 0, 0},
		{"Monday", Today, at(22, 0, 0).Add(-time.Second), monday, 0.144, 1.44, 0.144, 0},
		{"December", ThisMonth, at(24, 8, 0), friday + 2*saturday + monday, 0.144, 5.76, 0.144, 5.144},
		{"December, later", PreviousMonth, at(40, 8, 0), friday + 2*saturday + monday, 0.144, 5.76, 0.144, 5.144},
	} {
		c, err := LoadCosts(t.Context(), s, tt.p, tt.now)
		if err != nil {
			t.Fatal(err)
		}
		near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
		if !c.Priced || len(c.Plugs) != 2 || c.Plugs[0].Device.MAC != "a" ||
			!near(c.Plugs[0].Cost, tt.aCost) || !near(c.Plugs[1].Cost, tt.bCost) ||
			!near(c.Plugs[0].KWh, tt.aKWh) || !near(c.Plugs[1].KWh, tt.bKWh) ||
			!near(c.Cost, tt.aCost+tt.bCost) || !near(c.KWh, tt.aKWh+tt.bKWh) || !near(c.Counted, tt.counted) {
			t.Errorf("%s: got %+v, want %+v", tt.name, c, tt)
		}
	}

	// The bars add up to the same.
	d, err := Load(t.Context(), s, "a", LastWeek, at(24, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	want(t, "cost", d.Cost, map[time.Time]float64{at(18, 0, 0): friday, at(19, 0, 0): saturday, at(20, 0, 0): saturday, at(21, 0, 0): monday})
}
