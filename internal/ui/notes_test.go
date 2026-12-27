package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/chart"
	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

func (b *broken) SaveNote(ctx context.Context, n store.Note) error {
	if b.err != nil {
		return b.err
	}
	return b.Store.SaveNote(ctx, n)
}

func TestNotes(t *testing.T) {
	db := openBroken(t)
	now := time.Now().Truncate(time.Minute)
	for i := range 40 {
		at := now.Add(time.Duration(i-40) * time.Minute)
		for n, mac := range []string{"a", "b"} { // the first plug saved is the first line
			watts := []int{10, 100}[n]
			if err := db.Save(t.Context(), store.Device{MAC: mac, Name: "Plug " + mac},
				store.Minute{Start: at, Samples: 1, PowerAvgMilliwatts: watts * 1000, TodayWh: new(i)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := guitest.New(1100, 800)
	g := NewGraphs(h.App, db)
	g.view.Range = graph.LastHour
	h.SetContent(g.Widget())
	g.SetActive(true)
	h.Step()

	// clickAt clicks a part of the way into the power graph. The lower plug is near
	// the bottom.
	clickAt := func(x, y float64) {
		t.Helper()
		b := g.powerChart.Widget().Bounds()
		h.Click(b.X+x*b.W, b.Y+y*b.H)
		h.Step()
	}
	notes := func() []store.Note {
		t.Helper()
		n, err := db.Notes(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	clickAt(0.7, 0.75)
	wantTexts(t, h, "Add a note", "Plug a", now.Format(time.DateOnly))
	if h.Frame().HasText("Delete") {
		t.Error("a new note can be deleted")
	}
	click(t, h, "Save")
	wantTexts(t, h, "Write something first.")
	// The field for the text has the focus.
	h.TypeText("kettle  on").Step()
	db.err = errDisk
	h.TypeKey(render.KeyEnter)
	wantTexts(t, h, "Could not save: disk error", "Add a note")
	db.err = nil
	click(t, h, "Save")
	h.Step()
	if h.Step().HasText("Add a note") {
		t.Error("still open")
	}
	n := notes()
	if len(n) != 1 || n[0].MAC != "a" || n[0].Text != "kettle on" || now.Sub(n[0].At) < 10*time.Minute || now.Sub(n[0].At) > 25*time.Minute {
		t.Fatalf("saved %+v at %v", n, now)
	}
	if len(g.marks) != 1 || g.marks[0].Series != 0 || g.marks[0].Text != n[0].At.Format("15:04")+" Plug a: kettle on" {
		t.Errorf("marks %+v", g.marks)
	}

	// A click on the note changes it.
	clickAt(0.7, 0.75)
	wantTexts(t, h, "Change a note", "kettle on")
	choose(t, h, "Plug a", allPlugsName)
	h.TypeText(" and off").Step()
	click(t, h, "Cancel")
	if h.Step(); notes()[0] != n[0] {
		t.Error("Cancel saved it")
	}
	clickAt(0.7, 0.75)
	click(t, h, "Delete")
	if h.Step(); len(notes()) != 0 || len(g.marks) != 0 {
		t.Errorf("left: %+v, %+v", notes(), g.marks)
	}

	// Several at one point are offered in a menu.
	clickAt(0.7, 0.75)
	h.TypeText("first").Step()
	h.TypeKey(render.KeyEnter)
	h.Step()
	second := notes()[0]
	second.ID, second.Text = 0, "second"
	if err := db.SaveNote(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	g.Refresh()
	h.Step()
	clickAt(0.7, 0.75)
	wantTexts(t, h, "Add a note")
	click(t, h, second.At.Format("15:04")+" second")
	wantTexts(t, h, "Change a note", "second")
	h.TypeKey(render.KeyEscape)

	// With all plugs added up, a new note is about all of them.
	g.choice = combined
	g.draw()
	h.Step()
	clickAt(0.9, 0.5)
	wantTexts(t, h, "Add a note", allPlugsName)
	h.TypeText("power cut").Step()
	h.TypeKey(render.KeyEnter)
	h.Step()
	if n := notes(); len(n) != 3 || n[2].MAC != "" || len(g.marks) != 3 {
		t.Errorf("notes %+v, marks %+v", n, g.marks)
	}
}

// Which notes show depends on what the lines are.
func TestWhereNotesShow(t *testing.T) {
	start := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	points := func(from time.Time) []graph.Point {
		out := make([]graph.Point, 4)
		for i := range out {
			out[i].Start = from.Add(time.Duration(i) * 30 * time.Minute)
		}
		return out
	}
	g := NewGraphs(guitest.New(800, 600).App, nil)
	g.data = graph.Data{Step: 30 * time.Minute}
	for i := range 10 {
		mac := fmt.Sprint(i)
		g.data.Plugs = append(g.data.Plugs, graph.Series{Device: store.Device{MAC: mac, Name: "P" + mac}})
		g.devices = append(g.devices, g.data.Plugs[i].Device)
	}
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	g.notes = []store.Note{{MAC: "0", At: at(-1), Text: "before"}, {MAC: "0", At: at(29), Text: "x"},
		{MAC: "9", At: at(30), Text: "y"}, {At: at(119), Text: "all"}, {MAC: "0", At: at(120), Text: "after"}}
	earlier := points(start.Add(-2 * time.Hour))
	for _, tt := range []struct {
		name, choice string
		lines        []noteLine
		want         []string
	}{
		{"all plugs", allPlugs, []noteLine{{points(start), "0"}, {points(start), otherPlugs}},
			[]string{"0/0 10:29 P0: x", "1/1 10:30 P9: y", "-1/3 11:59 All plugs: all"}},
		{"one hidden", allPlugs, []noteLine{{points(start), otherPlugs}}, []string{"0/1 10:30 P9: y", "-1/3 11:59 All plugs: all"}},
		{"none shown", allPlugs, nil, nil},
		{"combined", combined, []noteLine{{points(start), ""}},
			[]string{"0/0 10:29 P0: x", "0/1 10:30 P9: y", "0/3 11:59 All plugs: all"}},
		{"one plug", "0", []noteLine{{points(start), "0"}}, []string{"0/0 10:29 x", "0/3 11:59 All plugs: all"}},
		{"compared", "0", []noteLine{{earlier, "0"}, {points(start), "0"}},
			[]string{"0/3 09:59 before", "1/0 10:29 x", "1/3 11:59 All plugs: all"}},
	} {
		g.choice = tt.choice
		// The chart needs lines for the marks.
		var series []chart.Series
		for range tt.lines {
			series = append(series, chart.Series{Values: make([]chart.Value, 4)})
		}
		g.powerChart.Show(make([]chart.Slot, 4), series, nil, "")
		g.showNotes(tt.lines...)
		var got []string
		for _, m := range g.marks {
			got = append(got, fmt.Sprintf("%d/%d %s", m.Series, m.Slot, m.Text))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}

	g.noteLines = []noteLine{{points(start), "0"}, {points(start), otherPlugs}}
	for series, want := range map[int]string{-1: "", 0: "0", 1: "8"} {
		if n := g.newNote(series, 2); n.MAC != want {
			t.Errorf("a click on line %d is about %q, want %q", series, n.MAC, want)
		}
	}
	g.noteLines = []noteLine{{points(time.Now().Add(time.Hour)), "0"}}
	if n := g.newNote(0, 2); n.At.After(time.Now()) {
		t.Errorf("a click on a time to come gives %v", n.At)
	}
}

func TestNoteForm(t *testing.T) {
	h := guitest.New(800, 600)
	g := NewGraphs(h.App, nil)
	h.SetContent(g.Widget())
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.Local)
	for _, tt := range []struct {
		date, clock, text, problem string
		want                       time.Time
	}{
		{"2026-01-02", "03:04", "ok", "", at},
		{" 2026-01-02 ", "3:10", strings.Repeat("\u00e9", 200), "", at.Add(6 * time.Minute)},
		{"2026-01-02", "03:04", strings.Repeat("x", 201), "too long", at},
		{"2 Jan", "03:04", "x", "Enter the time", at},
		{"2026-01-02", "25:00", "x", "Enter the time", at},
		{"2999-01-01", "03:04", "x", "still to come", at},
	} {
		f := g.editNote(store.Note{ID: 1, MAC: "gone", At: at})
		f.date.SetText(tt.date)
		f.time.SetText(tt.clock)
		f.text.SetText(tt.text)
		n, err := f.read()
		if (err == nil) != (tt.problem == "") || err != nil && !strings.Contains(err.Error(), tt.problem) || !n.At.Equal(tt.want) || n.MAC != "gone" {
			t.Errorf("%q %q: %+v, %v", tt.date, tt.clock, n, err)
		}
		h.App.Close(f.popup)
	}
}
