package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/zalando/go-keyring"

	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/plug"
)

// click clicks the first thing drawn with the given text.
func (a *testApp) click(text string) {
	a.t.Helper()
	for _, op := range a.h.Step().OpsOfKind(guitest.OpDrawText) {
		if op.Text == text {
			a.h.Click(op.A.X+2, op.A.Y+2)
			a.h.Step()
			return
		}
	}
	a.t.Fatalf("%q is not shown; texts = %q", text, a.h.Frame().Texts())
}

// logIn fills in and saves the login form.
func (a *testApp) logIn(username, password string) {
	a.t.Helper()
	a.click("Email")
	a.h.TypeText(username).Step()
	a.click("Password")
	a.h.TypeText(password).Step()
	a.click("Save")
}

// wantLogin checks which login is saved. It never prints a password.
func wantLogin(t *testing.T, want plug.Credentials) {
	t.Helper()
	if got, err := creds.Load(); err != nil || got != want {
		t.Errorf("the saved login of %q is not the one of %q, error %v", got.Username, want.Username, err)
	}
}

func TestFirstLogin(t *testing.T) {
	a := newTestApp(t, filepath.Join(t.TempDir(), "tapo.db"))
	a.waitFor("Fridge")
	if err := a.finish(); err != nil {
		t.Fatal(err)
	}
	keyring.MockInit() // forgets the login. It never was the real credential store.
	a.window, a.db = nil, nil
	if err := a.open(); err != nil {
		t.Fatal(err)
	}
	a.begin(t.Context(), "")
	a.waitFor("Tapo login")
	if a.h.Frame().HasText("Cancel") {
		t.Error("offers to go back, but there is nothing to go back to")
	}
	if a.unwatch != nil {
		t.Error("the recorder is started without a login")
	}
	a.logIn("me", "first")
	wantLogin(t, plug.Credentials{Username: "me", Password: "first"})
	a.waitFor("Fridge")
}

func TestChangeLogin(t *testing.T) {
	a := newTestApp(t, filepath.Join(t.TempDir(), "tapo.db"))
	a.waitFor("Fridge")
	old := plug.Credentials{Username: "me", Password: "secret"}

	a.click("Change Tapo login")
	a.waitFor("Tapo login")
	a.click("Cancel")
	a.waitFor("Fridge")
	wantLogin(t, old)

	// The recorder has the old login, so it must start again.
	for a.h.Step().TextContaining("Starting the recorder") {
		time.Sleep(20 * time.Millisecond)
	}
	a.click("Change Tapo login")
	a.logIn("me", "second")
	wantLogin(t, plug.Credentials{Username: "me", Password: "second"})
	a.waitFor("Starting the recorder")
	for deadline := time.Now().Add(40 * time.Second); a.h.Step().TextContaining("Starting the recorder"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the recorder did not start again")
		}
	}

	// These win from what is saved, so saving would do nothing.
	t.Setenv("TAPO_USERNAME", "env")
	t.Setenv("TAPO_PASSWORD", "env")
	a.click("Change Tapo login")
	a.logIn("me", "third")
	a.waitFor("TAPO_USERNAME and TAPO_PASSWORD are set")
	t.Setenv("TAPO_USERNAME", "")
	wantLogin(t, plug.Credentials{Username: "me", Password: "second"})
}
