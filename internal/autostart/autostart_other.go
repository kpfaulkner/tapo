//go:build !windows && !darwin

package autostart

import "errors"

// Supported says whether this system can start programs at login.
const Supported = false

var errUnsupported = errors.New("starting at login is only supported on Windows and macOS")

// Get returns nil, as nothing can be stored.
func Get(string) ([]string, error) { return nil, nil }

// Set always fails.
func Set(string, []string) error { return errUnsupported }

// Remove does nothing.
func Remove(string) error { return nil }
