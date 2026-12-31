package ui

import (
	"errors"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// click clicks the first thing drawn with the given text.
func click(t *testing.T, h *guitest.Harness, text string) {
	t.Helper()
	for _, op := range h.Step().OpsOfKind(guitest.OpDrawText) {
		if op.Text == text {
			h.Click(op.A.X+2, op.A.Y+2)
			return
		}
	}
	t.Fatalf("%q not drawn; texts = %q", text, h.Frame().Texts())
}

func TestWindow(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h := guitest.New(1200, 600)
	var kept []bool
	var keepErr error
	logins := 0
	w := NewWindow(h.App, Options{Source: db, Note: "Simulated plugs",
		SetKeep: func(on bool) error { kept = append(kept, on); return keepErr },
		Login:   func() { logins++ }})
	h.SetContent(w.Widget())

	lamp := status("1", "Lamp", 7400, 120)
	w.Show(recorder.Snapshot{Plugs: []monitor.Status{lamp}})
	wantTexts(t, h, "Lamp", "Simulated plugs")
	w.Show(recorder.Snapshot{Plugs: []monitor.Status{lamp}, Message: "Starting the recorder..."})
	wantTexts(t, h, "Starting the recorder...")

	const keep = "Keep recording when this window is closed"
	click(t, h, keep)
	keepErr = errors.New("access denied")
	click(t, h, keep) // fails, so it stays on
	click(t, h, keep)
	if !slices.Equal(kept, []bool{true, false, false}) {
		t.Errorf("checkbox gave %v, want on, off, off", kept)
	}
	w.Show(recorder.Snapshot{})
	wantTexts(t, h, "Could not change that: access denied")
	click(t, h, "Change Tapo login")
	if logins != 1 {
		t.Errorf("%d logins", logins)
	}
	click(t, h, "Graphs")
	wantTexts(t, h, "Power now")
}

func TestIconSetting(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h := guitest.New(960, 680) // the size of the real window
	w := NewWindow(h.App, Options{Source: db, SetKeep: func(bool) error { return nil }, Login: func() {}, Icon: true,
		Version: "27cc660+"})
	h.SetContent(w.Widget())
	state := func() store.Icon {
		t.Helper()
		i, err := db.Icon(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	show := func() {
		t.Helper()
		b, err := db.Backup(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		b.LastAt = time.Now() // as if it was made
		w.Show(recorder.Snapshot{Read: true, Backup: b, Icon: state()})
	}
	const box = "Show an icon beside the clock"
	if h.Step().HasText(iconHint) {
		t.Error("hint before the setting is known")
	}
	show()
	wantTexts(t, h, box, iconHint, "Change Tapo login", "27cc660+")
	for _, op := range h.Frame().OpsOfKind(guitest.OpDrawText) {
		if end := op.A.X + h.App.Theme().Font.Measure(op.Text).W; end > 960 {
			t.Errorf("%q ends at %.0f, outside the window", op.Text, end)
		}
	}
	click(t, h, "OK")
	show()
	if h.Step().HasText(iconHint) || !state().Hinted {
		t.Error("the hint stays")
	}
	click(t, h, box)
	show()
	if state().Shown || w.icon.checkbox.IsChecked() || !state().Hinted {
		t.Errorf("after switching it off: %+v", state())
	}
	click(t, h, box)
	show()
	if !state().Shown || !w.icon.checkbox.IsChecked() {
		t.Errorf("after switching it on: %+v", state())
	}

	_ = db.Close()
	click(t, h, box)
	h.Step()
	if !w.icon.checkbox.IsChecked() {
		t.Error("it looks switched off, but was not saved")
	}
	w.Show(recorder.Snapshot{})
	if !h.Step().TextContaining("Could not change that: ") {
		t.Errorf("no problem shown; texts = %q", h.Frame().Texts())
	}
}

func TestNoIconSetting(t *testing.T) {
	h := guitest.New(960, 680)
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h.SetContent(NewWindow(h.App, Options{Source: db}).Widget())
	if h.Step().TextContaining("beside the clock") {
		t.Error("the choice shows on a system without the icon")
	}
}

func TestLogin(t *testing.T) {
	h := guitest.New(600, 400)
	var got plug.Credentials
	h.SetContent(NewLogin(h.App, "Saved login was rejected", func(c plug.Credentials) error {
		got = c
		return errors.New("store is locked")
	}, func() { t.Error("closed without saving") }, nil))
	wantTexts(t, h, "Saved login was rejected")
	click(t, h, "Save")
	wantTexts(t, h, "Enter both the email and the password.")

	click(t, h, "Email")
	h.TypeText(" me@example.com ").Step()
	h.TypeKey(render.KeyEnter) // moves to the password
	h.TypeText("Secret").Step()
	if h.Frame().HasText("Secret") {
		t.Error("the password is readable")
	}
	h.TypeKey(render.KeyEnter)
	if want := (plug.Credentials{Username: "me@example.com", Password: "Secret"}); got != want {
		t.Errorf("got username %q and a password of %d characters", got.Username, len(got.Password))
	}
	wantTexts(t, h, "store is locked")
}

// Saving the login can take seconds, in which the window must go on.
func TestLoginSavesInTheBackground(t *testing.T) {
	h := guitest.New(600, 400)
	release := make(chan error)
	var tries atomic.Int32
	saved, cancelled := 0, 0
	h.SetContent(NewLogin(h.App, "", func(plug.Credentials) error {
		tries.Add(1)
		return <-release
	}, func() { saved++ }, func() { cancelled++ }))
	click(t, h, "Email")
	h.TypeText("me@example.com").Step()
	click(t, h, "Password")
	h.TypeText("Secret").Step()
	for try, problem := range []error{errors.New("store is locked"), nil} {
		h.HoldAsync(true)
		click(t, h, "Save")
		wantTexts(t, h, "Saving...")
		click(t, h, "Save") // neither does anything now
		click(t, h, "Cancel")
		h.TypeKey(render.KeyEnter)
		h.Step()
		if saved+cancelled > 0 {
			t.Errorf("closed while saving: saved %d times, cancelled %d times", saved, cancelled)
		}
		release <- problem
		h.HoldAsync(false)
		h.Step()
		if n := int(tries.Load()); n != try+1 {
			t.Errorf("saved %d times, want %d", n, try+1)
		}
		if problem != nil {
			wantTexts(t, h, problem.Error())
		}
	}
	if saved != 1 || cancelled != 0 {
		t.Errorf("saved %d times and cancelled %d times, want 1 and 0", saved, cancelled)
	}
}
