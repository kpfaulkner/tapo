package graph

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

func wantView(t *testing.T, name string, v View, from, to time.Time) {
	t.Helper()
	if !v.From.Equal(from) || !v.To.Equal(to) {
		t.Errorf("%s: %v to %v, want %v to %v", name, v.From, v.To, from, to)
	}
}

func TestZoom(t *testing.T) {
	for _, tt := range []struct {
		name               string
		from, to           time.Time
		wantFrom, wantTo   time.Time
		wantStep, wantBars time.Duration
	}{
		{"5 minute bars", at(24, 9, 13), at(24, 10, 47), at(24, 9, 10), at(24, 10, 50), time.Minute, 5 * time.Minute},
		{"too short", at(24, 9, 12), at(24, 9, 13), at(24, 9, 5), at(24, 9, 20), time.Minute, 5 * time.Minute},
		{"widened into longer bars", at(24, 9, 1), at(24, 11, 1), at(24, 9, 0), at(24, 11, 15), 3 * time.Minute, 15 * time.Minute},
		{"a day", at(23, 0, 0), at(24, 0, 0), at(23, 0, 0), at(24, 0, 0), 5 * time.Minute, time.Hour},
		{"2 days", at(22, 1, 0), at(23, 23, 0), at(22, 0, 0), at(24, 0, 0), 15 * time.Minute, 3 * time.Hour},
		{"4 days", at(20, 0, 0), at(24, 0, 0), at(20, 0, 0), at(24, 0, 0), 15 * time.Minute, 3 * time.Hour},
		{"2 weeks", at(10, 5, 0), at(23, 5, 0), at(10, 0, 0), at(24, 0, 0), time.Hour, day},
		{"3 weeks", at(3, 5, 0), at(23, 5, 0), at(3, 0, 0), at(24, 0, 0), 2 * time.Hour, day},
		{"days", at(17, 14, 0), at(23, 4, 0), at(17, 0, 0), at(24, 0, 0), 30 * time.Minute, day},
	} {
		v := View{Range: LastMonth}.Zoom(tt.from, tt.to)
		wantView(t, tt.name, v, tt.wantFrom, tt.wantTo)
		if d := v.detail(); d.step != tt.wantStep || d.barStep != tt.wantBars {
			t.Errorf("%s: %+v", tt.name, d)
		}
		points, bars, _ := v.layout(at(28, 0, 0))
		if len(points) > 450 || !Next(points[len(points)-1].Start, tt.wantStep).Equal(v.To) || !Next(bars[len(bars)-1].Start, tt.wantBars).Equal(v.To) {
			t.Errorf("%s: %d points and %d bars don't end together", tt.name, len(points), len(bars))
		}
	}
}

func TestEarlierAndLater(t *testing.T) {
	now := at(24, 16, 47)
	week := View{Range: LastWeek}
	if week.HasLater(now) || !week.HasEarlier(at(17, 23, 59), now) || week.HasEarlier(at(18, 0, 0), now) || week.HasEarlier(time.Time{}, now) {
		t.Error("wrong limits for the last 7 days")
	}
	v := week.Earlier(now)
	wantView(t, "7 days before", v, at(11, 0, 0), at(18, 0, 0))
	wantView(t, "14 days before", v.Earlier(now), at(4, 0, 0), at(11, 0, 0))
	if back := v.Earlier(now).Later(now); back != v {
		t.Errorf("there and back: %+v", back)
	}
	if !v.HasLater(now) || v.Later(now) != week {
		t.Errorf("not live again: %+v", v.Later(now))
	}
	// The same detail as the range it came from.
	for r := range ranges {
		live := View{Range: Range(r)}
		if a, b := live.detail(), live.Earlier(now).detail(); a != b {
			t.Errorf("%s: detail %+v changed to %+v", ranges[r].name, a, b)
		}
	}

	z := week.Zoom(at(24, 12, 0), at(24, 15, 0))
	z = z.Later(now)
	wantView(t, "up to now", z, at(24, 14, 0), at(24, 17, 0)) // not 18:00
	wantView(t, "today", week.Zoom(at(23, 0, 0), at(24, 0, 0)).Later(now), at(24, 0, 0), at(25, 0, 0))
	if z.HasLater(now) || z.Live() {
		t.Errorf("%+v", z)
	}
}

