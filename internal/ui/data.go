package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/export"
	"github.com/kpfaulkner/tapo/internal/store"
)

const exportTimeout = 30 * time.Minute

// Data is the content of the data tab: backups and exports. Like all widgets, it
// must only be used from the UI goroutine.
type Data struct {
	app      *ui.App
	source   Source
	restorer *Restorer // nil if there are no backups

	root                                   *ui.Container
	daily                                  *ui.Checkbox
	folder, hint, last, problem, restoring *ui.Label
	backUp                                 *ui.Button
	exported                               *ui.Label
	exportButton                           *ui.Button

	state   store.Backup
	showing bool // so that showing the state is not taken for a choice
	changes int  // that are being saved
}

// NewData returns the data tab for source.
func NewData(app *ui.App, source Source, restorer *Restorer) *Data {
	d := &Data{app: app, source: source, restorer: restorer, root: newBox(ui.VBox(12))}
	heading := func(text string) { d.root.Add(ui.NewLabel(text, ui.LabelFont(ui.DefaultFont(24)))) }
	label := func() *ui.Label {
		l := ui.NewLabel("")
		d.root.Add(l)
		return l
	}
	bar := func(widgets ...ui.Widget) {
		b := newBox(ui.HBox(12))
		for _, w := range widgets {
			b.Add(w)
		}
		d.root.Add(b)
	}
	button := func(text string, onClick func()) *ui.Button {
		b := ui.NewButton(text)
		b.OnClick(onClick)
		return b
	}
	d.root.SetPadding(padding)

	heading("Backup")
	if restorer == nil {
		d.root.Add(ui.NewLabel("Simulated plugs are not backed up."))
	} else {
		d.daily = ui.NewCheckbox("Back up every day", ui.Checked(true))
		d.daily.OnChange(func(on bool) {
			if !d.showing {
				d.change(on, d.state.Folder, false)
			}
		})
		d.root.Add(d.daily)
		d.folder = ui.NewLabel("")
		bar(button("Change folder...", d.chooseFolder), d.folder)
		d.hint = label()
		d.last = label()
		d.problem = label()
		d.backUp = button("Back up now", func() { d.save(d.source.RequestBackup) })
		bar(d.backUp, button("Restore...", func() { d.restorer.ask(d.app, d.state.Folder, d.restoring.SetText) }))
		d.restoring = label()
		d.Show(store.Backup{Enabled: true})
	}

	heading("Export")
	d.root.Add(ui.NewLabel("Saves a CSV file, which opens in Excel and other spreadsheets."))
	kind, period := export.Daily, 2 // this month
	kinds := ui.NewDropdown(export.KindNames(), ui.DropdownSelected(int(kind)))
	kinds.OnSelect(func(i int) { kind = export.Kind(i) })
	periods := ui.NewDropdown(export.PeriodNames(), ui.DropdownSelected(period))
	periods.OnSelect(func(i int) { period = i })
	d.exportButton = button("Export...", func() { d.export(kind, period) })
	bar(kinds, periods, d.exportButton)
	d.exported = label()
	return d
}

// Widget returns the widget to show in the tab.
func (d *Data) Widget() ui.Widget { return d.root }

// Show shows the state of the backups.
func (d *Data) Show(b store.Backup) {
	if d.restorer == nil || d.changes > 0 {
		return
	}
	d.state = b
	d.showing = true
	if d.daily.IsChecked() != b.Enabled {
		d.daily.SetChecked(b.Enabled)
	}
	d.showing = false
	folder, hint := b.Folder, ""
	if folder == "" {
		folder = d.restorer.Folder
		hint = "This is on the same disk as the history. A folder on another drive, or one that syncs such as OneDrive, also protects against a failed disk."
	}
	d.folder.SetText(folder)
	d.hint.SetText(hint)
	last := "No backup yet."
	if !b.LastAt.IsZero() {
		last = "Last backup: " + b.LastAt.Format("Mon 2 Jan 2006 15:04")
	}
	if b.Requests > 0 {
		last = "Backing up..."
	}
	d.last.SetText(last)
	d.backUp.SetEnabled(b.Requests == 0)
	problem := b.Problem
	if !b.FailingSince.IsZero() {
		problem = "The last backup failed: " + problem
	}
	d.problem.SetText(problem)
}

func (d *Data) chooseFolder() {
	d.app.ShowFileDialog(ui.FileSelectDir, func(paths []string, ok bool) {
		if !ok || len(paths) == 0 {
			return
		}
		folder := paths[0]
		if filepath.Clean(folder) == filepath.Clean(d.restorer.Folder) {
			folder = ""
		}
		d.change(d.state.Enabled, folder, true)
	}, ui.FileDialogTitle("Choose where to keep backups"))
}

// change saves the settings. With now it also makes a backup, which shows whether
// the folder works.
func (d *Data) change(enabled bool, folder string, now bool) {
	d.state.Enabled, d.state.Folder = enabled, folder
	d.save(func(ctx context.Context) error {
		err := d.source.SetBackup(ctx, enabled, folder)
		if err == nil && now && enabled {
			err = d.source.RequestBackup(ctx)
		}
		return err
	})
}

// save runs a change in the background, and then shows the new state.
func (d *Data) save(fn func(context.Context) error) {
	d.changes++
	var state store.Backup
	var err, readErr error
	saveAsync(d.app, func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		err = fn(ctx)
		state, readErr = d.source.Backup(ctx)
	}, func() {
		d.changes--
		if readErr == nil {
			d.Show(state)
		}
		if err != nil {
			d.problem.SetText("Could not change that: " + err.Error())
		}
	})
}

func (d *Data) export(kind export.Kind, period int) {
	name := []string{"daily", "hourly", "readings"}[kind]
	name = "tapo " + name + " " + strings.ToLower(export.PeriodNames()[period]) + " " + time.Now().Format(time.DateOnly) + ".csv"
	d.app.ShowFileDialog(ui.FileSave, func(paths []string, ok bool) {
		if !ok || len(paths) == 0 {
			return
		}
		d.exported.SetText("Exporting...")
		d.exportButton.SetEnabled(false)
		var rows int
		var err error
		d.app.Async(func() {
			ctx, cancel := context.WithTimeout(context.Background(), exportTimeout)
			defer cancel()
			rows, err = export.ToFile(ctx, paths[0], d.source, kind, period, time.Now())
		}, func() {
			d.exportButton.SetEnabled(true)
			d.exported.SetText(exportResult(paths[0], rows, err))
		})
	}, ui.FileDialogTitle("Export to CSV"), ui.FileDialogName(name), ui.FileDialogDefaultExt("csv"),
		ui.FileDialogFilters(ui.FileFilter{Name: "CSV files", Patterns: []string{"*.csv"}}))
}

func exportResult(path string, rows int, err error) string {
	switch {
	case err != nil:
		return "Could not export: " + err.Error()
	case rows == 0:
		return "There was nothing recorded in that period, so the file only has headings."
	case rows+1 > export.MaxRows:
		return fmt.Sprintf("Exported %d rows to %s. Excel can only open the first %d. Choose a shorter period to see them all.",
			rows, path, export.MaxRows)
	}
	return fmt.Sprintf("Exported %d rows to %s", rows, path)
}
