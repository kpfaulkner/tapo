// Package tray shows an icon beside the Windows clock, and notifications.
package tray

// Actions are called when something happens to the icon. They must not take long.
type Actions struct {
	Open func() // the icon, a notification or Open in the menu was clicked
	// Stop is called when Stop recording was chosen and confirmed. StopNote says
	// what stopping means, to help decide.
	Stop     func()
	StopNote func() string
	Problem  func(error)
}
