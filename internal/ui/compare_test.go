package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestFormatChange(t *testing.T) {
	for _, tt := range []struct {
		now, before float64
		percent     bool
		format      func(float64) string
		want        string
	}{
		{3, 2, true, formatKWh, "+1.000 kWh (+50 %)"},
		{2, 3, true, formatCost, "-$1.00 (-33 %)"},
		{2, 3, false, formatCost, "-$1.00"},
		{2, 2.00001, true, formatKWh, "0.000 kWh (0 %)"},
		{2, 0, true, formatWatts, "+2.0 W"},
		{0, 2, true, formatWatts, "-2.0 W (-100 %)"},
		{50, 0.001, true, formatWatts, "+50.0 W"},
	} {
		if got := formatChange(tt.now, tt.before, tt.percent, tt.format); got != tt.want {
			t.Errorf("%v from %v: %q, want %q", tt.now, tt.before, got, tt.want)
		}
	}
	cells := []string{"New", "-$3.10 (-4 %)", "-$0.10", "$0.00 (0 %)", "+$0.05", "+$12.00 (+3 %)"}
	for i := 1; i < len(cells); i++ {
		if !lessNumber(cells[i-1], cells[i]) {
			t.Errorf("%s is not less than %s", cells[i-1], cells[i])
		}
	}
}

