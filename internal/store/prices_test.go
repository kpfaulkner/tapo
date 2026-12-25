package store

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kpfaulkner/tapo/internal/price"
)

func allYear(startsOn string, weekday, weekend price.Table) price.List {
	return price.List{StartsOn: startsOn, Seasons: []price.Season{{StartsOn: "01-01", Weekday: weekday, Weekend: weekend}}}
}

func TestUpgradeKeepsPrices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	old, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(strings.Join(migrations[:3], "") + `
		PRAGMA user_version = 3;
		INSERT INTO price_list VALUES (1, '2026-12-24'), (2, '2027-07-01');
		INSERT INTO price VALUES (1, 0, 0, 10), (1, 0, 300, 20), (1, 1, 0, 30), (2, 0, 0, 40);`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	s := open(t, path)
	want := price.Book{
		allYear("2026-12-24", price.Table{{Start: 0, Price: 10}, {Start: 300, Price: 20}}, price.Table{{Start: 0, Price: 30}}),
		allYear("2027-07-01", price.Table{{Start: 0, Price: 40}}, nil),
	}
	if got, err := s.Prices(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, error %v; want %+v", got, err, want)
	}
	// Deleting a list must still delete its prices.
	if err := s.DeletePrices(t.Context(), "2026-12-24"); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRow("SELECT count(*) FROM price").Scan(&left); err != nil || left != 1 {
		t.Errorf("%d prices left, want 1; error %v", left, err)
	}
}

func TestPrices(t *testing.T) {
	ctx := t.Context()
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	want := func(lists ...price.List) {
		t.Helper()
		got, err := s.Prices(ctx)
		if err != nil || len(got) != len(lists) || len(lists) > 0 && !reflect.DeepEqual([]price.List(got), lists) {
			t.Errorf("got %+v, error %v; want %+v", got, err, lists)
		}
	}
	want()
	first := price.List{StartsOn: "2026-07-01", Seasons: []price.Season{
		{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 1}, {Start: 300, Price: 2}}, Weekend: price.Table{{Start: 0, Price: 3}}},
		{StartsOn: "04-01", Weekday: price.Table{{Start: 0, Price: 7}}},
	}}
	second := allYear("2027-07-01", price.Table{{Start: 0, Price: 4}}, nil)
	for _, l := range []price.List{second, first} {
		if err := s.SavePrices(ctx, l, ""); err != nil {
			t.Fatal(err)
		}
	}
	want(first, second)

	// Replacing one with the date of the other fails and changes nothing.
	clash := allYear(second.StartsOn, price.Table{{Start: 0, Price: 5}}, nil)
	if err := s.SavePrices(ctx, clash, first.StartsOn); err == nil {
		t.Error("two lists with the same date: want an error")
	}
	if err := s.SavePrices(ctx, price.List{StartsOn: "2028-01-01"}, ""); err == nil {
		t.Error("no prices: want an error")
	}
	want(first, second)

	moved := allYear("2026-08-01", price.Table{{Start: 0, Price: 6}}, nil)
	if err := s.SavePrices(ctx, moved, first.StartsOn); err != nil {
		t.Fatal(err)
	}
	want(moved, second)
	if err := s.DeletePrices(ctx, moved.StartsOn); err != nil {
		t.Fatal(err)
	}
	want(second)
	var left int
	if err := s.db.QueryRow("SELECT count(*) FROM price").Scan(&left); err != nil || left != 1 {
		t.Errorf("%d prices left, want 1; error %v", left, err)
	}
}

func TestSupplyChargeAndCycle(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tapo.db")
	s := open(t, path)
	if c, err := s.Cycle(ctx); err != nil || c != (price.Cycle{}) {
		t.Errorf("at first: %v, error %v", c, err)
	}
	l := allYear("2026-12-24", price.Table{{Start: 0, Price: 10}}, nil)
	l.Supply = 1_100_000
	c := price.Cycle{StartsOn: "2026-11-15", Months: 3}
	if err := s.SavePrices(ctx, l, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCycle(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCycle(ctx, price.Cycle{Months: 2}); err == nil {
		t.Error("a cycle without a day is accepted")
	}
	bad := l
	bad.Supply = -1
	if err := s.SavePrices(ctx, bad, l.StartsOn); err == nil {
		t.Error("a negative charge is accepted")
	}
	_ = s.Close()
	s = open(t, path)
	got, err := s.Prices(ctx)
	if err != nil || !reflect.DeepEqual(got, price.Book{l}) {
		t.Errorf("got %+v, error %v", got, err)
	}
	if got, err := s.Cycle(ctx); err != nil || got != c {
		t.Errorf("got %v, error %v", got, err)
	}
}
