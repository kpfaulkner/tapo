package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestOrigin(t *testing.T) {
	for _, tt := range []struct {
		caughtUp, estimated float64
		text, note          string
	}{
		{0, 0.0004, "", ""},
		{0.2, 0, ", of which 0.200 from the plug's history", "0.20 kWh came from the plugs' own history, which is by the hour."},
		{0.2, 0.1, ", of which 0.200 from the plug's history and 0.100 estimated", "0.20 kWh came from the plugs' own history, which is by the hour. " +
			"0.10 kWh was used while nothing was recording, and is spread evenly over that time."},
	} {
		if text, note := originText(tt.caughtUp, tt.estimated), originNote(tt.caughtUp, tt.estimated); text != tt.text || note != tt.note {
			t.Errorf("got %q and %q", text, note)
		}
	}
}

func TestShowsWhereUseIsFrom(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now()
	y, m, d := now.Date()
	day := time.Date(y, m, d-1, 0, 0, 0, 0, now.Location()) // yesterday, which is complete
	for hour, wh := range map[int]int{0: 0, 10: 1000, 14: 5000} {
		if err := db.Save(t.Context(), store.Device{MAC: "a", Name: "Oven"}, store.Minute{Start: day.Add(time.Duration(hour) * time.Hour), Samples: 1, TodayWh: new(wh)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SaveHours(t.Context(), "a", []store.Hour{{Start: day.Add(12 * time.Hour), Wh: 3000, GapWh: 3000, GapMinutes: 60}}); err != nil {
		t.Fatal(err)
	}
	h := guitest.New(1200, 800)
	c := NewCosts(h.App, db, func() {})
	h.SetContent(c.Widget())
	c.period = graph.Yesterday
	c.SetActive(true)
	wantTexts(t, h, "3.00 kWh came from the plugs' own history, which is by the hour. "+
		"2.00 kWh was used while nothing was recording, and is spread evenly over that time.")
}
