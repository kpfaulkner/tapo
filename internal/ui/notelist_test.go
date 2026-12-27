package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

func (b *broken) Notes(ctx context.Context) ([]store.Note, error) {
	if b.err != nil {
		return nil, b.err
	}
	return b.Store.Notes(ctx)
}

func TestNoteList(t *testing.T) {
	db := openBroken(t)
	h := guitest.New(960, 680)
	w := NewWindow(h.App, Options{Source: db})
	h.SetContent(w.Widget())
	click(t, h, "Notes")
	wantTexts(t, h, "There are no notes yet. Click a line in the Graphs tab to add one.")
	click(t, h, "Show in graph") // disabled
	if w.tabs.Selected() != 2 {
		t.Error("left the tab without a note")
	}

	now := time.Now()
	y, m, d := now.Date()
	noon := time.Date(y, m, d-3, 12, 0, 0, 0, time.Local)
	for mac, name := range map[string]string{"a": "Fridge", "b": "Heater"} {
		for i := range 60 {
			if err := db.Save(t.Context(), store.Device{MAC: mac, Name: name},
				store.Minute{Start: noon.Add(time.Duration(i) * time.Minute), Samples: 1, PowerAvgMilliwatts: 50_000, TodayWh: new(i)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	long := "Defrosting " + strings.Repeat("slowly ", 20) + "done"
	for _, n := range []store.Note{{MAC: "a", At: noon.Add(10 * time.Minute), Text: long}, {MAC: "b", At: noon.Add(30 * time.Minute), Text: "guests"},
		{At: noon.Add(-time.Hour), Text: "power cut"}, {MAC: "gone", At: noon, Text: "old plug"}} {
		if err := db.SaveNote(t.Context(), n); err != nil {
			t.Fatal(err)
		}
	}
	click(t, h, "Graphs")
	click(t, h, "Notes")
	wantTexts(t, h, "4 notes", "Fridge", "Heater", allPlugsName, "gone")
	texts := func() (out []string) {
		for _, n := range w.notes.found {
			out = append(out, strings.Fields(n.Text)[0])
		}
		return out
	}
	if want := []string{"guests", "Defrosting", "old", "power"}; !slices.Equal(texts(), want) {
		t.Errorf("order %q, want %q", texts(), want)
	}
	for search, want := range map[string][]string{
		"":                                   {"guests", "Defrosting", "old", "power"},
		"  GUEST ":                           {"guests"},
		"slowly fridge":                      {"Defrosting"}, // in the text and the plug
		noon.Format("2 Jan 2006") + " 11:00": {"power"},
		"heater slowly":                      nil,
	} {
		w.notes.search.SetText(search)
		h.Step()
		if !slices.Equal(texts(), want) {
			t.Errorf("%q finds %q, want %q", search, texts(), want)
		}
	}

	// A long note is shown in full once it is selected.
	w.notes.search.SetText("fridge")
	wantTexts(t, h, "1 of 4 notes")
	click(t, h, "Fridge")
	h.Step()
	if !strings.HasSuffix(w.notes.whole.Text(), "done") || !strings.Contains(w.notes.whole.Text(), "\n") {
		t.Errorf("shows %q", w.notes.whole.Text())
	}
	// Changing it keeps the search.
	click(t, h, "Change or delete...")
	wantTexts(t, h, "Change a note")
	h.TypeText(" at last").Step()
	h.TypeKey(render.KeyEnter)
	h.Step()
	if len(w.notes.found) != 1 || !strings.HasSuffix(w.notes.found[0].Text, "at last") {
		t.Errorf("found %+v", w.notes.found)
	}

	// The graph must show the plug of the note, whatever was chosen before.
	w.graphs.choice, w.graphs.compare = "b", graph.DayBack
	w.graphs.hidden["a"] = true
	click(t, h, "Show in graph")
	h.Step()
	g := w.graphs
	at := noon.Add(10 * time.Minute)
	if w.tabs.Selected() != 1 || g.choice != "a" || g.hidden["a"] || g.compares() {
		t.Errorf("tab %d, plug %q, hidden %v", w.tabs.Selected(), g.choice, g.hidden)
	}
	if g.shown.From.After(at.Add(-time.Hour)) || g.shown.To.Before(at.Add(time.Hour)) || g.shown.To.Sub(g.shown.From) > 6*time.Hour {
		t.Errorf("shows %v to %v", g.shown.From, g.shown.To)
	}
	if !slices.ContainsFunc(g.marked, func(n store.Note) bool { return n.At.Equal(at) }) || !g.back.Enabled() {
		t.Errorf("marks %+v", g.marks)
	}

	db.err = errDisk
	click(t, h, "Notes")
	wantTexts(t, h, "Could not read the notes: disk error")
}
