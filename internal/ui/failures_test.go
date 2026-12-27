package ui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

// broken is a database of which some requests fail while err is set.
type broken struct {
	*store.Store
	err error
}

func (b *broken) Prices(ctx context.Context) (price.Book, error) {
	if b.err != nil {
		return nil, b.err
	}
	return b.Store.Prices(ctx)
}

func (b *broken) DeletePrices(ctx context.Context, startsOn string) error {
	if b.err != nil {
		return b.err
	}
	return b.Store.DeletePrices(ctx, startsOn)
}

func (b *broken) SaveRule(ctx context.Context, r alert.Rule) error {
	if b.err != nil {
		return b.err
	}
	return b.Store.SaveRule(ctx, r)
}

func (b *broken) Minutes(ctx context.Context, mac string, from, to time.Time) ([]store.Minute, error) {
	if b.err != nil {
		return nil, b.err
	}
	return b.Store.Minutes(ctx, mac, from, to)
}

func openBroken(t *testing.T) *broken {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &broken{Store: db}
}

var errDisk = errors.New("disk error")

// Problems with the database must be shown, and go away when it works again.
func TestGraphsAndCostsThatCannotBeLoaded(t *testing.T) {
	db := openBroken(t)
	h := guitest.New(1200, 800)

	const graphs = "Could not load the graphs: disk error"
	g := NewGraphs(h.App, db)
	h.SetContent(g.Widget())
	db.err = errDisk
	g.SetActive(true)
	wantTexts(t, h, graphs)
	db.err = nil
	g.Refresh()
	wantTexts(t, h, "No readings in this period")
	if h.Frame().HasText(graphs) {
		t.Error("the graphs still show the problem")
	}

	const costs = "Could not work out the costs: disk error"
	c := NewCosts(h.App, db, func() {})
	h.SetContent(c.Widget())
	db.err = errDisk
	c.SetActive(true)
	wantTexts(t, h, costs)
	db.err = nil
	c.Refresh()
	wantTexts(t, h, "There are no prices yet. Choose Prices to enter them.")
	if h.Frame().HasText(costs) {
		t.Error("the costs still show the problem")
	}
}

func TestPricesThatCannotBeReadOrDeleted(t *testing.T) {
	db := openBroken(t)
	for _, day := range []string{"2026-01-01", "2027-01-01"} {
		l := price.List{StartsOn: day, Seasons: []price.Season{{StartsOn: newYear, Weekday: price.Table{{Price: 250_000}}}}}
		if err := db.SavePrices(t.Context(), l, ""); err != nil {
			t.Fatal(err)
		}
	}
	h := guitest.New(1200, 800)
	closed := false
	db.err = errDisk
	showPrices(h.App, db, func() { closed = true })
	wantTexts(t, h, "Could not read the prices: disk error")

	db.err = nil
	showPrices(h.App, db, func() { closed = true })
	wantTexts(t, h, "From 1 Jan 2027")
	db.err = errDisk
	click(t, h, "Delete these prices")
	click(t, h, "Delete")
	wantTexts(t, h, "Could not delete the prices: disk error", "From 1 Jan 2027")
	db.err = nil
	if got, err := db.Prices(t.Context()); err != nil || len(got) != 2 || closed {
		t.Errorf("closed %t, prices %+v, error %v", closed, got, err)
	}
}

func TestRuleThatCannotBeSaved(t *testing.T) {
	db := openBroken(t)
	lamp := store.Device{MAC: "a", Name: "Lamp"}
	h := guitest.New(1100, 760)
	closed := false
	db.err = errDisk
	showRule(h.App, db, alert.Rule{Enabled: true}, []store.Device{lamp}, func() { closed = true })
	h.Step()
	wantTexts(t, h, "Add a rule", "Could not read the history: disk error")
	click(t, h, "Save")
	h.Step()
	wantTexts(t, h, "Could not save: disk error")
	if closed {
		t.Fatal("closed without saving")
	}
	db.err = nil
	click(t, h, "Save") // which must be possible again
	h.Step()
	if rules, err := db.Rules(t.Context()); err != nil || len(rules) != 1 || !closed {
		t.Errorf("closed %t, rules %+v, error %v", closed, rules, err)
	}
}