func TestViewsAcrossDaylightSaving(t *testing.T) {
	adelaide, err := time.LoadLocation("Australia/Adelaide")
	if err != nil {
		t.Skip(err)
	}
	date := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 0, 0, 0, adelaide) }
	// It ends on 5 April, which has 25 hours, and starts on 4 October, with 23.
	for _, tt := range []struct {
		from, to time.Time
		hours    int
	}{
		{date(4, 5, 0), date(4, 6, 0), 25},
		{date(10, 4, 0), date(10, 5, 0), 23},
		{date(4, 1, 0), date(4, 8, 0), 169},
		{date(10, 2, 0), date(10, 9, 0), 167},
		{date(3, 20, 0), date(4, 19, 0), 721},
	} {
		v := View{Range: LastMonth}.Zoom(tt.from, tt.to)
		wantView(t, "zoom", v, tt.from, tt.to)
		if hours := v.To.Sub(v.From).Hours(); hours != float64(tt.hours) {
			t.Errorf("%v hours, want %d", hours, tt.hours)
		}
		e := v.Earlier(date(12, 1, 0))
		if !e.To.Equal(v.From) || e.From.Hour() != 0 {
			t.Errorf("earlier: %v to %v", e.From, e.To)
		}
		_, bars, _ := v.layout(date(12, 1, 0))
		if v.detail().barStep == day {
			for _, b := range bars {
				if b.Start.Hour() != 0 {
					t.Errorf("a day starts at %v", b.Start)
				}
			}
		}
	}
}

func TestLoadFixedTimes(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	// 60 W at $1, not recorded from 14:00 to 16:00.
	for minute := 0; minute < 24*60; minute++ {
		if minute > 14*60 && minute < 16*60 {
			continue
		}
		m := store.Minute{Start: at(23, 0, minute), Samples: 1, PowerAvgMilliwatts: 60_000, TodayWh: new(minute + 1)}
		if err := s.Save(t.Context(), store.Device{MAC: "a"}, m); err != nil {
			t.Fatal(err)
		}
	}
	flat := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Price: 1_000_000}}}}}
	if err := s.SavePrices(t.Context(), flat, ""); err != nil {
		t.Fatal(err)
	}
	now := at(24, 9, 0)
	total := func(from, to time.Time) float64 {
		t.Helper()
		d, err := Load(t.Context(), s, View{}.Zoom(from, to), now)
		if err != nil {
			t.Fatal(err)
		}
		if !d.First.Equal(at(23, 0, 0)) {
			t.Errorf("first reading %v", d.First)
		}
		p := d.Plugs[0]
		var kWh, cost float64
		for i := range p.Energy {
			kWh += p.Energy[i].Value
			cost += p.Cost[i].Value
		}
		last := p.CostSoFar[len(p.CostSoFar)-1]
		if math.Abs(cost-kWh) > 1e-9 || math.Abs(last.Value-cost) > 1e-9 {
			t.Errorf("%v kWh, bars cost %v, so far %v", kWh, cost, last.Value)
		}
		return kWh
	}
	for _, tt := range []struct {
		from, to time.Time
		want     float64
	}{
		{at(23, 9, 0), at(23, 10, 0), 0.060},
		{at(23, 13, 0), at(23, 15, 0), 0.120}, // ends during the gap
		{at(23, 15, 0), at(23, 17, 0), 0.120}, // starts during it
		{at(23, 0, 0), at(24, 0, 0), 1.440},
	} {
		if got := total(tt.from, tt.to); math.Abs(got-tt.want) > 1e-3 {
			t.Errorf("%v to %v: %v kWh, want %v", tt.from, tt.to, got, tt.want)
		}
	}
	costs, err := LoadCosts(t.Context(), s, Yesterday, now)
	if err != nil || math.Abs(costs.KWh-total(at(23, 0, 0), at(24, 0, 0))) > 1e-9 {
		t.Errorf("the Costs tab has %v kWh, error %v", costs.KWh, err)
	}
}

