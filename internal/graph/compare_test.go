package graph

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestSpanBefore(t *testing.T) {
	d := func(y int, m time.Month, d, hour, minute int) time.Time {
		return time.Date(y, m, d, hour, minute, 0, 0, zone)
	}
	for _, tt := range []struct {
		name     string
		p        Period
		a        Against
		now      time.Time
		from, to time.Time
	}{
		{"today", Today, PeriodBefore, d(2026, 12, 25, 16, 20), d(2026, 12, 24, 0, 0), d(2026, 12, 24, 16, 20)},
		{"yesterday", Yesterday, PeriodBefore, d(2027, 1, 1, 9, 0), d(2026, 12, 30, 0, 0), d(2026, 12, 31, 0, 0)},
		{"this month", ThisMonth, PeriodBefore, d(2027, 1, 5, 9, 0), d(2026, 12, 1, 0, 0), d(2026, 12, 5, 9, 0)},
		{"31 March", ThisMonth, PeriodBefore, d(2027, 3, 31, 9, 0), d(2027, 2, 1, 0, 0), d(2027, 3, 1, 0, 0)},
		{"29 March in a leap year", ThisMonth, PeriodBefore, d(2028, 3, 29, 9, 0), d(2028, 2, 1, 0, 0), d(2028, 2, 29, 9, 0)},
		{"last month", PreviousMonth, PeriodBefore, d(2027, 3, 31, 9, 0), d(2027, 1, 1, 0, 0), d(2027, 2, 1, 0, 0)},
		{"today, a year ago", Today, YearBefore, d(2028, 12, 25, 9, 0), d(2027, 12, 25, 0, 0), d(2027, 12, 25, 9, 0)},
		{"29 February", Today, YearBefore, d(2028, 2, 29, 9, 0), d(2027, 2, 28, 0, 0), d(2027, 2, 28, 9, 0)},
		{"yesterday was 29 February", Yesterday, YearBefore, d(2028, 3, 1, 9, 0), d(2027, 2, 28, 0, 0), d(2027, 3, 1, 0, 0)},
		{"month until 29 February", ThisMonth, YearBefore, d(2028, 2, 29, 9, 0), d(2027, 2, 1, 0, 0), d(2027, 3, 1, 0, 0)},
		{"last month, a year ago", PreviousMonth, YearBefore, d(2027, 1, 5, 9, 0), d(2025, 12, 1, 0, 0), d(2026, 1, 1, 0, 0)},
	} {
		if from, to := tt.p.SpanBefore(tt.a, tt.now); !from.Equal(tt.from) || !to.Equal(tt.to) {
			t.Errorf("%s: %v to %v, want %v to %v", tt.name, from, to, tt.from, tt.to)
		}
	}
}

