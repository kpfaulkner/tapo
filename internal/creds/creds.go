// Package creds gets the Tapo account credentials from the environment or the
// terminal.
package creds

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/kpfaulkner/tapo/internal/plug"
)

// Get returns the credentials in TAPO_USERNAME and TAPO_PASSWORD, asking for
// whichever is missing if there is a terminal.
func Get() (plug.Credentials, error) {
	c := plug.Credentials{Username: os.Getenv("TAPO_USERNAME"), Password: os.Getenv("TAPO_PASSWORD")}
	if c.Username != "" && c.Password != "" {
		return c, nil
	}
	stdin := int(os.Stdin.Fd())
	if !term.IsTerminal(stdin) {
		return c, errors.New("set TAPO_USERNAME and TAPO_PASSWORD, or run in a terminal to be asked")
	}
	if c.Username == "" {
		fmt.Fprint(os.Stderr, "Tapo account email: ")
		s, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return c, err
		}
		c.Username = strings.TrimSpace(s)
	}
	if c.Password == "" {
		fmt.Fprint(os.Stderr, "Tapo account password: ")
		b, err := term.ReadPassword(stdin)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return c, err
		}
		c.Password = string(b)
	}
	return c, nil
}
