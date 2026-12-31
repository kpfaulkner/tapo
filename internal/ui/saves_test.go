package ui

import (
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// A change that is still being saved when the window closes must not be lost. After
// that, the window has no more steps in which it could go on.
func TestWaitForSaves(t *testing.T) {
	lamp := store.Device{MAC: "a", Name: "Lamp"}
	for name, tt := range map[string]struct {
		open   func(h *guitest.Harness, db *lockable)
		change string // what to click
		saved  func(db *lockable) (bool, error)
	}{
		"prices": {func(h *guitest.Harness, db *lockable) {
			showPrices(h.App, db, func() {})
			click(t, h, "0.25")
			h.TypeText("0.3").Step()
			choose(t, h, "a calendar month", "1 month")
			choose(t, h, "1 month", "a calendar month")
		}, "Save", func(db *lockable) (bool, error) {
			b, err := db.Prices(t.Context())
			return len(b) == 1, err
		}},
		"icon": {func(h *guitest.Harness, db *lockable) {
			w := NewWindow(h.App, Options{Source: db, Icon: true})
			h.SetContent(w.Widget())
			w.Show(recorder.Snapshot{Read: true, Icon: store.Icon{Shown: true, Hinted: true}})
		}, "Show an icon beside the clock", func(db *lockable) (bool, error) {
			i, err := db.Icon(t.Context())
			return !i.Shown, err
		}},
		"backup": {func(h *guitest.Harness, db *lockable) {
			h.SetContent(NewData(h.App, db, &Restorer{}).Widget())
		}, "Back up every day", func(db *lockable) (bool, error) {
			b, err := db.Backup(t.Context())
			return !b.Enabled, err
		}},
		"alerts": {func(h *guitest.Harness, db *lockable) {
			a := NewAlerts(h.App, db, nil)
			h.SetContent(a.Widget())
			a.SetActive(true)
		}, "Send a test", func(db *lockable) (bool, error) {
			s, err := db.AlertState(t.Context())
			return s.Test, err
		}},
		"rule": {func(h *guitest.Harness, db *lockable) {
			showRule(h.App, db, alert.Rule{Enabled: true}, []store.Device{lamp}, func() {})
		}, "Save", func(db *lockable) (bool, error) {
			r, err := db.Rules(t.Context())
			return len(r) == 1, err
		}},
		"note": {func(h *guitest.Harness, db *lockable) {
			h.SetContent(newBox(ui.VBox(0))) // a dialog needs something behind it
			openNote(h.App, db, []store.Device{lamp}, store.Note{At: time.Now().Add(-time.Hour), Text: "Holiday"}, func() {})
		}, "Save", func(db *lockable) (bool, error) {
			n, err := db.Notes(t.Context())
			return len(n) == 1, err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			db := openLockable(t)
			h := guitest.New(1200, 800)
			tt.open(h, db)
			h.Step()
			h.HoldAsync(true)
			db.exec("BEGIN IMMEDIATE")
			click(t, h, tt.change)
			h.Step()
			if saved, err := tt.saved(db); err != nil || saved {
				t.Fatalf("saved %t while locked, error %v", saved, err)
			}
			unlocked := make(chan struct{})
			go func() {
				defer close(unlocked)
				time.Sleep(200 * time.Millisecond)
				_, _ = db.other.Exec("ROLLBACK")
			}()
			WaitForSaves()
			if saved, err := tt.saved(db); err != nil || !saved {
				t.Errorf("saved %t, error %v", saved, err)
			}
			<-unlocked
			h.HoldAsync(false)
			h.Step()
		})
	}
}
