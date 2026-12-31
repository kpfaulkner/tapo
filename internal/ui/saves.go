package ui

import (
	"sync"

	"github.com/kpfaulkner/guie/ui"
)

// saves counts the changes that are still being saved. There is one for the whole
// program, as it has one window.
var saves sync.WaitGroup

// saveAsync is app.Async for work that saves something. The program does not end
// before that is done, although done is not called then. So work must save all that
// belongs together, and must not go on for ever.
func saveAsync(app *ui.App, work, done func()) {
	saves.Add(1)
	app.Async(func() {
		defer saves.Done()
		work()
	}, done)
}

// WaitForSaves waits until everything that the user has changed is saved, or has
// failed. The window must have closed, so that nothing more is changed.
func WaitForSaves() { saves.Wait() }