func TestRemovePriceRow(t *testing.T) {
	h := guitest.New(600, 400)
	p := newPriceTable(price.Table{{Start: 0, Price: 100_000}, {Start: 5 * 60, Price: 200_000}, {Start: 12 * 60, Price: 300_000}})
	h.SetContent(p.root)
	wantTexts(t, h, "05:00", "to 05:00", "to 12:00", "to 00:00")

	var removes []guitest.Op
	for _, op := range h.Step().OpsOfKind(guitest.OpDrawText) {
		if op.Text == "Remove" {
			removes = append(removes, op)
		}
	}
	if len(removes) != 3 {
		t.Fatalf("%d buttons", len(removes))
	}
	h.Click(removes[1].A.X+2, removes[1].A.Y+2)
	h.Step()
	if h.Frame().HasText("05:00") || h.Frame().HasText("to 05:00") {
		t.Errorf("still there: %q", h.Frame().Texts())
	}
	got, err := p.read()
	if want := (price.Table{{Start: 0, Price: 100_000}, {Start: 12 * 60, Price: 300_000}}); err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, error %v; want %+v", got, err, want)
	}
}

// A new season is a copy of the current one, with its weekend prices.
func TestNewSeasonCopiesWeekends(t *testing.T) {
	db := openBroken(t)
	first := price.Season{StartsOn: newYear, Weekday: price.Table{{Start: 0, Price: 100_000}, {Start: 420, Price: 200_000}},
		Weekend: price.Table{{Start: 0, Price: 50_000}}}
	if err := db.SavePrices(t.Context(), price.List{StartsOn: "2026-01-01", Seasons: []price.Season{first}}, ""); err != nil {
		t.Fatal(err)
	}
	h := guitest.New(1200, 800)
	closed := false
	showPrices(h.App, db, func() { closed = true })
	click(t, h, "Add a season")
	wantTexts(t, h, "Monday to Friday", "Saturday and Sunday")
	click(t, h, "0.05") // only in the new season
	h.TypeKey(render.KeyEnd)
	h.TypeText("5").Step()
	click(t, h, "Save")
	second := price.Season{StartsOn: "02-01", Weekday: first.Weekday, Weekend: price.Table{{Start: 0, Price: 55_000}}}
	got, err := db.Prices(t.Context())
	if err != nil || !closed || len(got) != 1 || len(got[0].Seasons) != 2 {
		t.Fatalf("closed %t, saved %+v, error %v", closed, got, err)
	}
	for i, want := range []price.Season{first, second} {
		if s := got[0].Seasons[i]; s.StartsOn != want.StartsOn || !slices.Equal(s.Weekday, want.Weekday) || !slices.Equal(s.Weekend, want.Weekend) {
			t.Errorf("season %d is %+v, want %+v", i+1, s, want)
		}
	}
}

// Comparing with last year is only offered once there are readings from then.
func TestComparesWithLastYearWhenThereIsOne(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	for _, tt := range []struct {
		first time.Time
		want  bool
	}{{now.AddDate(0, -11, 0), false}, {now.AddDate(-1, 0, -2), true}} {
		db := openBroken(t)
		for _, at := range []time.Time{tt.first, now.Add(-time.Hour)} {
			if err := db.Save(t.Context(), store.Device{MAC: "a", Name: "Lamp"}, store.Minute{Start: at, Samples: 1, TodayWh: new(1)}); err != nil {
				t.Fatal(err)
			}
		}
		offers := func(h *guitest.Harness, choice string) {
			t.Helper()
			h.Step()
			click(t, h, "No comparison")
			if got := h.Step().HasText(choice); got != tt.want {
				t.Errorf("first reading %v: offers %q is %t, want %t", tt.first, choice, got, tt.want)
			}
		}
		h := guitest.New(1100, 760)
		g := NewGraphs(h.App, db)
		h.SetContent(g.Widget())
		g.SetActive(true)
		offers(h, "Year before")

		h = guitest.New(1100, 760)
		c := NewCosts(h.App, db, func() {})
		h.SetContent(c.Widget())
		c.SetActive(true)
		offers(h, "Same time last year")
	}
}
