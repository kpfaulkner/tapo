package graph

import (
	"math"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/price"
)

func near(a, b, within float64) bool { return math.Abs(a-b) <= within }

// The same use every weekday and every weekend, with other prices at weekends, at
// night, from the 20th (a season) and from the 25th (new prices).
func TestSteadyUseIsEstimatedExactly(t *testing.T) {
	s := openStore(t)
	use := func(t time.Time) int {
		if d := t.Weekday(); d == time.Saturday || d == time.Sunday {
			return 600
		}
		return 60 * (1 + t.Hour()/4)
	}
	end := at(32, 0, 0)
	record(t, s, "a", at(-20, 0, 0), end, 20, use)
	table := func(night, day price.Micro) price.Table {
		return price.Table{{Start: 0, Price: night}, {Start: 7*60 + 30, Price: day}}
	}
	for _, l := range []price.List{
		{StartsOn: "2026-01-01", Supply: 1_000_000, Seasons: []price.Season{
			{StartsOn: "01-01", Weekday: table(100_000, 300_000), Weekend: table(200_000, 200_000)},
			{StartsOn: "12-20", Weekday: table(150_000, 400_000)}}},
		{StartsOn: "2026-12-25", Supply: 1_500_000, Seasons: []price.Season{{StartsOn: "01-01", Weekday: table(500_000, 500_000)}}},
	} {
		if err := s.SavePrices(t.Context(), l, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []price.Cycle{{}, {StartsOn: "2026-12-05", Months: 1}} {
		if err := s.SaveCycle(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		final := 0.0
		for d := range 24 {
			now := at(8+d, 13, 20)
			b, err := LoadBill(t.Context(), s, now)
			if err != nil {
				t.Fatal(err)
			}
			if c.Months == 0 {
				if d == 0 {
					costs, err := loadCosts(t.Context(), s, at(1, 0, 0), end, false)
					if err != nil {
						t.Fatal(err)
					}
					final = costs.Cost
				}
				month, err := LoadCosts(t.Context(), s, ThisMonth, now)
				if err != nil || month.Cost != b.Cost || month.KWh != b.KWh {
					t.Errorf("this month is $%v, but the bill $%v (error %v)", month.Cost, b.Cost, err)
				}
				if want := 31 + 7*0.5; !near(b.SupplyInAll, want, 1e-9) {
					t.Errorf("supply $%v, want %v", b.SupplyInAll, want)
				}
			} else if d == 0 {
				final = b.Estimated // the rest can't be recorded, but should not change
			}
			if want := float64(b.Until.Sub(b.From)/day) - 1; b.Supply > b.SupplyInAll || c.Months == 0 && !near(b.Supply, float64(8+d)+0.5*float64(max(0, d-16)), 1e-9) {
				t.Errorf("supply until %v is $%v of $%v for %v days", now, b.Supply, b.SupplyInAll, want)
			}
			if !b.HasEstimate() || !near(b.Estimated, final, final*0.004) || !near(b.Estimates["a"], b.Estimated, 1e-9) {
				t.Errorf("%v: estimate on %v is $%.2f, want $%.2f", c, now, b.Estimated, final)
			}
		}
	}
}

func TestEstimateNeedsReadings(t *testing.T) {
	s := openStore(t)
	flat := func(time.Time) int { return 1000 }
	record(t, s, "a", at(1, 0, 0), at(15, 13, 0), 20, flat)
	record(t, s, "gone", at(1, 0, 0), at(12, 0, 0), 20, flat)
	record(t, s, "days", at(11, 0, 0), at(15, 13, 0), 20, flat)
	record(t, s, "hours", at(15, 9, 0), at(15, 13, 0), 20, flat)
	load := func(now time.Time) Bill {
		t.Helper()
		b, err := LoadBill(t.Context(), s, now)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if b := load(at(15, 13, 0)); b.HasEstimate() {
		t.Error("an estimate without prices")
	}
	l := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 100_000}}}}}
	if err := s.SavePrices(t.Context(), l, ""); err != nil {
		t.Fatal(err)
	}
	if b := load(at(7, 23, 0)); b.HasEstimate() || b.Days != 6 || b.Estimated != 0 {
		t.Errorf("after 6 days: %+v", b)
	}
	if b := load(at(8, 1, 0)); !b.HasEstimate() || b.Days != 7 {
		t.Errorf("after 7 days: %+v", b)
	}
	b := load(at(15, 13, 0))
	rest := (16*24 + 11) * 0.1 // the hours left in the month, at 1 kW
	for mac, want := range map[string]float64{"a": 31 * 2.4, "gone": 11 * 2.4, "days": 4*2.4 + 1.3 + rest} {
		if got := b.Estimates[mac]; !near(got, want, 0.02*want) {
			t.Errorf("%s: $%.2f, want $%.2f", mac, got, want)
		}
	}
	if _, ok := b.Estimates["hours"]; ok {
		t.Error("an estimate from a few hours")
	}
	sum := b.Estimates["a"] + b.Estimates["gone"] + b.Estimates["days"]
	for _, p := range b.Plugs {
		if p.Device.MAC == "hours" {
			sum += p.Cost
		}
	}
	if !near(sum, b.Estimated, 1e-9) {
		t.Errorf("total $%v, want $%v", b.Estimated, sum)
	}
}

