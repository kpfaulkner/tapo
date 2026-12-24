package price

import (
	"errors"
	"testing"
	"time"
)

// 2026-12-24 is a Thursday.
func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.FixedZone("ACST", 9*3600+1800))
}

// allYear is a list with a single season.
func allYear(startsOn string, weekday, weekend Table) List {
	return List{StartsOn: startsOn, Seasons: []Season{{StartsOn: "01-01", Weekday: weekday, Weekend: weekend}}}
}

func TestAt(t *testing.T) {
	b := Book{
		allYear("2026-12-10", Table{{300, 1}, {1320, 2}}, Table{{0, 3}, {720, 4}}),
		allYear("2026-12-28", Table{{0, 5}}, nil),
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

func TestSeasons(t *testing.T) {
	flat := func(start string, m Micro) Season { return Season{StartsOn: start, Weekday: Table{{0, m}}} }
	b := Book{
		{StartsOn: "2026-05-10", Seasons: []Season{flat("04-01", 1), flat("08-01", 2), {StartsOn: "11-01",
			Weekday: Table{{0, 3}}, Weekend: Table{{0, 4}}}}},
		{StartsOn: "2028-05-10", Seasons: []Season{flat("04-01", 5), flat("08-01", 6)}},
	}
	for at, want := range map[string]Micro{
		"2025-06-01 12:00": 1, // before the first list
		"2026-07-31 23:59": 1, // both sides of a change
		"2026-08-01 00:00": 2,
		"2026-10-31 12:00": 2, // a Saturday, without weekend prices
		"2026-11-01 00:00": 4, // a Sunday, with them
		"2026-12-31 23:59": 3, // over New Year
		"2027-01-01 00:00": 3,
		"2027-03-31 23:59": 3,
		"2027-04-01 00:00": 1, // the same again a year later
		"2027-08-01 00:00": 2,
		"2028-02-29 12:00": 3, // a leap day
		"2028-05-09 23:59": 1,
		"2028-05-10 00:00": 5, // a new list in the middle of a season
		"2029-01-15 12:00": 6,
	} {
		when, err := time.ParseInLocation("2006-01-02 15:04", at, time.FixedZone("ACST", 9*3600+1800))
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := b.At(when); !ok || got != want {
			t.Errorf("%s: got %d, %t; want %d", at, got, ok, want)
		}
	}
}

func TestCheck(t *testing.T) {
	l := allYear("2026-12-24", Table{{300, 1}, {0, 2}}, nil)
	l.Seasons = append([]Season{{StartsOn: "04-01", Weekday: Table{{0, 1}}}}, l.Seasons...)
	if err := l.Check(); err != nil || l.Seasons[0].StartsOn != "01-01" || l.Seasons[0].Weekday[0].Start != 0 {
		t.Errorf("got %v, error %v", l, err)
	}
	for name, bad := range map[string]List{
		"no date":     allYear("", Table{{0, 1}}, nil),
		"no seasons":  {StartsOn: "2026-12-24"},
		"no prices":   allYear("2026-12-24", nil, Table{{0, 1}}),
		"same time":   allYear("2026-12-24", Table{{5, 1}, {5, 2}}, nil),
		"negative":    allYear("2026-12-24", Table{{0, 1}}, Table{{0, -1}}),
		"time of day": allYear("2026-12-24", Table{{1440, 1}}, nil),
	} {
		if bad.Check() == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	for _, day := range []string{"02-29", "04-31", "4-1", "", "01-01"} { // the last one is taken
		l := allYear("2026-12-24", Table{{0, 1}}, nil)
		l.Seasons = append(l.Seasons, Season{StartsOn: day, Weekday: Table{{0, 1}}})
		var bad *SeasonError
		if err := l.Check(); !errors.As(err, &bad) || bad.Index != 1 {
			t.Errorf("%q: got error %v, want one for the second season", day, err)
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
