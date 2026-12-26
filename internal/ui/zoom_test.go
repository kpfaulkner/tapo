package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestZoomAndMove(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now()
	y, m, d := now.Date()
	// 60 W all day, 10 days ago and since the day before yesterday.
	for _, ago := range []int{10, 2, 1, 0} {
		for minute := range 24 * 60 {
			at := time.Date(y, m, d-ago, 0, minute, 0, 0, time.Local)
			if minute%10 > 0 && minute < 24*60-1 || at.After(now) {
				continue // often enough to not be a gap
			}
			r := store.Minute{Start: at, Samples: 1, PowerAvgMilliwatts: 60_000, TodayWh: new(minute + 1)}
			if err := db.Save(t.Context(), store.Device{MAC: "a", Name: "Lamp"}, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := guitest.New(1100, 760)
	g := NewGraphs(h.App, db)
	g.view.Range = graph.LastWeek
	h.SetContent(g.Widget())
	g.SetActive(true)
	wantTexts(t, h, "Average power", "Energy used", "Power now")
	enabled := func(earlier, later, back, reset bool) {
		t.Helper()
		h.Step()
		got := [4]bool{g.earlier.Enabled(), g.later.Enabled(), g.back.Enabled(), g.reset.Enabled()}
		if want := [4]bool{earlier, later, back, reset}; got != want {
			t.Errorf("earlier, later, back and reset enabled: %v, want %v", got, want)
		}
	}
	enabled(true, false, false, false)

	// Drag within yesterday's bar.
	b := g.barChart.Widget().Bounds()
	h.Step()
	right := b.X + b.W
	slot := (b.W - 40) / 7 // roughly, as the axis labels take some room
	h.MoveMouse(right-1.6*slot, b.Center().Y).PressMouse(render.MouseLeft).Step()
	h.MoveMouse(right-1.4*slot, b.Center().Y).Step()
	before := g.data.First
	g.data.First = time.Time{} // shows whether data is replaced
	g.Refresh()
	h.Step()
	if !g.data.First.IsZero() || !g.missed {
		t.Error("the graph changed during a drag")
	}
	g.data.First = before
	h.ReleaseMouse(render.MouseLeft).Step()
	yesterday := time.Date(y, m, d-1, 0, 0, 0, 0, time.Local)
	wantTexts(t, h, yesterday.Format("Mon 2 Jan 2006"), "Average power", "60.0 W", "Energy used", "1.440 kWh")
	if h.Frame().HasText("Power now") || h.Frame().HasText("Cost") {
		t.Errorf("texts %q", h.Frame().Texts())
	}
	if g.data.BarStep != time.Hour || len(g.bars) < 23 {
		t.Errorf("%d bars of %v", len(g.bars), g.data.BarStep)
	}
	enabled(true, true, true, true)

	click(t, h, "Earlier")
	wantTexts(t, h, yesterday.AddDate(0, 0, -1).Format("Mon 2 Jan 2006"))
	click(t, h, "Earlier")
	wantTexts(t, h, "No readings in this period", noValue)
	click(t, h, "Back")
	click(t, h, "Back")
	wantTexts(t, h, yesterday.Format("Mon 2 Jan 2006"))
	click(t, h, "Later")
	wantTexts(t, h, now.Format("Mon 2 Jan 2006"))
	enabled(true, false, true, true)
	click(t, h, "Reset")
	wantTexts(t, h, "Power now")
	enabled(true, false, false, false)

	click(t, h, "Earlier")
	enabled(false, true, true, true) // the first reading is in there
	click(t, h, "Later")
	wantTexts(t, h, "Power now")
	enabled(true, false, true, false)

	choose(t, h, "Last 24 hours", "Today") // the dropdown was made before the test chose 7 days
	wantTexts(t, h, "Power now", now.Format("Mon 2 Jan 2006"))
	enabled(true, false, false, false)
	choose(t, h, "Today", "Yesterday")
	wantTexts(t, h, "Average power", "1.440 kWh", yesterday.Format("Mon 2 Jan 2006"))
	if h.Frame().HasText("Power now") {
		t.Error("the power now is shown for yesterday")
	}
	enabled(true, true, false, false)
	inside(t, h, 1100)
	click(t, h, "Later")
	wantTexts(t, h, now.Format("Mon 2 Jan 2006"))
	enabled(true, false, true, true)
	click(t, h, "Earlier")
	enabled(true, true, true, false)
}

func TestFormatTimes(t *testing.T) {
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	for _, tt := range []struct {
		from, to         time.Time
		want, wantLength string
	}{
		{at(24, 16, 0), at(24, 18, 30), "Thu 24 Dec 2026, 16:00 to 18:30", "2 h 30 min"},
		{at(24, 23, 10), at(25, 0, 0), "Thu 24 Dec 2026, 23:10 to 00:00", "50 min"},
		{at(24, 0, 0), at(25, 0, 0), "Thu 24 Dec 2026", "24 h"},
		{at(18, 0, 0), at(25, 0, 0), "Fri 18 Dec 2026 to Thu 24 Dec 2026", "7 days"},
		{at(23, 15, 0), at(24, 15, 0), "Wed 23 Dec 2026 15:00 to Thu 24 Dec 2026 15:00", "24 h"},
	} {
		if got, length := formatTimes(tt.from, tt.to), formatLength(tt.to.Sub(tt.from)); got != tt.want || length != tt.wantLength {
			t.Errorf("got %q (%s), want %q (%s)", got, length, tt.want, tt.wantLength)
		}
	}
}