func TestTodayAndYesterday(t *testing.T) {
	now := at(24, 16, 47)
	today, yesterday := View{Range: WholeToday}, View{Range: WholeYesterday}
	if today.HasLater(now) || today.Later(now) != today || !today.ShowsNow() {
		t.Error("there is something after today")
	}
	if !yesterday.HasLater(now) || yesterday.ShowsNow() {
		t.Error("there is nothing after yesterday")
	}
	if yesterday.HasEarlier(at(23, 0, 0), now) || !yesterday.HasEarlier(at(22, 23, 59), now) {
		t.Error("wrong limit for yesterday")
	}

	v := today.Earlier(now)
	wantView(t, "before today", v, at(23, 0, 0), at(24, 0, 0))
	wantView(t, "two before today", v.Earlier(now), at(22, 0, 0), at(23, 0, 0))
	if v.Later(now) != today || v.Earlier(now).Later(now) != v {
		t.Errorf("there and back: %+v", v.Later(now))
	}

	v = yesterday.Later(now)
	wantView(t, "after yesterday", v, at(24, 0, 0), at(25, 0, 0))
	if v.HasLater(now) || v.Later(now) != v || v.Earlier(now) != yesterday {
		t.Errorf("after yesterday: %+v, and before that %+v", v, v.Earlier(now))
	}
	wantView(t, "the next day", v.Later(at(25, 0, 0)), at(25, 0, 0), at(26, 0, 0))
	v = yesterday.Earlier(now)
	wantView(t, "before yesterday", v, at(22, 0, 0), at(23, 0, 0))
	if v.Later(now) != yesterday {
		t.Errorf("not yesterday again: %+v", v.Later(now))
	}

	// They move along at midnight.
	for _, tt := range []struct {
		view       View
		now, start time.Time
	}{
		{today, at(24, 23, 59), at(24, 0, 0)}, {today, at(25, 0, 0), at(25, 0, 0)},
		{yesterday, at(24, 23, 59), at(23, 0, 0)}, {yesterday, at(25, 0, 0), at(24, 0, 0)},
	} {
		points, _, end := tt.view.layout(tt.now)
		if !points[0].Start.Equal(tt.start) || end.After(tt.now) {
			t.Errorf("at %v: %v until %v, want %v", tt.now, points[0].Start, end, tt.start)
		}
	}

	// Days on which the clocks change.
	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skip(err)
	}
	for day, hours := range map[time.Time]int{time.Date(2026, 4, 5, 9, 0, 0, 0, sydney): 25, time.Date(2026, 10, 4, 9, 0, 0, 0, sydney): 23} {
		for _, v := range []struct {
			view View
			now  time.Time
		}{{today, day}, {yesterday, day.AddDate(0, 0, 1)}} {
			if points, bars, _ := v.view.layout(v.now); len(bars) != hours || len(points) != 12*hours || bars[0].Start.Hour() != 0 {
				t.Errorf("%v: %d bars and %d points", day, len(bars), len(points))
			}
		}
	}
}

// Nothing is drawn for the rest of the day.
func TestTodayEndsNow(t *testing.T) {
	s := openStore(t)
	now := at(24, 10, 1)
	record(t, s, "a", at(23, 12, 0), now, 1, func(time.Time) int { return 60 })
	flat := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Price: 1_000_000}}}}}
	if err := s.SavePrices(t.Context(), flat, ""); err != nil {
		t.Fatal(err)
	}
	d, err := Load(t.Context(), s, View{Range: WholeToday}, now)
	if err != nil {
		t.Fatal(err)
	}
	for name, points := range map[string][]Point{"power": d.Plugs[0].Power, "energy": d.Plugs[0].Energy, "cost so far": d.Plugs[0].CostSoFar} {
		for _, p := range points {
			if p.OK != p.Start.Before(now) {
				t.Errorf("%s at %v: %+v", name, p.Start, p)
			}
		}
	}
	if kWh := sumOf(d.Plugs[0].Energy); math.Abs(kWh-0.6) > 0.002 {
		t.Errorf("%v kWh since midnight", kWh)
	}
}
