package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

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
	wantTexts(t, h, "Last day", "All plugs", "No readings in this period")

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
	g.Update(lamp)
	g.Update(fridge)
	g.Refresh()
	wantTexts(t, h, "107.4 W", "0.62 kWh", "18.00 kWh", "200") // 200 W on the axis
	if h.Frame().HasText("No readings in this period") {
		t.Error("charts are empty")
	}

	// Both have the same name, so the address tells them apart.
	h.Click(g.plugs.Bounds().Center().X, g.plugs.Bounds().Center().Y)
	wantTexts(t, h, "Lamp (a)", "Lamp (b)")
	for _, op := range h.Frame().OpsOfKind(guitest.OpDrawText) {
		if op.Text == "Lamp (a)" {
			h.Click(op.A.X+2, op.A.Y+2)
			break
		}
	}
	if g.mac != "a" {
		t.Fatalf("chose %q, want a", g.mac)
	}
	wantTexts(t, h, "Lamp (a)", "7.4 W", "0.12 kWh", "9.00 kWh", "100")
}

func TestGraphsWithoutRecording(t *testing.T) {
	h := guitest.New(1000, 700)
	g := NewGraphs(h.App, nil)
	h.SetContent(g.Widget())
	g.SetActive(true)
	g.Update(status("1", "Lamp", 7400, 120))
	wantTexts(t, h, "7.4 W", "There are no graphs, as readings are not being recorded.")
}
