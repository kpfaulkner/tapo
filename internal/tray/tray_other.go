//go:build !windows

package tray

import "github.com/kpfaulkner/tapo/internal/traymenu"

// Supported says whether this system can show the icon and notifications.
const Supported = false

// Tray is an icon beside the clock.
type Tray struct{}

// New does nothing on this system.
func New(string, bool, Actions) *Tray { return &Tray{} }

// Show does nothing on this system.
func (*Tray) Show(traymenu.Menu, bool) {}

// Notify does nothing on this system.
func (*Tray) Notify(string, string) error { return nil }

// Close does nothing on this system.
func (*Tray) Close() {}

// ShowWindow does nothing on this system.
func ShowWindow(string) bool { return false }
