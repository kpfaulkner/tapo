package ui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestGraphs(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	h := guitest.New(1000, 700)
	g := NewGraphs(h.App, db)
	h.SetContent(g.Widget())
	g.SetActive(true)
	wantTexts(t, h, "Last 24 hours", "All plugs", "No readings in this period")

	now := time.Now().Truncate(time.Minute)
	for _, mac := range []string{"a", "b"} {
		for i := range 10 {
			m := store.Minute{Start: now.Add(time.Duration(i-10) * time.Minute), Samples: 1,
				PowerAvgMilliwatts: 100_000, TodayWh: new(i)}
			if err := db.Save(t.Context(), store.Device{MAC: mac, Name: "Lamp"}, m); err != nil {
				t.Fatal(err)
			}
		}
	}
	lamp, fridge := status("1", "Lamp", 7400, 120), status("2", "Fridge", 100000, 500)
	lamp.Info.MAC, fridge.Info.MAC = "a", "b"
	g.Show([]monitor.Status{lamp, fridge})
	g.Refresh()
	// Both have the same name, so the address tells them apart. Each uses 100 W, so
	// that is the top of the axis.
	wantTexts(t, h, "200.0 W", "107.4 W", "Lamp (a)", "Lamp (b)", "100")
	if h.Frame().HasText("No readings in this period") {
		t.Error("charts are empty")
	}
	if h.Frame().HasText("200") {
		t.Error("the power of all plugs is added up")
	}

	choose := func(name string) {
		t.Helper()
		h.Click(g.plugs.Bounds().Center().X, g.plugs.Bounds().Center().Y)
		h.Step()
		ops := h.Frame().OpsOfKind(guitest.OpDrawText)
		for _, op := range slices.Backward(ops) { // the list is on top
			if op.Text == name {
				h.Click(op.A.X+2, op.A.Y+2)
				return
			}
		}
		t.Fatalf("%q is not in the list", name)
	}
	choose("Combined")
	wantTexts(t, h, "107.4 W", "200")
	if h.Frame().HasText("Lamp (a)") {
		t.Error("the legend shows for Combined")
	}
	choose("Lamp (a)")
	wantTexts(t, h, "Lamp (a)", "100.0 W", "7.4 W", "100")

	// Hidden plugs stay hidden when coming back.
	choose("All plugs")
	click(t, h, "Lamp (a)")
	choose("Combined")
	choose("All plugs")
	if colours := lineColours(h); !slices.Equal(colours, []int{1}) {
		t.Errorf("colours %v, want only the second", colours)
	}
	click(t, h, "Lamp (b)")
	wantTexts(t, h, "All plugs are hidden")
	click(t, h, "Lamp (a)")
	h.MoveMouse(5, 5)
	if colours := lineColours(h); !slices.Equal(colours, []int{0}) {
		t.Errorf("colours %v, want only the first", colours)
	}
}

