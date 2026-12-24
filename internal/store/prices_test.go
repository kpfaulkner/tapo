package store

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kpfaulkner/tapo/internal/price"
)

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
	first := price.List{StartsOn: "2026-07-01", Weekday: price.Table{{Start: 0, Price: 1}, {Start: 300, Price: 2}},
		Weekend: price.Table{{Start: 0, Price: 3}}}
	second := price.List{StartsOn: "2027-07-01", Weekday: price.Table{{Start: 0, Price: 4}}}
	for _, l := range []price.List{second, first} {
		if err := s.SavePrices(ctx, l, ""); err != nil {
			t.Fatal(err)
		}
	}
	want(first, second)

	// Replacing one with the date of the other fails and changes nothing.
	clash := price.List{StartsOn: second.StartsOn, Weekday: price.Table{{Start: 0, Price: 5}}}
	if err := s.SavePrices(ctx, clash, first.StartsOn); err == nil {
		t.Error("two lists with the same date: want an error")
	}
	if err := s.SavePrices(ctx, price.List{StartsOn: "2028-01-01"}, ""); err == nil {
		t.Error("no prices: want an error")
	}
	want(first, second)

	moved := price.List{StartsOn: "2026-08-01", Weekday: price.Table{{Start: 0, Price: 6}}}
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