func TestFormatSpan(t *testing.T) {
	at := func(y int, m time.Month, d, hour int) time.Time { return time.Date(y, m, d, hour, 0, 0, 0, time.UTC) }
	now := at(2027, 1, 5, 9)
	for want, s := range map[string][2]time.Time{
		"1 to 5 Jan until 09:00":      {at(2027, 1, 1, 0), now},
		"1 to 5 Dec 2026 until 09:00": {at(2026, 12, 1, 0), at(2026, 12, 5, 9)},
		"1 to 31 Dec 2026":            {at(2026, 12, 1, 0), at(2027, 1, 1, 0)},
		"4 Jan":                       {at(2027, 1, 4, 0), at(2027, 1, 5, 0)},
		"5 Jan until 09:00":           {at(2027, 1, 5, 0), now},
	} {
		if got := formatSpan(s[0], s[1], now); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// inside checks that no text is drawn past the right edge.
func inside(t *testing.T, h *guitest.Harness, width float64) {
	t.Helper()
	for _, op := range h.Step().OpsOfKind(guitest.OpDrawText) {
		if end := op.A.X + ui.DefaultFont(12).Measure(op.Text).W; end > width { // the smallest font
			t.Errorf("%q starts at %.0f", op.Text, op.A.X)
		}
	}
}

func TestCompare(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now()
	y, m, d := now.Date()
	// The heater used twice as much yesterday as on the days before. The lamp is
	// new yesterday.
	for ago := range 11 {
		for minute := range 24 * 60 {
			at := time.Date(y, m, d-ago, 0, minute, 0, 0, time.Local)
			if minute%5 > 0 && minute < 24*60-1 || at.After(now) {
				continue
			}
			watts := 60
			if ago == 1 {
				watts = 120
			}
			r := store.Minute{Start: at, Samples: 1, PowerAvgMilliwatts: watts * 1000, TodayWh: new((minute + 1) * watts / 60)}
			for _, name := range []string{"Heater", "Lamp"} {
				if name == "Lamp" && ago > 1 {
					continue
				}
				if err := db.Save(t.Context(), store.Device{MAC: name, Name: name}, r); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	l := price.List{StartsOn: "2020-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 250_000}}}}}
	if err := db.SavePrices(t.Context(), l, ""); err != nil {
		t.Fatal(err)
	}

	h := guitest.New(960, 680)
	c := NewCosts(h.App, db, func() {})
	c.period = graph.Yesterday
	h.SetContent(c.Widget())
	c.SetActive(true)
	wantTexts(t, h, "Share")
	choose(t, h, "No comparison", "The period before")
	yesterday, before := time.Date(y, m, d-1, 0, 0, 0, 0, time.Local), time.Date(y, m, d-2, 0, 0, 0, 0, time.Local)
	wantTexts(t, h, "Change", "2.880 kWh", "+1.440 kWh (+100 %)", "+$0.36 (+100 %)", "New",
		"Change: +4.320 kWh, +$1.08. "+formatSpan(yesterday, yesterday.AddDate(0, 0, 1), now)+
			" against "+formatSpan(before, yesterday, now)+".")
	if h.Frame().HasText("Share") || h.Frame().HasText("Same time last year") {
		t.Errorf("texts %q", h.Frame().Texts())
	}
	inside(t, h, 960)
	choose(t, h, "The period before", "No comparison")
	wantTexts(t, h, "Share")

	g := NewGraphs(h.App, db)
	h.SetContent(g.Widget())
	g.SetActive(true)
	h.Step()
	g.move(graph.View{Range: graph.LastDay, From: yesterday, To: yesterday.AddDate(0, 0, 1)})
	wantTexts(t, h, "All plugs", "Heater", "Lamp")
	choose(t, h, "No comparison", "Week before")
	wantTexts(t, h, "Combined", "Average power, +180.0 W", "Energy used, +4.320 kWh",
		"Some use wasn't recorded, so the change in total has no percentage.",
		"Now: "+formatTimes(yesterday, yesterday.AddDate(0, 0, 1)),
		"Week before: "+formatTimes(yesterday.AddDate(0, 0, -7), yesterday.AddDate(0, 0, -6)))
	inside(t, h, 960)
	h.Click(g.plugs.Bounds().Center().X, g.plugs.Bounds().Center().Y)
	h.Step()
	for _, op := range slices.Backward(h.Frame().OpsOfKind(guitest.OpDrawText)) {
		if op.Text == "Heater" {
			h.Click(op.A.X+2, op.A.Y+2)
			break
		}
	}
	wantTexts(t, h, "Average power, +60.0 W (+100 %)", "Energy used, +1.440 kWh (+100 %)", "Cost, +$0.36 (+100 %)")

	b := g.barChart.Widget().Bounds()
	h.MoveMouse(b.Center().X, b.Center().Y).Step()
	wantTexts(t, h, "0.120 kWh, $0.030", "0.060 kWh, $0.015", "Change", "+0.060 kWh (+100 %)")
	p := g.powerChart.Widget().Bounds()
	h.MoveMouse(p.Center().X, p.Center().Y).Step()
	wantTexts(t, h, "120.0 W, 3.0 cents/hour", "60.0 W, 1.5 cents/hour", "+60.0 W (+100 %)")
	inside(t, h, 960)
	choose(t, h, "Average power (W)", "Cost (cents per hour)")
	h.MoveMouse(p.Center().X, p.Center().Y).Step()
	wantTexts(t, h, "+1.5 cents/hour (+100 %)")

	// Hiding the earlier period, and moving, keep the comparison.
	h.MoveMouse(2, 2)
	click(t, h, "Week before: "+formatTimes(yesterday.AddDate(0, 0, -7), yesterday.AddDate(0, 0, -6)))
	h.MoveMouse(p.Center().X, p.Center().Y).Step()
	if h.Frame().HasText("Change") {
		t.Error("the earlier period is not hidden")
	}
	click(t, h, "Earlier")
	wantTexts(t, h, "Energy used, 0.000 kWh (0 %)", "Week before")

	// All plugs has no comparison.
	click(t, h, "Reset")
	h.Step()
	wantTexts(t, h, "Week before", "Power now")
	inside(t, h, 960)
	choose(t, h, "Heater", "All plugs")
	wantTexts(t, h, "No comparison", "Power now")
	if g.compare != graph.NotBack || slices.ContainsFunc(h.Frame().Texts(), func(s string) bool { return strings.HasPrefix(s, "Week") }) {
		t.Errorf("still compares: %q", h.Frame().Texts())
	}
}
