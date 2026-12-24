package ui

import (
	"context"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/recorder"
)

// Source is the database as the window uses it. *store.Store is one.
type Source interface {
	graph.Source
	SavePrices(ctx context.Context, l price.List, replaces string) error
	DeletePrices(ctx context.Context, startsOn string) error
}

// Options are what the window needs from the program.
type Options struct {
	Source Source
	Note   string // shown when there is no problem to report

	// Keep is whether recording goes on after the window closes. SetKeep changes
	// it, and is nil if that is not possible.
	Keep    bool
	SetKeep func(bool) error
	// Login is called to change the Tapo login. It is nil if none is needed.
	Login func()
}

// Window is the main window: the plugs and graphs tabs. Like all widgets, it
// must only be used from the UI goroutine.
type Window struct {
	tabs    *ui.TabContainer
	view    *View
	graphs  *Graphs
	costs   *Costs
	note    string
	problem string // from the checkbox
	newest  time.Time
}

// NewWindow returns the content of the main window.
func NewWindow(app *ui.App, o Options) *Window {
	w := &Window{tabs: ui.NewTabContainer(), view: NewView(), graphs: NewGraphs(app, o.Source), note: o.Note}
	w.costs = NewCosts(app, o.Source, func() {
		showPrices(app, o.Source, func() {
			app.SetContent(w.Widget())
			w.graphs.Refresh()
			w.costs.Refresh()
		})
	})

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
	bar.Add(keep, ui.Weight(1))
	if o.Login != nil {
		login := ui.NewButton("Change Tapo login")
		login.OnClick(o.Login)
		bar.Add(login)
	}
	w.view.root.Add(bar)

	w.tabs.AddTab("Plugs", w.view.Widget())
	w.tabs.AddTab("Graphs", w.graphs.Widget())
	w.tabs.AddTab("Costs", w.costs.Widget())
	w.tabs.OnChange(func(i int) {
		w.graphs.SetActive(i == 1)
		w.costs.SetActive(i == 2)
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
	if !s.Newest.Equal(w.newest) {
		w.newest = s.Newest
		w.graphs.Refresh()
		w.costs.Refresh()
	}
}
