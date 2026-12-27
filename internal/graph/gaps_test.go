package graph

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

// The night in which this was found to be needed, with the real numbers of a plug.
func TestGapAcrossMidnight(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	save := func(at time.Time, wh int) {
		t.Helper()
		if err := s.Save(t.Context(), store.Device{MAC: "a"}, store.Minute{Start: at, Samples: 1, TodayWh: new(wh)}); err != nil {
			t.Fatal(err)
		}
	}
	save(at(25, 22, 40), 8970)
	save(at(25, 22, 46), 8980)
	save(at(26, 6, 59), 4174)
	costs := func() Costs {
		t.Helper()
		c, err := loadCosts(t.Context(), s, at(25, 22, 41), at(26, 7, 0), false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	near := func(name string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-6 {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	c := costs()
	near("without history", c.KWh, 4.184)
	near("estimated without history", c.Estimated, 4.174)

	missing, err := MissingHours(t.Context(), s, "a", at(20, 0, 0), at(26, 7, 5))
	if err != nil || len(missing) != 9 || missing[0] != (GapHour{at(25, 22, 0), 13, 10}) || missing[8].Minutes != 60 {
		t.Fatalf("missing %+v, error %v", missing, err)
	}
	// All but the last hour, as when that is not over yet.
	var hours []store.Hour
	for i, m := range missing[:8] {
		hours = append(hours, store.Hour{Start: m.Start, Wh: 100 * i, GapWh: 100*i + 50, GapMinutes: m.Minutes})
	}
	if err := s.SaveHours(t.Context(), "a", hours); err != nil {
		t.Fatal(err)
	}
	c = costs()
	// Before midnight 50 and 150 Wh. After it the total stays the plug's own.
	near("with history", c.KWh, 4.384)
	near("caught up", c.CaughtUp, 0.050+0.150+0.250+0.350+0.450+0.550+0.650+0.750)
	near("estimated", c.Estimated, 4.174-3)
	if c.Plugs[0].Known != 8*time.Hour+19*time.Minute {
		t.Errorf("known for %v", c.Plugs[0].Known)
	}
	if missing, err = MissingHours(t.Context(), s, "a", at(20, 0, 0), at(26, 7, 5)); err != nil || len(missing) != 1 {
		t.Errorf("still missing %+v, error %v", missing, err)
	}

	// A view that starts in the gap must agree with one that starts before it.
	sum := 0.0
	for _, from := range []time.Time{at(26, 0, 0), at(26, 3, 20), at(26, 5, 0)} {
		to := map[time.Time]time.Time{at(26, 0, 0): at(26, 3, 20), at(26, 3, 20): at(26, 5, 0), at(26, 5, 0): at(26, 7, 0)}[from]
		part, err := loadCosts(t.Context(), s, from, to, false)
		if err != nil {
			t.Fatal(err)
		}
		sum += part.KWh
	}
	near("in parts", sum, 4.174)
}

// History that says nothing was used, though the count went up, is of no use.
func TestGapWithEmptyHistory(t *testing.T) {
	hours := plugHours{}
	for h := range 24 {
		hours[at(24, h, 0).Unix()] = store.Hour{Start: at(24, h, 0), GapMinutes: 60}
	}
	sum := 0.0
	use(&store.Total{Minute: at(24, 1, 59), TodayWh: 10}, store.Total{Minute: at(24, 5, 59), TodayWh: 250}, zone, hours,
		func(_ time.Time, wh float64, o Origin) {
			sum += wh
			if o != Estimated || math.Abs(wh-1) > 1e-9 {
				t.Fatalf("got %v Wh, origin %d", wh, o)
			}
		}, func(_, _ time.Time) {})
	if math.Abs(sum-240) > 1e-6 {
		t.Errorf("got %v Wh", sum)
	}
}

// The hours are rounded, so they are made to add up to the plug's count.
func TestGapAddsUpToTheCount(t *testing.T) {
	hours := plugHours{}
	for h, wh := range map[int]int{2: 10, 3: 30} {
		hours[at(24, h, 0).Unix()] = store.Hour{Start: at(24, h, 0), Wh: wh, GapWh: wh, GapMinutes: 60}
	}
	for _, total := range []float64{44, 36} {
		var got [2]float64
		use(&store.Total{Minute: at(24, 1, 59)}, store.Total{Minute: at(24, 3, 59), TodayWh: int(total)}, zone, hours,
			func(at time.Time, wh float64, _ Origin) { got[at.Hour()-2] += wh }, func(_, _ time.Time) {})
		if math.Abs(got[0]-total/4) > 1e-9 || math.Abs(got[1]-total*3/4) > 1e-9 {
			t.Errorf("%v Wh is divided as %v", total, got)
		}
	}
}

func TestPowerInGaps(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, m := range []time.Time{at(24, 9, 59), at(24, 10, 1), at(24, 10, 21), at(24, 10, 22)} {
		if err := s.Save(t.Context(), store.Device{MAC: "a"}, store.Minute{Start: m, Samples: 1, PowerAvgMilliwatts: 5000, TodayWh: new(1)}); err != nil {
			t.Fatal(err)
		}
	}
	missing, err := MissingPower(t.Context(), s, "a", at(20, 0, 0), at(24, 11, 0))
	if err != nil || len(missing) != 4 || !missing[0].Equal(at(24, 10, 5)) || !missing[3].Equal(at(24, 10, 20)) {
		t.Fatalf("missing %v, error %v", missing, err)
	}
	if err := s.SaveGapPower(t.Context(), "a", []store.PowerAt{{At: at(24, 10, 5), Watts: 100, OK: true},
		{At: at(24, 10, 10), Watts: 200, OK: true}, {At: at(24, 10, 15)}, {At: at(24, 10, 20), Watts: 400, OK: true}}); err != nil {
		t.Fatal(err)
	}
	if missing, err = MissingPower(t.Context(), s, "a", at(20, 0, 0), at(24, 11, 0)); err != nil || len(missing) != 0 {
		t.Errorf("still missing %v, error %v", missing, err)
	}
	load := func(from time.Time, step time.Duration, n int) []Point {
		t.Helper()
		points := make([]Point, n)
		for i := range points {
			points[i].Start = from.Add(time.Duration(i) * step)
		}
		if err := loadPower(t.Context(), s, "a", step, points[n-1].Start.Add(step), points); err != nil {
			t.Fatal(err)
		}
		return points
	}
	check := func(name string, got []Point, want ...float64) { // negative is from the plug, 0 is none
		t.Helper()
		for i, p := range got {
			if p.Value != math.Abs(want[i]) || p.OK != (want[i] != 0) || p.FromPlug != (want[i] < 0) {
				t.Errorf("%s, point %d: %+v, want %v", name, i, p, want[i])
			}
		}
	}
	check("5 minutes", load(at(24, 10, 0), 5*time.Minute, 6), 5, -100, -200, 0, 5, 0)
	check("a minute, from halfway", load(at(24, 10, 8), time.Minute, 15), -100, -100, -200, -200, -200, -200, -200, 0, 0, 0, 0, 0, -400, 5, 5)
	check("10 minutes", load(at(24, 10, 10), 10*time.Minute, 1), -200)
	check("20 minutes, of which one is unknown", load(at(24, 10, 5), 15*time.Minute, 1), -150)
	check("half an hour", load(at(24, 10, 0), 30*time.Minute, 1), 5)
	sum := Combine([]Series{{Power: []Point{{Value: 1, OK: true}}}, {Power: []Point{{Value: 2, OK: true, FromPlug: true}}}})
	check("combined", sum.Power, -3)
}
