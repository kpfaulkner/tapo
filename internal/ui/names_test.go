package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

// Plugs with the same name can be told apart wherever they are shown.
func TestPlugsWithTheSameName(t *testing.T) {
	db := openStore(t)
	for _, d := range []store.Device{{MAC: "a", Name: "Heater"}, {MAC: "b", Name: "Heater"}, {MAC: "c", Name: "Lamp"}} {
		m := store.Minute{Start: time.Now().Truncate(time.Minute), Samples: 1, TodayWh: new(1000)}
		if err := db.Save(t.Context(), d, m); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveRule(t.Context(), alert.Rule{MAC: d.MAC, Kind: alert.Below, Milliwatts: 1000, For: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	h := guitest.New(1200, 800)
	w := NewWindow(h.App, Options{Source: db})
	h.SetContent(w.Widget())
	names := []string{"Heater (a)", "Heater (b)", "Lamp"}

	click(t, h, "Costs")
	wantTexts(t, h, names...)
	choose(t, h, "This month", "This bill")
	wantTexts(t, h, names...)

	click(t, h, "Alerts")
	h.Step()
	wantTexts(t, h, names...)
	click(t, h, "Add...")
	h.Step()
	choose(t, h, "Heater (a)", "Heater (b)")
	wantTexts(t, h, "Add a rule")
}

func TestPartlyRecordedPlugWithTheSameName(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	c := graph.Costs{From: from, To: from.AddDate(0, 0, 1), Plugs: []graph.PlugCost{
		{Device: store.Device{MAC: "a", Name: "Heater"}, Known: 24 * time.Hour},
		{Device: store.Device{MAC: "b", Name: "Heater"}, Known: time.Hour}}}
	if got := partlyText(c, c.To); !strings.Contains(got, ": Heater (b) (") {
		t.Errorf("got %q, want it to name Heater (b)", got)
	}
}
