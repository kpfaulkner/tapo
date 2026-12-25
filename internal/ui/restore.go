package ui

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/store"
)

// checkTimeout is generous, as a backup can be on a slow network drive.
const checkTimeout = 10 * time.Minute

// Restorer replaces the database with a backup.
type Restorer struct {
	Folder string // where backups usually are
	// Prepare unpacks and checks a backup. After that either Restore or Discard is
	// called.
	Prepare func(ctx context.Context, path string) (store.Info, error)
	Restore func()
	Discard func()

	busy bool // with a backup that was chosen, as there can only be one
}

// ask lets the user choose a backup and restores it, if they still want to after
// seeing what is in it. status is called with what is going on.
func (r *Restorer) ask(app *ui.App, folder string, status func(string)) {
	if r.busy {
		return
	}
	if folder == "" {
		folder = r.Folder
	}
	if _, err := os.Stat(folder); err != nil {
		folder = "" // the dialog then starts in the home directory
	}
	app.ShowFileDialog(ui.FileOpen, func(paths []string, ok bool) {
		if !ok || len(paths) == 0 {
			return
		}
		r.busy = true
		status("Checking the backup...")
		var info store.Info
		var err error
		app.Async(func() {
			ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
			defer cancel()
			info, err = r.Prepare(ctx, paths[0])
		}, func() {
			if err != nil {
				r.busy = false
				status(err.Error())
				return
			}
			status("")
			app.ShowConfirm("Restore this backup?", describeBackup(info), func(ok bool) {
				r.busy = false
				if ok {
					r.Restore()
				} else {
					r.Discard()
				}
			}, ui.ConfirmLabels("Replace my history", "Cancel"), ui.ConfirmDefaultCancel())
		})
	}, ui.FileDialogTitle("Restore a backup"), ui.FileDialogStart(folder), ui.FileDialogFilters(
		ui.FileFilter{Name: "Backups", Patterns: []string{"*.db.gz", "*.db"}}, ui.FileFilter{Name: "All files"}))
}

func describeBackup(info store.Info) string {
	if info.Readings == 0 {
		return "It replaces all history and prices, but has no readings."
	}
	return fmt.Sprintf("It has readings from %s to %s, and replaces all history and prices.",
		info.First.Format("2 Jan 2006"), info.Last.Format("2 Jan 2006"))
}

// NewFailure returns what to show when the database can't be opened.
func NewFailure(app *ui.App, problem string, r *Restorer) ui.Widget {
	box := newBox(ui.VBox(12))
	box.SetPadding(padding)
	box.Add(ui.NewLabel("Could not open the history", ui.LabelFont(ui.DefaultFont(24))))
	box.Add(ui.NewLabel(problem))
	box.Add(ui.NewLabel("You can restore a backup. The current file is kept, under another name."))
	status := ui.NewLabel("")
	restore := ui.NewButton("Restore a backup...")
	restore.OnClick(func() { r.ask(app, "", status.SetText) })
	bar := newBox(ui.HBox(12))
	bar.Add(restore)
	box.Add(bar)
	box.Add(status)
	return box
}
