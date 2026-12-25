package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestFormatDollars(t *testing.T) {
	for _, tt := range []struct {
		v, soFar float64
		want     string
	}{{31.4, 14.2, "about $31"}, {31.5, 14, "about $32"}, {0.4, 0.1, "under $1"}, {41.35, 41.3, "about $42"}, {7, 7, "about $7"}} {
		if got := formatAbout(tt.v, tt.soFar); got != tt.want {
			t.Errorf("%v: %q, want %q", tt.v, got, tt.want)
		}
	}
}

func TestBill(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now()
	y, m, d := now.Date()
	save := func(name string, ago int) {
		t.Helper()
		for minute := 0; minute < 24*60; minute += 10 {
			at := time.Date(y, m, d-ago, 0, minute, 0, 0, time.Local)
			if at.After(now) {
				break
			}
			r := store.Minute{Start: at, Samples: 1, PowerAvgMilliwatts: 1000_000, TodayWh: new(minute * 1000 / 60)}
			if err := db.Save(t.Context(), store.Device{MAC: name, Name: name}, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	for ago := range 4 {
		save("Heater", ago)
	}

	h := guitest.New(960, 680)
	w := NewWindow(h.App, Options{Source: db})
	h.SetContent(w.Widget())
	click(t, h, "Costs")
	choose(t, h, "This month", "This bill")
	wantTexts(t, h, "Estimated", "There are no prices yet. Choose Prices to enter them.")

	// The supply charge and the bill are on the prices screen.
	click(t, h, "Prices")
	click(t, h, "0.25")
	h.TypeText("0.2").Step()
	click(t, h, "0") // the placeholder of the supply charge
	h.TypeText("nothing").Step()
	click(t, h, "Save")
	wantTexts(t, h, `Not saved: the supply charge: "nothing" is not a price in dollars such as 0.25.`)
	click(t, h, "nothing")
	for range len("nothing") {
		h.TypeKey(render.KeyEnd)
		h.TypeKey(render.KeyBackspace)
	}
	h.TypeText("1.5").Step()
	choose(t, h, "a calendar month", "3 months")
	click(t, h, "Save")
	wantTexts(t, h, "Not saved: choose the first day of a bill.", "The first day of any bill is")
	choose(t, h, "3 months", "a calendar month")
	if h.Step().HasText("The first day of any bill is") {
		t.Error("still asks for the first day")
	}
	click(t, h, "Save")
	if book, err := db.Prices(t.Context()); err != nil || len(book) != 1 || book[0].Supply != 1_500_000 {
		t.Fatalf("saved %+v, error %v", book, err)
	}
	wantTexts(t, h, "No estimate yet: it needs 7 full days with readings, and there are 3.", "Cost so far", noValue)

	// The bill started 9 days ago.
	c := price.Cycle{StartsOn: time.Date(y, m, d-9, 0, 0, 0, 0, time.Local).Format(price.DateLayout), Months: 1}
	if err := db.SaveCycle(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	for ago := 4; ago < 10; ago++ {
		save("Heater", ago)
	}
	save("Kettle", 0)
	w.costs.Refresh()
	h.Step()
	b, err := graph.LoadBill(t.Context(), db, now)
	if err != nil {
		t.Fatal(err)
	}
	if b.Supply != 15 {
		t.Errorf("supply charge $%v, want 15", b.Supply)
	}
	texts := strings.Join(h.Frame().Texts(), "\n")
	for _, part := range []string{" so far, about $", " by " + formatSpan(b.Until.AddDate(0, 0, -1), b.Until, now), "Supply charge: $15.00 so far", ", bill until "} {
		if !strings.Contains(texts, part) {
			t.Errorf("no %q in %q", part, texts)
		}
	}
	if now.Hour() < 23 && !strings.Contains(texts, "Too new") {
		t.Errorf("the kettle has an estimate: %q", texts)
	}
	inside(t, h, 960)

	// Compared, the table shows changes, but the estimate stays.
	choose(t, h, "No comparison", "The period before")
	wantTexts(t, h, "This bill")
	texts = strings.Join(h.Frame().Texts(), "\n")
	if !strings.Contains(texts, " so far, about $") || !strings.Contains(texts, "There is nothing to compare with") || strings.Contains(texts, "Estimated") {
		t.Errorf("compared: %q", texts)
	}
	inside(t, h, 960)
	choose(t, h, "This bill", "Today")
	choose(t, h, "The period before", "No comparison")
	wantTexts(t, h, "Share")
	if h.Frame().HasText("Estimated") || strings.Contains(strings.Join(h.Frame().Texts(), "\n"), "bill until") {
		t.Errorf("still shows the bill: %q", h.Frame().Texts())
	}

	// The prices screen shows what was saved, and asks before losing a change.
	click(t, h, "Prices")
	first, _ := time.Parse(price.DateLayout, c.StartsOn)
	wantTexts(t, h, "1.5", "1 month", first.Format(dateLayout))
	choose(t, h, "1 month", "2 months")
	click(t, h, "Cancel")
	wantTexts(t, h, "Unsaved changes")
	click(t, h, "Discard changes")
	if got, err := db.Cycle(t.Context()); err != nil || got != c {
		t.Errorf("cycle %v, error %v", got, err)
	}
}
