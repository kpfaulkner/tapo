package ui

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestPricesAndCosts(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now().Truncate(time.Minute)
	for mac, wh := range map[string]int{"a": 3000, "b": 1000} {
		m := store.Minute{Start: now, Samples: 1, TodayWh: new(wh), MonthWh: new(2 * wh)}
		if err := db.Save(t.Context(), store.Device{MAC: mac, Name: "Plug " + mac}, m); err != nil {
			t.Fatal(err)
		}
	}
	h := guitest.New(1200, 800)
	w := NewWindow(h.App, Options{Source: db})
	h.SetContent(w.Widget())
	click(t, h, "Costs")
	wantTexts(t, h, "Plug a", "3.000 kWh", "4.000 kWh", "There are no prices yet. Choose Prices to enter them.")

	click(t, h, "Prices")
	wantTexts(t, h, "Every day", "to 00:00", "and are also used for everything before that.")
	click(t, h, "Save")
	wantTexts(t, h, `Not saved: the price from 00:00: "" is not a price in dollars such as 0.25.`)
	click(t, h, "0.25") // the placeholder of the price
	h.TypeText("0.2").Step()
	click(t, h, "Different prices at weekends")
	wantTexts(t, h, "Monday to Friday", "Saturday and Sunday")
	click(t, h, "Add a time")
	click(t, h, "17:30")
	h.TypeText("12:00").Step()
	wantTexts(t, h, "to 12:00")
	click(t, h, "0.25")
	h.TypeText("0.2").Step()
	click(t, h, "Save")
	today := now.Format(price.DateLayout)
	want := price.Book{{StartsOn: today, Weekday: price.Table{{Start: 0, Price: 200_000}, {Start: 720, Price: 200_000}},
		Weekend: price.Table{{Start: 0, Price: 200_000}}}}
	if got, err := db.Prices(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %+v, error %v; want %+v", got, err, want)
	}

	wantTexts(t, h, "$0.80", "$0.60", "$0.20", "75 %", "25 %",
		"Recorded 4.00 of 8.00 kWh. The rest was used while nothing was recording, so the cost is too low.")

	w.costs.table.SortBy(2, true) // by cost
	w.costs.Refresh()
	h.Step()
	if first := w.costs.table.Row(0)[0]; first != "Plug b" {
		t.Errorf("cheapest is %s, want Plug b", first)
	}

	// New prices start as a copy, with their own date.
	click(t, h, "Prices")
	click(t, h, "New prices from...")
	click(t, h, "Save")
	if got, err := db.Prices(t.Context()); err != nil || len(got) != 2 || !reflect.DeepEqual(got[0].Weekday, got[1].Weekday) {
		t.Errorf("got %+v, error %v; want two lists", got, err)
	}
	click(t, h, "Prices")
	click(t, h, "Delete these prices")
	click(t, h, "Delete")
	click(t, h, "Cancel")
	if got, err := db.Prices(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("after deleting: %+v, error %v", got, err)
	}

	click(t, h, "Graphs")
	click(t, h, "Energy used")
	click(t, h, "Cost")
	wantTexts(t, h, "Cost ($)")
}

func TestFormatCost(t *testing.T) {
	for v, want := range map[float64]string{0: "$0.00", 0.0042: "$0.004", 0.0999: "$0.10", 0.1: "$0.10", 12.345: "$12.35"} {
		if got := formatCost(v); got != want {
			t.Errorf("%v: got %s, want %s", v, got, want)
		}
	}
}