// record saves a reading every step minutes from one time to another. The plug
// uses wh(t) in the hour of t, evenly.
func record(t *testing.T, s *store.Store, mac string, from, to time.Time, step int, wh func(time.Time) int) {
	t.Helper()
	total := 0.0
	for at := from; at.Before(to); at = at.Add(time.Minute) {
		if at.Hour() == 0 && at.Minute() == 0 {
			total = 0
		}
		total += float64(wh(at)) / 60
		if at.Minute()%step != 0 && at.Minute() != 59 {
			continue
		}
		m := store.Minute{Start: at, Samples: 1, PowerAvgMilliwatts: wh(at) * 1000, TodayWh: new(int(math.Round(total)))}
		if err := s.Save(t.Context(), store.Device{MAC: mac, Name: mac}, m); err != nil {
			t.Fatal(err)
		}
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestCostsBefore(t *testing.T) {
	s := openStore(t)
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, zone)
	now := at(5, 12, 0)
	record(t, s, "old", from, now, 10, func(t time.Time) int {
		if t.Month() == time.December {
			return 120
		}
		return 60
	})
	record(t, s, "new", at(2, 0, 0), now, 10, func(time.Time) int { return 60 })
	record(t, s, "late", at(-7, 0, 0), now, 10, func(time.Time) int { return 60 }) // 23 November
	l := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 100_000}}}}}
	if err := s.SavePrices(t.Context(), l, ""); err != nil {
		t.Fatal(err)
	}
	find := func(c Costs, mac string) PlugCost {
		for _, p := range c.Plugs {
			if p.Device.MAC == mac {
				return p
			}
		}
		t.Fatalf("no %s", mac)
		return PlugCost{}
	}
	check := func(name string, c Costs, mac string, kWh float64, complete bool) {
		t.Helper()
		p := find(c, mac)
		if math.Abs(p.KWh-kWh) > 0.021 || math.Abs(p.Cost-p.KWh/10) > 1e-9 || c.Complete(p) != complete {
			t.Errorf("%s: %s used %.3f kWh for $%.3f, complete %t; want %.3f, %t", name, mac, p.KWh, p.Cost, c.Complete(p), kWh, complete)
		}
	}
	load := func(p Period) (Costs, Costs) {
		t.Helper()
		a, err := LoadCosts(t.Context(), s, p, now)
		if err != nil {
			t.Fatal(err)
		}
		b, err := LoadCostsBefore(t.Context(), s, p, PeriodBefore, now)
		if err != nil {
			t.Fatal(err)
		}
		return a, b
	}
	cur, before := load(ThisMonth) // 4.5 days
	check("this month", cur, "old", 4.5*24*0.12, true)
	check("before", before, "old", 4.5*24*0.06, true)
	check("this month", cur, "new", 3.5*24*0.06, false)
	if p := find(before, "new"); p.Known != 0 || p.KWh != 0 {
		t.Errorf("the new plug has %+v", p)
	}
	cur, before = load(PreviousMonth)
	check("last month", cur, "old", 30*24*0.06, true)
	check("before that", before, "old", 31*24*0.06, true)
	check("last month", cur, "late", 8*24*0.06, false)
	if known := find(cur, "late").Known; known != 8*24*time.Hour {
		t.Errorf("knows %v of late, want 8 days", known)
	}

	// It is what the tab showed at that time.
	then, err := LoadCosts(t.Context(), s, ThisMonth, now.AddDate(0, -1, 0))
	if err != nil {
		t.Fatal(err)
	}
	_, before = load(ThisMonth)
	if then.KWh != before.KWh || then.Cost != before.Cost {
		t.Errorf("%v kWh for $%v then, now %v for $%v", then.KWh, then.Cost, before.KWh, before.Cost)
	}
}

