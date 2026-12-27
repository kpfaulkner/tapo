package graph

import (
	"math"
	"path/filepath"
	"slices"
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

// load returns the data and the series of one plug, or combined if mac is empty.
func load(t *testing.T, mac string, r Range, now time.Time, readings ...reading) (Data, Series) {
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
	d, err := Load(t.Context(), s, View{Range: r}, now)
	if err != nil {
		t.Fatal(err)
	}
	return d, pick(d, mac)
}

func pick(d Data, mac string) Series {
	if mac == "" {
		return Combine(d.Plugs)
	}
	return d.Plugs[slices.IndexFunc(d.Plugs, func(s Series) bool { return s.Device.MAC == mac })]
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
		LastHour:       {60, 12, at(24, 15, 48), at(24, 16, 47), at(24, 15, 50), at(24, 16, 45)},
		LastDay:        {288, 24, at(23, 16, 50), at(24, 16, 45), at(23, 17, 0), at(24, 16, 0)},
		WholeToday:     {288, 24, at(24, 0, 0), at(24, 23, 55), at(24, 0, 0), at(24, 23, 0)},
		WholeYesterday: {288, 24, at(23, 0, 0), at(23, 23, 55), at(23, 0, 0), at(23, 23, 0)},
		LastWeek:       {336, 7, at(17, 17, 0), at(24, 16, 30), at(18, 0, 0), at(24, 0, 0)},
		LastMonth:      {360, 30, at(-6, 18, 0), at(24, 16, 0), at(-5, 0, 0), at(24, 0, 0)},
	} {
		_, d := load(t, "", r, now, reading{"a", now, 0, 0})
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
	all, d := load(t, "", LastDay, at(24, 16, 0), readings...)
	want(t, "power", d.Power, map[time.Time]float64{at(24, 0, 0): 0, at(24, 0, 5): 1150, at(24, 0, 10): 60})
	want(t, "energy", d.Energy, map[time.Time]float64{at(24, 0, 0): 0.460})
	if len(all.Plugs) != 2 || all.Priced {
		t.Errorf("%d plugs, priced %t", len(all.Plugs), all.Priced)
	}
	want(t, "cost without prices", d.Cost, nil)

	_, d = load(t, "a", LastDay, at(24, 16, 0), readings...)
	want(t, "power of a", d.Power, map[time.Time]float64{at(24, 0, 0): 0, at(24, 0, 5): 150, at(24, 0, 10): 60})
	want(t, "energy of a", d.Energy, map[time.Time]float64{at(24, 0, 0): 0.060})
}

func TestEnergyAcrossDays(t *testing.T) {
	_, d := load(t, "a", LastWeek, at(24, 16, 0),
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
	_, d := load(t, "a", LastHour, at(24, 16, 0),
		reading{"a", at(24, 14, 20), 0, 500}, reading{"a", at(24, 15, 40), 0, 540})
	w := map[time.Time]float64{at(24, 15, 40): 0.0005}
	for minute := 5; minute < 40; minute += 5 {
		w[at(24, 15, minute)] = 0.0025
	}
	want(t, "energy", d.Energy, w)

	// The first ever reading, and one after a night without: from midnight.
	_, d = load(t, "a", LastDay, at(24, 5, 0), reading{"a", at(24, 2, 59), 0, 180})
	want(t, "first energy", d.Energy, map[time.Time]float64{at(24, 0, 0): 0.060, at(24, 1, 0): 0.060, at(24, 2, 0): 0.060})
	_, d = load(t, "a", LastDay, at(24, 5, 0), reading{"a", at(23, 6, 0), 0, 0}, reading{"a", at(24, 2, 59), 0, 180})
	got := d.Energy[len(d.Energy)-6:] // from midnight
	want(t, "energy after a night", got, map[time.Time]float64{at(24, 0, 0): 0.060, at(24, 1, 0): 0.060, at(24, 2, 0): 0.060})
}

func TestAveragePrices(t *testing.T) {
	// $0.10, then $0.30 from 07:00, and $0.50 from the 24th.
	table := price.Table{{Start: 0, Price: 100_000}, {Start: 420, Price: 300_000}}
	book := price.Book{{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: table}}},
		{StartsOn: "2026-12-24", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 500_000}}}}}}
	for _, tt := range []struct {
		r    Range
		now  time.Time
		want map[time.Time]float64
	}{
		{LastMonth, at(23, 9, 0), map[time.Time]float64{at(23, 4, 0): 0.1, at(23, 6, 0): 0.2, at(23, 8, 0): 0.3}},
		{LastMonth, at(24, 9, 0), map[time.Time]float64{at(23, 22, 0): 0.3, at(24, 0, 0): 0.5}},
		{LastMonth, at(23, 7, 20), map[time.Time]float64{at(23, 6, 0): (60*0.1 + 20*0.3) / 80}}, // only until now
		{LastDay, at(23, 7, 0), map[time.Time]float64{at(23, 6, 55): 0.1, at(23, 7, 0): 0.3}},   // a point that just started
		{LastHour, at(23, 7, 30), map[time.Time]float64{at(23, 6, 59): 0.1, at(23, 7, 0): 0.3}},
	} {
		points, _, _ := View{Range: tt.r}.layout(tt.now)
		got := averagePrices(book, points, ranges[tt.r].step, tt.now)
		if len(got) != len(points) {
			t.Fatalf("%d prices for %d points", len(got), len(points))
		}
		for start, want := range tt.want {
			i := slices.IndexFunc(points, func(p Point) bool { return p.Start.Equal(start) })
			if i < 0 || math.Abs(got[i]-want) > 1e-9 {
				t.Errorf("range %d at %v: point %d, prices %v; want %v", tt.r, start, i, got, want)
			}
		}
	}
	if got := averagePrices(nil, nil, day, at(24, 0, 0)); got != nil {
		t.Errorf("without prices: %v", got)
	}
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
	// $0.10, then $0.20 from 12:00. At weekends $0.50. From the 21st, which is a new
	// season, $1.
	for _, l := range []price.List{
		{StartsOn: "2026-12-19", Seasons: []price.Season{{StartsOn: "01-01",
			Weekday: price.Table{{Start: 0, Price: 100_000}, {Start: 720, Price: 200_000}},
			Weekend: price.Table{{Start: 0, Price: 500_000}}}}},
		{StartsOn: "2026-12-20", Seasons: []price.Season{
			{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 500_000}}},
			{StartsOn: "12-21", Weekday: price.Table{{Start: 0, Price: 1_000_000}}}}},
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

	// The line of a point covers 2 hours of the last month. It keeps the total when
	// nothing was used, and has none before the first readings.
	month, err := Load(t.Context(), s, View{Range: LastMonth}, at(24, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	soFar := map[time.Time]float64{}
	for _, p := range month.Plugs[0].Power {
		var cost float64
		switch since := p.Start.Add(2 * time.Hour); {
		case !since.After(at(18, 0, 0)):
			continue
		case !since.After(at(18, 12, 0)):
			cost = since.Sub(at(18, 0, 0)).Hours() * 0.06 * 0.1
		case !since.After(at(19, 0, 0)):
			cost = 0.072 + since.Sub(at(18, 12, 0)).Hours()*0.06*0.2
		case !since.After(at(21, 0, 0)):
			cost = friday + since.Sub(at(19, 0, 0)).Hours()*0.06*0.5
		default:
			cost = friday + 2*saturday + min(24, since.Sub(at(21, 0, 0)).Hours())*0.06
		}
		soFar[p.Start] = cost
	}
	want(t, "cost so far", pick(month, "a").CostSoFar, soFar)
	both := pick(month, "").CostSoFar
	if last := both[len(both)-1]; !last.OK || math.Abs(last.Value-(friday+2*saturday+monday+0.144)) > 1e-9 {
		t.Errorf("both plugs so far: %+v", last)
	}
	// It starts from zero at the first point, not at the first bar.
	partly, err := Load(t.Context(), s, View{Range: LastWeek}, at(28, 15, 10))
	if err != nil {
		t.Fatal(err)
	}
	line := pick(partly, "a")
	from := line.Power[0].Start // on the 21st
	left := at(22, 0, 0).Sub(from).Hours() * 0.06
	if last := line.CostSoFar[len(line.CostSoFar)-1]; from.Day() != 21 || math.Abs(last.Value-left) > 1e-9 {
		t.Errorf("from %v: got %v, want %v", from, last.Value, left)
	}
	if line.Energy[0].OK {
		t.Error("the first bar has energy from before it")
	}

	// The bars add up to the same.
	data, err := Load(t.Context(), s, View{Range: LastWeek}, at(24, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	want(t, "cost", pick(data, "a").Cost, map[time.Time]float64{at(18, 0, 0): friday, at(19, 0, 0): saturday, at(20, 0, 0): saturday, at(21, 0, 0): monday})
}

func wantPeaks(t *testing.T, name string, got []Point, peaksAt map[time.Time]float64) {
	t.Helper()
	peaks := slices.Clone(got)
	for i := range peaks {
		peaks[i].Value = peaks[i].Peak
	}
	want(t, "peak of "+name, peaks, peaksAt)
}

func TestPeaks(t *testing.T) {
	// The washing machine heats for a part of the half hour, and the garage before it.
	var readings []reading
	for i := range 30 {
		a, b := 100, 10
		if i >= 20 {
			a = 2200
		} else if i < 10 {
			b = 1500
		}
		readings = append(readings, reading{"a", at(24, 10, 30+i), a, 0}, reading{"b", at(24, 10, 30+i), b, 0})
	}
	d, a := load(t, "a", LastWeek, at(24, 16, 0), readings...)
	point := at(24, 10, 30)
	want(t, "average", a.Power, map[time.Time]float64{point: 800})
	wantPeaks(t, "a", a.Power, map[time.Time]float64{point: 2200})
	wantPeaks(t, "b", pick(d, "b").Power, map[time.Time]float64{point: 1500})
	// Not 3700, as they were at different times.
	wantPeaks(t, "combined", d.Combined().Power, map[time.Time]float64{point: 2210})
	// Unknown without the readings.
	wantPeaks(t, "added up", Combine(d.Plugs).Power, map[time.Time]float64{point: 0})
	// It is the same in a shorter range.
	_, a = load(t, "a", LastDay, at(24, 16, 0), readings...)
	if p := a.Power[slices.IndexFunc(a.Power, func(p Point) bool { return p.Start.Equal(at(24, 10, 50)) })]; p.Value != 2200 || p.Peak != 2200 {
		t.Errorf("in 24 hours: %+v", p)
	}
}

func TestPeaksOfTheRest(t *testing.T) {
	var readings []reading
	for i := range Separate + 2 {
		mac := string(rune('a' + i))
		// Each has its peak in a minute of its own.
		for m := range Separate + 2 {
			watts := 10
			if m == i {
				watts = 1000 + i
			}
			readings = append(readings, reading{mac, at(24, 10, 30+m), watts, 0})
		}
	}
	d, _ := load(t, "a", LastWeek, at(24, 16, 0), readings...)
	point := at(24, 10, 30)
	wantPeaks(t, "rest", d.Rest().Power, map[time.Time]float64{point: 1000 + Separate + 1 + 10})
	wantPeaks(t, "combined", d.Combined().Power, map[time.Time]float64{point: 1000 + Separate + 1 + 10*(Separate+1)})
}

func TestPeaksInGapsAndBefore(t *testing.T) {
	s := openStore(t)
	for _, mac := range []string{"a", "b"} {
		for _, m := range []time.Time{at(23, 9, 59), at(23, 12, 0)} {
			if err := s.Save(t.Context(), store.Device{MAC: mac}, store.Minute{Start: m, Samples: 1, PowerAvgMilliwatts: 5000, TodayWh: new(1)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	gap := func(mac string, watts ...int) {
		var power []store.PowerAt
		for i, w := range watts {
			power = append(power, store.PowerAt{At: at(23, 10, 5*i), Watts: w, OK: true})
		}
		if err := s.SaveGapPower(t.Context(), mac, power); err != nil {
			t.Fatal(err)
		}
	}
	gap("a", 100, 900, 100)
	gap("b", 700, 20, 20)
	v := View{Range: LastWeek}
	check := func(name string, d Data, day int) {
		t.Helper()
		first, last := at(day, 9, 30), at(day, 12, 0)
		point := at(day, 10, 0)
		wantPeaks(t, name+" a", pick(d, "a").Power, map[time.Time]float64{first: 5, point: 900, last: 5})
		wantPeaks(t, name+" b", pick(d, "b").Power, map[time.Time]float64{first: 5, point: 700, last: 5})
		wantPeaks(t, name+" combined", d.Combined().Power, map[time.Time]float64{first: 10, point: 920, last: 10})
	}
	d, err := Load(t.Context(), s, v, at(24, 16, 0))
	if err != nil {
		t.Fatal(err)
	}
	check("now", d, 23)
	if d, err = LoadBefore(t.Context(), s, v, WeekBack, at(31, 16, 0)); err != nil {
		t.Fatal(err)
	}
	check("a week before", d, 23)
}
