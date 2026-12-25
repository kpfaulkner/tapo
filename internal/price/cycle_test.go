package price

import (
	"testing"
	"time"
)

func TestBill(t *testing.T) {
	for _, tt := range []struct {
		starts         string
		months         int
		now, from, end string
	}{
		{"", 0, "2026-12-25", "2026-12-01", "2027-01-01"},
		{"2026-12-10", 1, "2026-12-25", "2026-12-10", "2027-01-10"},
		{"2026-12-10", 1, "2026-12-09", "2026-11-10", "2026-12-10"},
		{"2026-12-10", 1, "2026-12-10", "2026-12-10", "2027-01-10"},
		{"2026-10-15", 2, "2027-02-14", "2026-12-15", "2027-02-15"},
		{"2026-10-15", 2, "2027-02-15", "2027-02-15", "2027-04-15"},
		{"2026-10-15", 3, "2027-01-14", "2026-10-15", "2027-01-15"},
		{"2026-10-15", 3, "2026-06-01", "2026-04-15", "2026-07-15"}, // before the first day given
		{"2026-10-15", 3, "2024-10-14", "2024-07-15", "2024-10-15"},
		{"2026-10-31", 1, "2027-02-27", "2027-01-31", "2027-02-28"},
		{"2026-10-31", 1, "2027-02-28", "2027-02-28", "2027-03-31"},
		{"2026-10-31", 1, "2028-02-29", "2028-02-29", "2028-03-31"},
		{"2026-11-30", 3, "2027-03-01", "2027-02-28", "2027-05-30"},
	} {
		now, _ := time.Parse(DateLayout, tt.now)
		c := Cycle{tt.starts, tt.months}
		if err := c.Check(); err != nil {
			t.Errorf("%v: %v", c, err)
		}
		from, end := c.Bill(now)
		if f, e := from.Format(DateLayout), end.Format(DateLayout); f != tt.from || e != tt.end {
			t.Errorf("%v on %s: %s to %s, want %s to %s", c, tt.now, f, e, tt.from, tt.end)
		}
	}
	// Bills follow each other without gaps, on every day of some years.
	for _, months := range []int{1, 2, 3} {
		c := Cycle{"2026-01-31", months}
		_, end := c.Bill(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC))
		for d := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() < 2030; d = d.AddDate(0, 0, 1) {
			from, next := c.Bill(d.Add(5 * time.Hour))
			if d.Before(from) || !d.Before(next) || !next.Equal(end) && !from.Equal(end) {
				t.Fatalf("%d months on %v: %v to %v after one until %v", months, d, from, next, end)
			}
			end = next
		}
	}
	for _, c := range []Cycle{{"", 1}, {"2026-02-30", 1}, {"2026-01-01", 0}, {"2026-01-01", 4}} {
		if c.Check() == nil {
			t.Errorf("%v is accepted", c)
		}
	}
}

func TestSupplyOn(t *testing.T) {
	b := Book{{StartsOn: "2026-01-01", Supply: 1}, {StartsOn: "2026-12-10", Supply: 2}}
	for day, want := range map[string]Micro{"2025-06-01": 1, "2026-12-09": 1, "2026-12-10": 2, "2027-01-01": 2} {
		d, _ := time.Parse(DateLayout, day)
		if got := b.SupplyOn(d); got != want {
			t.Errorf("%s: %d, want %d", day, got, want)
		}
	}
	if (Book{}).SupplyOn(time.Now()) != 0 {
		t.Error("a charge without prices")
	}
}
