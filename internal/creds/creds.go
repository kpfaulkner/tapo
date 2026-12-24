// Package creds gets and saves the Tapo account credentials. They are saved in
// the system's credential store: Credential Manager on Windows, and the login
// Keychain on macOS.
package creds

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
	"golang.org/x/term"

	"github.com/kpfaulkner/tapo/internal/plug"
)

// The entry in the credential store.
const service, entry = "tapo-energy-monitor", "account"

// ErrNone means that no credentials are set or saved.
var ErrNone = errors.New("no Tapo login is saved")

// FromEnv returns the credentials in TAPO_USERNAME and TAPO_PASSWORD, and whether
// both are set.
func FromEnv() (plug.Credentials, bool) {
	c := plug.Credentials{Username: os.Getenv("TAPO_USERNAME"), Password: os.Getenv("TAPO_PASSWORD")}
	return c, c.Username != "" && c.Password != ""
}

// Load returns the credentials from the environment, or else the saved ones.
func Load() (plug.Credentials, error) {
	if c, ok := FromEnv(); ok {
		return c, nil
	}
	s, err := keyring.Get(service, entry)
	if errors.Is(err, keyring.ErrNotFound) {
		return plug.Credentials{}, ErrNone
	}
	if err != nil {
		return plug.Credentials{}, fmt.Errorf("read the saved login: %w", err)
	}
	var c plug.Credentials
	if json.Unmarshal([]byte(s), &c) != nil || c.Username == "" || c.Password == "" {
		return plug.Credentials{}, ErrNone
	}
	return c, nil
}

// Save saves the credentials, replacing any saved before.
func Save(c plug.Credentials) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := keyring.Set(service, entry, string(b)); err != nil {
		return fmt.Errorf("save the login: %w", err)
	}
	return nil
}

// Get returns the credentials from Load, or asks for them if there is a
// terminal.
func Get() (plug.Credentials, error) {
	c, err := Load()
	if err == nil {
		return c, nil
	}
	stdin := int(os.Stdin.Fd())
	if !term.IsTerminal(stdin) {
		return c, fmt.Errorf("%w: set TAPO_USERNAME and TAPO_PASSWORD, or run in a terminal to be asked", err)
	}
	fmt.Fprint(os.Stderr, "Tapo account email: ")
	s, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return c, err
	}
	c.Username = strings.TrimSpace(s)
	fmt.Fprint(os.Stderr, "Tapo account password: ")
	b, err := term.ReadPassword(stdin)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return c, err
	}
	c.Password = string(b)
	return c, nil
}
