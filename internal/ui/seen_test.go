package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Alerts only count as seen while someone can be looking at them.
func TestAlertsAreSeenWithFocus(t *testing.T) {
	db := openStore(t)
	h := guitest.New(1100, 760)
	w := NewWindow(h.App, Options{Source: db})
	h.SetContent(w.Widget())
	unseen := func() int {
		t.Helper()
		s, err := db.AlertState(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		w.Show(recorder.Snapshot{Read: true, Alerts: s}) // backups are off, and none was made
		h.Step()
		h.Step()
		if s, err = db.AlertState(t.Context()); err != nil {
			t.Fatal(err)
		}
		return s.Unseen
	}
	save := func() {
		t.Helper()
		if err := db.SaveAlert(t.Context(), store.Alert{At: time.Now(), Title: "Freezer", Text: "Can't be reached"}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if n := unseen(); n != 1 {
		t.Errorf("%d unseen on another tab", n)
	}
	wantTexts(t, h, "1 new alert. See the Alerts tab.")
	h.SetWindowFocused(false)
	click(t, h, "Alerts")
	h.SetWindowFocused(false)
	save()
	if n := unseen(); n != 2 || !h.Step().HasText("Freezer") {
		t.Errorf("%d unseen behind another window, texts %q", n, h.Frame().Texts())
	}
	h.SetWindowFocused(true)
	if n := unseen(); n != 0 {
		t.Errorf("%d unseen when it is back in front", n)
	}
}

// A plug that was not used in either period doesn't hide the percentages.
func TestSumIgnoresRetiredPlugs(t *testing.T) {
	known := func(mac string, hours int, complete bool) graph.Series {
		s := graph.Series{Known: time.Duration(hours) * time.Hour, Complete: complete}
		s.Device.MAC = mac
		return s
	}
	g := &Graphs{choice: combined}
	now := graph.Data{Plugs: []graph.Series{known("a", 24, true), known("old", 0, false)}}
	before := graph.Data{Plugs: []graph.Series{known("a", 24, true), known("old", 0, false)}}
	if !g.sum(now, before).complete || !g.sum(before, now).complete {
		t.Error("a retired plug counts as a gap")
	}
	before.Plugs[1] = known("old", 24, true)
	if g.sum(now, before).complete {
		t.Error("a plug that is missing in one period doesn't count as a gap")
	}
}

// Only one backup can be prepared at a time.
func TestOneRestoreAtATime(t *testing.T) {
	prepared := 0
	r := &Restorer{busy: true, Prepare: func(context.Context, string) (store.Info, error) { prepared++; return store.Info{}, nil }}
	h := guitest.New(1100, 760)
	h.SetContent(newBox(nil))
	before := len(h.Step().Texts())
	r.ask(h.App, t.TempDir(), func(string) {})
	if after := len(h.Step().Texts()); after != before || prepared != 0 {
		t.Error("another backup can be chosen while one is being checked")
	}
}
