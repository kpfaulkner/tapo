package ui

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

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

func TestLogin(t *testing.T) {
	h := guitest.New(600, 400)
	var got plug.Credentials
	h.SetContent(NewLogin("Saved login was rejected", func(c plug.Credentials) error {
		got = c
		return errors.New("store is locked")
	}, nil))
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
