package price

import (
	"testing"
	"time"
)

// 2026-12-24 is a Thursday.
func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.FixedZone("ACST", 9*3600+1800))
}

func TestAt(t *testing.T) {
	b := Book{
		{StartsOn: "2026-12-10", Weekday: Table{{300, 1}, {1320, 2}}, Weekend: Table{{0, 3}, {720, 4}}},
		{StartsOn: "2026-12-28", Weekday: Table{{0, 5}}},
	}
	for _, tt := range []struct {
		at   time.Time
		want Micro
	}{
		{at(1, 12, 0), 1},   // before the first list
		{at(24, 4, 59), 2},  // before the first entry: the last one
		{at(24, 5, 0), 1},   // exactly at the start
		{at(24, 21, 59), 1}, // just before the next
		{at(25, 23, 59), 2}, // late on Friday
		{at(26, 0, 0), 3},   // Saturday
		{at(27, 23, 59), 4}, // late on Sunday
		{at(28, 0, 0), 5},   // the new list, on a Monday
		{at(33, 12, 0), 5},  // Saturday, without weekend prices
	} {
		if got, ok := b.At(tt.at); !ok || got != tt.want {
			t.Errorf("%v: got %d, %t; want %d", tt.at, got, ok, tt.want)
		}
	}
	if _, ok := (Book{}).At(at(1, 0, 0)); ok {
		t.Error("an empty book has a price")
	}
}

func TestCheck(t *testing.T) {
	l := List{StartsOn: "2026-12-24", Weekday: Table{{300, 1}, {0, 2}}}
	if err := l.Check(); err != nil || l.Weekday[0].Start != 0 {
		t.Errorf("got %v, error %v", l, err)
	}
	for name, bad := range map[string]List{
		"no date":     {Weekday: Table{{0, 1}}},
		"no prices":   {StartsOn: "2026-12-24"},
		"same time":   {StartsOn: "2026-12-24", Weekday: Table{{5, 1}, {5, 2}}},
		"negative":    {StartsOn: "2026-12-24", Weekday: Table{{0, 1}}, Weekend: Table{{0, -1}}},
		"time of day": {StartsOn: "2026-12-24", Weekday: Table{{1440, 1}}},
	} {
		if bad.Check() == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestParse(t *testing.T) {
	for s, want := range map[string]Micro{"0.027": 27000, " $0.051 ": 51000, "1": 1_000_000, "0": 0} {
		if got, err := Parse(s); err != nil || got != want {
			t.Errorf("%q: got %d, error %v", s, got, err)
		}
	}
	for _, s := range []string{"", "abc", "NaN", "27c", "5000"} {
		if got, err := Parse(s); err == nil {
			t.Errorf("%q: got %d, want an error", s, got)
		}
	}
	if got := Micro(27000).Format(); got != "0.027" {
		t.Errorf("formatted as %q", got)
	}
	for s, want := range map[string]int{"5:00": 300, "05:00": 300, "23:59": 1439} {
		if got, err := ParseTime(s); err != nil || got != want {
			t.Errorf("%q: got %d, error %v", s, got, err)
		}
	}
	for _, s := range []string{"", "24:00", "5", "5:60"} {
		if _, err := ParseTime(s); err == nil {
			t.Errorf("%q: want an error", s)
		}
	}
}
