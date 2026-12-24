package creds

import (
	"errors"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/kpfaulkner/tapo/internal/plug"
)

func TestSaveAndLoad(t *testing.T) {
	keyring.MockInit() // not the real credential store
	t.Setenv("TAPO_USERNAME", "")
	t.Setenv("TAPO_PASSWORD", "")
	if _, err := Load(); !errors.Is(err, ErrNone) {
		t.Errorf("nothing saved: error %v", err)
	}
	saved := plug.Credentials{Username: "me", Password: `p"ss`}
	if err := Save(saved); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(); err != nil || got != saved {
		t.Errorf("loaded a different login, error %v", err)
	}
	t.Setenv("TAPO_USERNAME", "env")
	t.Setenv("TAPO_PASSWORD", "env")
	if got, err := Load(); err != nil || got.Username != "env" {
		t.Errorf("the environment was not used, error %v", err)
	}
}
