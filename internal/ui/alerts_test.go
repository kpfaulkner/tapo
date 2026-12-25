package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestAlertsTab(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	now := time.Now().Truncate(time.Minute)
	for i := range 300 {
		watts := 90
		if i < 48 {
			watts = 2
		}
		if err := db.Save(ctx, store.Device{MAC: "f", Name: "Fridge"}, store.Minute{
			Start: now.Add(time.Duration(i-300) * time.Minute), Samples: 1, PowerAvgMilliwatts: watts * 1000}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Save(ctx, store.Device{MAC: "h", Name: "Heater"}, store.Minute{Start: now, Samples: 1}); err != nil {
		t.Fatal(err)
	}
	h := guitest.New(1100, 760)
	w := NewWindow(h.App, Options{Source: db})
	h.SetContent(w.Widget())
	show := func() {
		t.Helper()
		s, err := db.AlertState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		w.Show(recorder.Snapshot{Read: true, Alerts: s, Backup: store.Backup{Enabled: true}})
		h.Step()
	}
	rules := func() []alert.Rule {
		t.Helper()
		rules, err := db.Rules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rules
	}

	click(t, h, "Alerts")
	h.Step()
	click(t, h, "Add...")
	h.Step()
	wantTexts(t, h, "Add a rule", "Fridge", "Stays below",
		"In the last 7 days this would not have alerted. The longest time below 10 W was 48 minutes.")
	click(t, h, "3") // hours
	h.TypeKey(render.KeyBackspace)
	h.TypeKey(render.KeyDelete)
	h.Step()
	wantTexts(t, h, "Enter how long, from 1 minute to 7 days (168 hours), as a whole number.")
	click(t, h, "Save")
	h.Step()
	if len(rules()) != 0 {
		t.Fatal("saved without a time")
	}
	h.TypeKey(render.KeyEscape)
	choose(t, h, "hours", "minutes")
	click(t, h, "10")
	h.TypeKey(render.KeyTab)
	h.TypeText("40").Step()
	at := now.Add(-300 * time.Minute).Add(40 * time.Minute)
	wantTexts(t, h, "In the last 7 days this would have alerted once on "+at.Format("Mon 2 Jan at 15:04")+".")
	click(t, h, "Save")
	h.Step()
	wantTexts(t, h, "Stays below 10 W for 40 minutes", "Yes")

	click(t, h, "Stays below 10 W for 40 minutes")
	click(t, h, "Switch on or off")
	h.Step()
	wantTexts(t, h, "No")
	click(t, h, "Change...")
	h.Step()
	wantTexts(t, h, "Change a rule", "40", "minutes")
	choose(t, h, "Stays below", "Can't be reached")
	h.Step()
	choose(t, h, "Fridge", "All plugs")
	click(t, h, "Save")
	h.Step()
	wantTexts(t, h, "Can't be reached for 1 hour", "All plugs")
	if r := rules(); len(r) != 1 || r[0].MAC != "" || r[0].Kind != alert.Unreachable || r[0].Milliwatts != 0 || r[0].Enabled {
		t.Errorf("got %+v", r)
	}

	click(t, h, "Send a test")
	h.Step()
	show()
	wantTexts(t, h, "Sending...")
	if err := db.Notified(ctx, "No notifications: refused"); err != nil {
		t.Fatal(err)
	}
	show()
	wantTexts(t, h, "No notifications: refused")

	click(t, h, "Plugs")
	for range 2 {
		if err := db.SaveAlert(ctx, store.Alert{MAC: "f", At: now, Title: "Fridge", Text: "Below 10 W for 3 hours."}); err != nil {
			t.Fatal(err)
		}
	}
	show()
	show()
	wantTexts(t, h, "2 new alerts. See the Alerts tab.")
	click(t, h, "Alerts")
	h.Step()
	wantTexts(t, h, "Below 10 W for 3 hours.", now.Format("Mon 2 Jan 15:04"))
	click(t, h, "Plugs")
	show()
	if h.Frame().HasText("2 new alerts. See the Alerts tab.") {
		t.Error("the alerts are still new")
	}

	click(t, h, "Alerts")
	h.Step()
	click(t, h, "Can't be reached for 1 hour")
	click(t, h, "Delete")
	h.Step()
	h.TypeKey(render.KeyEnter)
	h.Step()
	h.Step()
	if len(rules()) != 0 {
		t.Error("not deleted")
	}
}