func TestPowerCosts(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now().Truncate(time.Minute)
	for mac, watts := range map[string]int{"a": 60, "b": 1000} {
		for i := range 60 {
			m := store.Minute{Start: now.Add(time.Duration(-i) * time.Minute), Samples: 1, PowerAvgMilliwatts: watts * 1000, TodayWh: new(0)}
			if err := db.Save(t.Context(), store.Device{MAC: mac, Name: "Plug " + mac}, m); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := guitest.New(1000, 700)
	g := NewGraphs(h.App, db)
	g.view.Range = graph.LastHour
	h.SetContent(g.Widget())
	g.SetActive(true)
	wantTexts(t, h, "Average power (W)", "Energy used (kWh)", "1000")

	// Without prices it stays on power.
	const note = "There are no prices yet, so costs can't be shown. Enter them in the Costs tab."
	choose(t, h, "Average power (W)", "Cost (cents per hour)")
	wantTexts(t, h, "Average power (W)", note)

	l := price.List{StartsOn: "2020-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 250_000}}}}}
	if err := db.SavePrices(t.Context(), l, ""); err != nil {
		t.Fatal(err)
	}
	g.Refresh()
	wantTexts(t, h, "Cost (cents per hour)", "Energy used (kWh)", "30") // 25 cents, so the axis goes to 30
	if h.Frame().HasText(note) || h.Frame().HasText("1000") {
		t.Errorf("still shows power: %q", h.Frame().Texts())
	}

	hover := g.powerChart.Widget().Bounds().Center()
	h.MoveMouse(hover.X, hover.Y)
	wantTexts(t, h, "60.0 W, 1.5 cents/hour", "1000.0 W, 25.0 cents/hour", "1060.0 W, 26.5 cents/hour")
	h.MoveMouse(1, 1)
	choose(t, h, "All plugs", "Plug a")
	wantTexts(t, h, "1.5")
	h.MoveMouse(hover.X, hover.Y)
	wantTexts(t, h, "60.0 W, 1.5 cents/hour")
	h.MoveMouse(1, 1)

	choose(t, h, "Cost (cents per hour)", "Total cost so far ($)")
	wantTexts(t, h, "Total cost so far ($)", "Energy used (kWh)")
	choose(t, h, "Total cost so far ($)", "Average power (W)")
	wantTexts(t, h, "Average power (W)", "60")
}

func TestFormatRate(t *testing.T) {
	for v, want := range map[float64]string{0: "0.0", 0.165: "0.17", 0.994: "0.99", 0.996: "1.0", 25: "25.0"} {
		if got := formatRate(v); got != want+" cents/hour" {
			t.Errorf("%v: got %s, want %s", v, got, want)
		}
	}
}

// lineColours returns which of the plug colours have lines.
func lineColours(h *guitest.Harness) []int {
	var out []int
	for i, c := range plugColours {
		if slices.ContainsFunc(h.Step().OpsOfKind(guitest.OpDrawPolyline), func(op guitest.Op) bool { return op.Colour == c }) {
			out = append(out, i)
		}
	}
	return out
}

func TestMorePlugsThanColours(t *testing.T) {
	g := NewGraphs(guitest.New(1000, 700).App, nil)
	for i := range len(plugColours) + 2 {
		g.data.Plugs = append(g.data.Plugs, graph.Series{Device: store.Device{MAC: fmt.Sprint(i), Name: fmt.Sprint(i)},
			Power: []graph.Point{{Value: 5, OK: true}}})
	}
	lines := g.lines(g.data)
	if last := lines[len(lines)-1]; len(lines) != len(plugColours)+1 || last.key != otherPlugs || last.Power[0].Value != 10 {
		t.Errorf("%d lines, last %+v", len(lines), last)
	}
	if first := g.data.Plugs[len(plugColours)].Power[0].Value; first != 5 {
		t.Errorf("adding up changed a plug's own value to %v", first)
	}
	g.choice = "9"
	if lines := g.lines(g.data); len(lines) != 1 || lines[0].name != "9" {
		t.Errorf("a single plug: %+v", lines)
	}
}

func TestTotalCostSoFar(t *testing.T) {
	h := guitest.New(1000, 700)
	g := NewGraphs(h.App, nil)
	h.SetContent(g.Widget())
	now := time.Now().Truncate(time.Hour)
	series := func(mac string, totals ...float64) graph.Series {
		s := graph.Series{Device: store.Device{MAC: mac, Name: "Plug " + mac}}
		for i, v := range totals {
			start := now.Add(time.Duration(i) * time.Minute)
			s.Power = append(s.Power, graph.Point{Start: start}) // no readings
			s.CostSoFar = append(s.CostSoFar, graph.Point{Start: start, Value: v, OK: true})
		}
		s.Energy, s.Cost, s.CaughtUp, s.Estimated = s.Power, s.Power, s.Power, s.Power
		return s
	}
	g.data = graph.Data{Priced: true, PerKWh: make([]float64, 3),
		Plugs: []graph.Series{series("a", 0.5, 1.5, 3), series("b", 0.25, 0.25, 0.25)}}
	g.lineChoice = lineTotal
	g.draw()
	h.Step()
	hover := g.powerChart.Widget().Bounds().Center()
	h.MoveMouse(hover.X, hover.Y)
	wantTexts(t, h, "Total cost so far ($)", "$1.50 so far", "$0.25 so far", "$1.75 so far")
}

func TestPowerFromThePlugIsMarked(t *testing.T) {
	d := graph.Data{Priced: true, PerKWh: []float64{0.25, 0.25}}
	s := graph.Series{Power: []graph.Point{{Value: 60, OK: true}, {Value: 60, OK: true, FromPlug: true}}}
	for _, shows := range []int{linePower, lineCost} {
		v := powerValues(d, s, shows)
		if v[0].Dashed || strings.Contains(v[0].Text, "history") || !v[1].Dashed || v[1].Text != v[0].Text+" (plug's history)" {
			t.Errorf("got %+v", v)
		}
	}
	d.Priced = false
	if v := powerValues(d, s, linePower); v[0].Dashed || !v[1].Dashed {
		t.Errorf("without prices: %+v", v)
	}
}

func TestPeakPower(t *testing.T) {
	if len(plugColours) != graph.Separate {
		t.Errorf("%d colours for %d plugs", len(plugColours), graph.Separate)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// Both use 100 W in each half hour yesterday, apart from 10 minutes at another
	// time.
	y, m, d := time.Now().Date()
	start := time.Date(y, m, d-1, 0, 0, 0, 0, time.Local)
	for i := range 24 * 60 {
		for n, mac := range []string{"a", "b"} {
			watts := 100
			if i%30/10 == n {
				watts = 1000 * (n + 1)
			}
			r := store.Minute{Start: start.Add(time.Duration(i) * time.Minute), Samples: 1, PowerAvgMilliwatts: watts * 1000, TodayWh: new(0)}
			if err := db.Save(t.Context(), store.Device{MAC: mac, Name: "Plug " + mac}, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := guitest.New(960, 680)
	g := NewGraphs(h.App, db)
	g.view.Range = graph.LastWeek
	h.SetContent(g.Widget())
	g.SetActive(true)
	h.Step()
	noon := start.Add(12 * time.Hour)
	hover := func() {
		t.Helper()
		h.MoveMouse(2, 2)
		b := g.powerChart.Widget().Bounds()
		name := noon.Format("Mon 2 Jan 15:04") + " to 12:30"
		for x := b.X; x < b.X+b.W; x++ {
			if h.MoveMouse(x, b.Center().Y).Step(); h.Frame().HasText(name) {
				inside(t, h, 960)
				return
			}
		}
		t.Fatalf("no point named %q", name)
	}
	hover()
	wantTexts(t, h, "400.0 W average, peak 1000.0 W", "733.3 W average, peak 2000.0 W", "Total", "1133.3 W")

	h.MoveMouse(2, 2)
	choose(t, h, "Average power (W)", "Peak power (W)") // which needs no prices
	wantTexts(t, h, "Peak power (W)", "2000")
	hover()
	wantTexts(t, h, "peak 1000.0 W, average 400.0 W", "peak 2000.0 W, average 733.3 W")
	if h.Frame().HasText("Total") {
		t.Error("the peaks are added up")
	}
	h.MoveMouse(2, 2)
	choose(t, h, "All plugs", "Combined")
	hover()
	wantTexts(t, h, "peak 2100.0 W, average 1133.3 W")
	h.MoveMouse(2, 2)
	choose(t, h, "Peak power (W)", "Average power (W)")
	hover()
	wantTexts(t, h, "1133.3 W average, peak 2100.0 W")
}