// A night without recording loses what was used before midnight.
func TestKnownWithoutNights(t *testing.T) {
	s := openStore(t)
	for d := 20; d < 24; d++ {
		record(t, s, "a", at(d, 8, 0), at(d, 20, 0), 1, func(time.Time) int { return 60 })
	}
	c, err := LoadCosts(t.Context(), s, Yesterday, at(24, 12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Plugs[0].Known; got != 20*time.Hour {
		t.Errorf("knows %v, want 20h", got)
	}
}

func sumOf(points []Point) (sum float64) {
	for _, p := range points {
		sum += p.Value
	}
	return sum
}

func TestLoadBefore(t *testing.T) {
	s := openStore(t)
	now := at(24, 16, 20)
	// The power says which day and hour it is.
	power := func(t time.Time) int { return t.Day()*30 + t.Hour() }
	record(t, s, "a", at(-6, 0, 0), now.Add(time.Minute), 1, power)
	for name, v := range map[string]View{
		"hour": {Range: LastHour}, "day": {Range: LastDay}, "week": {Range: LastWeek},
		"today": {Range: WholeToday}, "yesterday": {Range: WholeYesterday},
		"zoomed":            View{}.Zoom(at(22, 10, 0), at(22, 14, 0)),
		"today, unfinished": {From: at(24, 0, 0), To: at(25, 0, 0)},
	} {
		d, err := Load(t.Context(), s, v, now)
		if err != nil {
			t.Fatal(err)
		}
		b, err := LoadBefore(t.Context(), s, v, WeekBack, now)
		if err != nil {
			t.Fatal(err)
		}
		cur, was := d.Plugs[0], b.Plugs[0]
		if len(cur.Power) != len(was.Power) || len(cur.Energy) != len(was.Energy) || !was.Complete || !cur.Complete {
			t.Fatalf("%s: %d and %d points, %d and %d bars", name, len(cur.Power), len(was.Power), len(cur.Energy), len(was.Energy))
		}
		for i, p := range cur.Power {
			w := was.Power[i]
			if !w.Start.Equal(p.Start.AddDate(0, 0, -7)) || w.OK != p.OK || p.OK && math.Abs(p.Value-w.Value-7*30) > 1 {
				t.Errorf("%s: %v W at %v, but %v W at %v", name, p.Value, p.Start, w.Value, w.Start)
			}
		}
		for i, p := range cur.Energy {
			if w := was.Energy[i]; !w.Start.Equal(p.Start.AddDate(0, 0, -7)) || w.OK != p.OK {
				t.Errorf("%s: bars at %v (%t) and %v (%t)", name, p.Start, p.OK, w.Start, w.OK)
			}
		}
		// The same as that time on its own.
		if v.Live() {
			continue
		}
		alone, err := Load(t.Context(), s, View{From: v.From.AddDate(0, 0, -7), To: v.To.AddDate(0, 0, -7)}, now.AddDate(0, 0, -7))
		if err != nil {
			t.Fatal(err)
		}
		if a, w := sumOf(alone.Plugs[0].Energy), sumOf(was.Energy); math.Abs(a-w) > 1e-9 || w == 0 {
			t.Errorf("%s: %v kWh, on its own %v", name, w, a)
		}
	}
}

func TestLoadBeforeAcrossDaylightSaving(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		zone  string
		month time.Month // when the clock changes
		day   int
	}{
		{"Australia/Sydney", time.April, 5}, {"Australia/Sydney", time.October, 4},
		{"America/New_York", time.March, 8}, {"America/New_York", time.November, 1},
	} {
		name := tt.zone
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skip(err)
		}
		s := openStore(t)
		first := time.Date(2026, tt.month, tt.day-8, 0, 0, 0, 0, loc)
		now := first.AddDate(0, 0, 17)
		record(t, s, "a", first, now, 5, func(t time.Time) int { return 60 * (1 + t.Hour()) })
		for from := first.AddDate(0, 0, 7); from.Before(now); from = from.AddDate(0, 0, 1) {
			for _, days := range []int{1, 7} {
				v := View{From: from, To: from.AddDate(0, 0, days)}
				if v.To.After(now) {
					continue
				}
				b, err := LoadBefore(t.Context(), s, v, WeekBack, now)
				if err != nil {
					t.Fatal(err)
				}
				was := b.Plugs[0]
				missing := 0
				cur, _, _ := v.layout(now)
				for i, p := range was.Power {
					if !p.OK {
						missing++
						continue
					}
					// Apart from the point with the change, it is the same time of day.
					if h := cur[i].Start.Hour(); days == 1 && (p.Start.Hour() != h || math.Abs(p.Value-float64(60*(1+h))) > 60) {
						t.Errorf("%s: %v W at %v for %v", name, p.Value, p.Start, cur[i].Start)
					}
				}
				if limit := int(time.Hour / b.Step); missing > max(limit, 1) {
					t.Errorf("%s from %v: %d points missing", name, from, missing)
				}
				// Nothing is lost or counted twice.
				want := 0.0
				_, err = usage(t.Context(), s, "a", from.AddDate(0, 0, -7), v.To.AddDate(0, 0, -7), nil,
					func(_ time.Time, kWh, _ float64, _ Origin) { want += kWh })
				if got := sumOf(was.Energy); err != nil || math.Abs(got-want) > 1e-6 {
					t.Errorf("%s from %v: %v kWh, want %v (error %v)", name, from, got, want, err)
				}
			}
		}
	}
}

func TestHasYear(t *testing.T) {
	now := at(25, 12, 0)
	if HasYear(time.Time{}, now) || HasYear(now.AddDate(0, -11, 0), now) || !HasYear(now.AddDate(-1, 0, -1), now) {
		t.Error("wrong")
	}
}