// Only recording for part of the day must not make the use seem lower.
func TestEstimateWithoutNights(t *testing.T) {
	s := openStore(t)
	for d := 1; d < 16; d++ {
		record(t, s, "a", at(d, 8, 0), at(d, 20, 0), 1, func(time.Time) int { return 1000 })
	}
	l := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 100_000}}}}}
	if err := s.SavePrices(t.Context(), l, ""); err != nil {
		t.Fatal(err)
	}
	b, err := LoadBill(t.Context(), s, at(15, 20, 0))
	if err != nil {
		t.Fatal(err)
	}
	// 12 kWh are spread over the 8 hours to 08:00 as the plug counted nothing then,
	// so the hours after 20:00 get the average.
	kWh, days := b.Estimated/0.1, 16.0+4.0/24
	perDay := (kWh - b.KWh) / days
	if perDay < 11 || perDay > 16 {
		t.Errorf("%.1f kWh a day", perDay)
	}
}

func TestBillBefore(t *testing.T) {
	d := func(y int, m time.Month, d, hour int) time.Time { return time.Date(y, m, d, hour, 0, 0, 0, zone) }
	for _, tt := range []struct {
		c        price.Cycle
		a        Against
		now      time.Time
		from, to time.Time
	}{
		{price.Cycle{}, PeriodBefore, d(2026, 12, 25, 9), d(2026, 11, 1, 0), d(2026, 11, 25, 9)},
		{price.Cycle{StartsOn: "2026-12-10", Months: 1}, PeriodBefore, d(2027, 1, 5, 9), d(2026, 11, 10, 0), d(2026, 12, 6, 9)},
		{price.Cycle{StartsOn: "2026-12-10", Months: 3}, PeriodBefore, d(2027, 1, 5, 9), d(2026, 9, 10, 0), d(2026, 10, 6, 9)},
		{price.Cycle{StartsOn: "2026-12-10", Months: 3}, YearBefore, d(2027, 1, 5, 9), d(2025, 12, 10, 0), d(2026, 1, 5, 9)},
		{price.Cycle{}, PeriodBefore, d(2027, 3, 31, 9), d(2027, 2, 1, 0), d(2027, 3, 1, 0)},
		{price.Cycle{StartsOn: "2026-10-31", Months: 1}, YearBefore, d(2029, 3, 5, 9), d(2028, 2, 29, 0), d(2028, 3, 5, 9)},
	} {
		if from, to := billBefore(tt.c, tt.a, tt.now); !from.Equal(tt.from) || !to.Equal(tt.to) {
			t.Errorf("%v on %v: %v to %v, want %v to %v", tt.c, tt.now, from, to, tt.from, tt.to)
		}
	}
}
