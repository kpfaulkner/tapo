package ui

import (
	"path/filepath"
	"reflect"
	"slices"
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
	// A month's total has the minutes that started before the current second. The
	// app only saves those that have ended, but this saves the current one.
	for time.Now().Second() == 0 {
		time.Sleep(50 * time.Millisecond)
	}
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
	want := price.Book{{StartsOn: today, Seasons: []price.Season{{StartsOn: "01-01",
		Weekday: price.Table{{Start: 0, Price: 200_000}, {Start: 720, Price: 200_000}},
		Weekend: price.Table{{Start: 0, Price: 200_000}}}}}}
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
	if got, err := db.Prices(t.Context()); err != nil || len(got) != 2 || !reflect.DeepEqual(got[0].Seasons, got[1].Seasons) {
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
	choose(t, h, "Energy used (kWh)", "Cost ($)")
	wantTexts(t, h, "Average power (W)", "Cost ($)")
}

// choose picks from the dropdown that shows the text now.
func choose(t *testing.T, h *guitest.Harness, now, next string) {
	t.Helper()
	click(t, h, now)
	ops := h.Step().OpsOfKind(guitest.OpDrawText)
	for _, op := range slices.Backward(ops) { // the list is on top
		if op.Text == next {
			h.Click(op.A.X+2, op.A.Y+2)
			h.Step()
			return
		}
	}
	t.Fatalf("%q is not in the list", next)
}

// textY returns how far down a text is drawn.
func textY(t *testing.T, h *guitest.Harness, text string) float64 {
	t.Helper()
	for _, op := range h.Step().OpsOfKind(guitest.OpDrawText) {
		if op.Text == text {
			return op.A.Y
		}
	}
	t.Fatalf("%q not drawn", text)
	return 0
}

func TestSeasonsScreen(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	flat := func(start string, dollars price.Micro) price.Season {
		return price.Season{StartsOn: start, Weekday: price.Table{{Start: 0, Price: dollars * 1_000_000}}}
	}
	one := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{flat("01-01", 1)}}
	other := price.List{StartsOn: "2027-01-01", Seasons: []price.Season{flat("01-01", 9)}}
	for _, l := range []price.List{other, one} {
		if err := db.SavePrices(t.Context(), l, ""); err != nil {
			t.Fatal(err)
		}
	}
	h := guitest.New(1200, 800)
	closed := false
	open := func() { closed = false; showPrices(h.App, db, func() { closed = true }) }
	open()
	choose(t, h, "From 1 Jan 2027", "From 1 Jan 2026") // nothing changed, so it doesn't ask
	wantTexts(t, h, "Same prices all year", "1")
	if y, bar := textY(t, h, "Different prices at weekends"), textY(t, h, "Same prices all year"); y-bar > 80 {
		t.Errorf("the prices are %v below the season", y-bar)
	}
	if h.Frame().HasText("This season is from") {
		t.Error("the only season shows dates")
	}

	// The second season starts as a copy. Its end is worked out.
	click(t, h, "Add a season")
	wantTexts(t, h, "1 Feb to 31 Dec", "until 31 Dec")
	choose(t, h, "February", "April")
	wantTexts(t, h, "1 Apr to 31 Dec")
	click(t, h, "Add a time")
	click(t, h, "17:30") // placeholder of the new time, left without a price
	h.TypeText("12:00").Step()

	// Seasons that are not shown take no space.
	if y, top := textY(t, h, "Different prices at weekends"), textY(t, h, "until 31 Dec"); y-top > 60 {
		t.Errorf("the prices are %v below the dates", y-top)
	}

	// Switching keeps what was typed, and shows that the first now ends earlier.
	choose(t, h, "1 Apr to 31 Dec", "1 Jan to 31 Mar")
	wantTexts(t, h, "until 31 Mar")
	if h.Frame().HasText("12:00") {
		t.Error("the other season's prices show")
	}
	click(t, h, "Save") // goes to the season with the problem
	wantTexts(t, h, "1 Apr to 31 Dec", "12:00", `Not saved: the price from 12:00: "" is not a price in dollars such as 0.25.`)
	click(t, h, "0.25")
	h.TypeText("2").Step()

	// Leaving asks first.
	choose(t, h, "From 1 Jan 2026", "From 1 Jan 2027")
	wantTexts(t, h, "Unsaved changes")
	click(t, h, "Keep editing")
	wantTexts(t, h, "From 1 Jan 2026", "1 Apr to 31 Dec", "12:00")

	// Two seasons cannot start on the same day.
	choose(t, h, "April", "January")
	click(t, h, "Save")
	wantTexts(t, h, "Not saved: two seasons start on the same day.")
	choose(t, h, "January", "April")
	click(t, h, "Save")
	want := one
	want.Seasons = []price.Season{one.Seasons[0], {StartsOn: "04-01",
		Weekday: price.Table{{Start: 0, Price: 1_000_000}, {Start: 720, Price: 2_000_000}}}}
	if got, err := db.Prices(t.Context()); err != nil || !closed || !reflect.DeepEqual(got, price.Book{want, other}) {
		t.Fatalf("closed %t, saved %+v, error %v; want %+v", closed, got, err, want)
	}

	// The days fit the month: 31 becomes 28 in February.
	open()
	click(t, h, "Add a season")
	choose(t, h, "February", "March")
	p := newSeason(flat("03-31", 1), func() {})
	h.SetContent(p.dates)
	choose(t, h, "March", "February")
	if p.start != "02-28" {
		t.Errorf("starts on %s, want 02-28", p.start)
	}

	// Removing one leaves the other for the whole year, and cancelling asks.
	open()
	choose(t, h, "From 1 Jan 2027", "From 1 Jan 2026")
	click(t, h, "Remove this season")
	wantTexts(t, h, "Same prices all year")
	click(t, h, "Cancel")
	click(t, h, "Discard changes")
	if got, _ := db.Prices(t.Context()); !closed || len(got[0].Seasons) != 2 {
		t.Errorf("closed %t, saved %+v", closed, got)
	}
}

func TestFormatCost(t *testing.T) {
	for v, want := range map[float64]string{0: "$0.00", 0.0042: "$0.004", 0.0999: "$0.10", 0.1: "$0.10", 12.345: "$12.35"} {
		if got := formatCost(v); got != want {
			t.Errorf("%v: got %s, want %s", v, got, want)
		}
	}
}
