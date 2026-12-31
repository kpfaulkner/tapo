package ui

import (
	"context"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/export"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// Source is the database as the window uses it. *store.Store is one.
type Source interface {
	export.Source
	Notes(ctx context.Context) ([]store.Note, error)
	SaveNote(ctx context.Context, n store.Note) error
	DeleteNote(ctx context.Context, id int64) error
	SavePrices(ctx context.Context, l price.List, replaces string) error
	DeletePrices(ctx context.Context, startsOn string) error
	SaveCycle(ctx context.Context, c price.Cycle) error
	Backup(ctx context.Context) (store.Backup, error)
	SetBackup(ctx context.Context, enabled bool, folder string) error
	RequestBackup(ctx context.Context) error
	Rules(ctx context.Context) ([]alert.Rule, error)
	SaveRule(ctx context.Context, r alert.Rule) error
	EnableRule(ctx context.Context, id int64, on bool) error
	DeleteRule(ctx context.Context, id int64) error
	Alerts(ctx context.Context) ([]store.Alert, error)
	SeeAlerts(ctx context.Context, newest int64) error
	RequestTestAlert(ctx context.Context) error
	SetIcon(ctx context.Context, i store.Icon) error
}

// Options are what the window needs from the program.
type Options struct {
	Source Source
	Note   string // shown when there is no problem to report

	Version string // of the program, or empty

	// Keep is whether recording goes on after the window closes. SetKeep changes
	// it, and is nil if that is not possible.
	Keep    bool
	SetKeep func(bool) error
	// Icon is whether this system can show an icon beside the clock.
	Icon bool
	// Login is called to change the Tapo login. It is nil if none is needed.
	Login func()
	// Restorer restores backups. It is nil if there are none.
	Restorer *Restorer
}

// Window is the main window, with a tab for each part. Like all widgets, it
// must only be used from the UI goroutine.
type Window struct {
	tabs    *ui.TabContainer
	view    *View
	graphs  *Graphs
	notes   *NoteList
	costs   *Costs
	alerts  *Alerts
	data    *Data
	icon    *iconSetting // nil if this system has none
	note    string
	problem string // from a checkbox
	newest  time.Time
}

// NewWindow returns the content of the main window.
func NewWindow(app *ui.App, o Options) *Window {
	w := &Window{tabs: ui.NewTabContainer(), view: NewView(), graphs: NewGraphs(app, o.Source), note: o.Note}
	w.notes = NewNoteList(app, o.Source, func(n store.Note) {
		w.graphs.showNote(n)
		w.tabs.Select(1)
	})
	w.costs = NewCosts(app, o.Source, func() {
		showPrices(app, o.Source, func() {
			app.SetContent(w.Widget())
			w.graphs.Refresh()
			w.costs.Refresh()
		})
	})

	w.alerts = NewAlerts(app, o.Source, func(r alert.Rule, devices []store.Device) {
		w.alerts.SetActive(false) // the form covers it
		showRule(app, o.Source, r, devices, func() {
			app.SetContent(w.Widget())
			w.alerts.SetActive(true)
		})
	})
	w.data = NewData(app, o.Source, o.Restorer)

	keep := ui.NewCheckbox("Keep recording when this window is closed", ui.Checked(o.Keep))
	keep.SetEnabled(o.SetKeep != nil)
	undoing := false
	keep.OnChange(func(on bool) {
		if undoing { // SetChecked below calls this again
			return
		}
		w.problem = ""
		if err := o.SetKeep(on); err != nil {
			w.problem = "Could not change that: " + err.Error()
			undoing = true
			keep.SetChecked(!on)
			undoing = false
		}
	})
	bar := newBox(ui.HBox(12))
	if o.Icon {
		w.icon = newIconSetting(app, o.Source, func(problem string) { w.problem = problem })
		choices := newBox(ui.HBox(24))
		choices.Add(keep)
		choices.Add(w.icon.checkbox)
		bar.Add(choices, ui.Weight(1))
		w.view.root.Add(w.icon.hint)
	} else {
		bar.Add(keep, ui.Weight(1))
	}
	if o.Version != "" {
		bar.Add(ui.NewLabel(o.Version))
	}
	if o.Login != nil {
		login := ui.NewButton("Change Tapo login")
		login.OnClick(o.Login)
		bar.Add(login)
	}
	w.view.root.Add(bar)

	w.tabs.AddTab("Plugs", w.view.Widget())
	w.tabs.AddTab("Graphs", w.graphs.Widget())
	w.tabs.AddTab("Notes", w.notes.Widget())
	w.tabs.AddTab("Costs", w.costs.Widget())
	w.tabs.AddTab("Alerts", w.alerts.Widget())
	w.tabs.AddTab("Data", w.data.Widget())
	w.tabs.OnChange(func(i int) {
		w.graphs.SetActive(i == 1)
		w.notes.SetActive(i == 2)
		w.costs.SetActive(i == 3)
		w.alerts.SetActive(i == 4)
	})
	return w
}

// Widget returns the widget to show.
func (w *Window) Widget() ui.Widget { return w.tabs }

// Show shows what the recorder last reported.
func (w *Window) Show(s recorder.Snapshot) {
	note := w.note
	if s.Message != "" {
		note = s.Message
	}
	if w.problem != "" {
		note = w.problem
	}
	w.view.SetNote(note)
	w.view.Show(s.Plugs)
	w.graphs.Show(s.Plugs)
	if s.Read {
		w.data.Show(s.Backup)
		w.view.SetAlerts(s.Alerts.Unseen)
		w.alerts.Show(s.Alerts)
		if w.icon != nil {
			w.icon.show(s.Icon)
		}
	}
	if !s.Newest.Equal(w.newest) {
		w.newest = s.Newest
		w.graphs.Refresh()
		w.costs.Refresh()
	}
}
