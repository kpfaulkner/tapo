package ui

import (
	"context"
	"fmt"
	"slices"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/store"
)

const allPlugsName = "All plugs"

// Alerts is the content of the alerts tab: the rules and what they noticed. Like
// all widgets, it must only be used from the UI goroutine.
type Alerts struct {
	app    *ui.App
	source Source
	edit   func(rule alert.Rule, devices []store.Device) // opens the form

	root                          *ui.Container
	problem, notification, noRule *ui.Label
	ruleTable, alertTable         *ui.Table
	add, change, enable, remove   *ui.Button

	devices  []store.Device
	rules    []alert.Rule // as in ruleTable
	selected int64        // ID of a rule, or 0
	state    store.AlertState
	active   bool
	filling  bool // so that filling the table is not taken for a choice
	loads    int  // identifies the newest load, as they can finish out of order
}

// NewAlerts returns the alerts tab for source. edit opens the form for a rule,
// which has no ID if it is new.
func NewAlerts(app *ui.App, source Source, edit func(alert.Rule, []store.Device)) *Alerts {
	a := &Alerts{app: app, source: source, edit: edit, root: newBox(ui.VBox(10)),
		problem: ui.NewLabel(""), notification: ui.NewLabel(""), noRule: ui.NewLabel("")}
	button := func(text string, onClick func()) *ui.Button {
		b := ui.NewButton(text)
		b.OnClick(onClick)
		return b
	}
	a.add = button("Add...", func() { a.edit(alert.Rule{Enabled: true}, a.devices) })
	a.change = button("Change...", func() {
		if r, ok := a.rule(); ok {
			a.edit(r, a.devices)
		}
	})
	a.enable = button("Switch on or off", func() {
		if r, ok := a.rule(); ok {
			a.save(func(ctx context.Context) error { return a.source.EnableRule(ctx, r.ID, !r.Enabled) })
		}
	})
	a.remove = button("Delete", func() {
		r, ok := a.rule()
		if !ok {
			return
		}
		a.app.ShowConfirm("Delete this rule?", a.name(r.MAC)+": "+r.Describe(), func(ok bool) {
			if ok {
				a.save(func(ctx context.Context) error { return a.source.DeleteRule(ctx, r.ID) })
			}
		}, ui.ConfirmLabels("Delete", "Cancel"))
	})
	a.ruleTable = ui.NewTable([]ui.Column{
		{Title: "Plug", Weight: 2, NoSort: true},
		{Title: "Alert when", Weight: 5, NoSort: true},
		{Title: "On", Weight: 1, NoSort: true},
	})
	a.ruleTable.SetStriped(true)
	a.ruleTable.OnSelect(func(i int) {
		if !a.filling && i >= 0 && i < len(a.rules) {
			a.selected = a.rules[i].ID
			a.enableButtons()
		}
	})
	a.alertTable = ui.NewTable([]ui.Column{
		{Title: "Time", Weight: 2, NoSort: true},
		{Title: "Plug", Weight: 2, NoSort: true},
		{Title: "Alert", Weight: 5, NoSort: true},
	})
	a.alertTable.SetStriped(true)

	bar := func(title string, widgets ...ui.Widget) {
		b := newBox(ui.HBox(12))
		b.Add(ui.NewLabel(title, ui.LabelFont(ui.DefaultFont(24))), ui.Weight(1))
		for _, w := range widgets {
			b.Add(w)
		}
		a.root.Add(b)
	}
	a.root.SetPadding(padding)
	bar("Rules", a.add, a.change, a.enable, a.remove)
	a.root.Add(a.noRule)
	a.root.Add(a.ruleTable, ui.Weight(2))
	a.root.Add(a.problem)
	bar("Recent alerts", button("Send a test", func() {
		a.save(a.source.RequestTestAlert)
	}))
	a.root.Add(a.notification)
	a.root.Add(a.alertTable, ui.Weight(3))
	a.enableButtons()
	return a
}

// Widget returns the widget to show in the tab.
func (a *Alerts) Widget() ui.Widget { return a.root }

// SetActive says whether the tab is showing. Alerts are seen while it is, and the
// window has the focus.
func (a *Alerts) SetActive(active bool) {
	a.active = active
	a.Refresh()
}

// Show shows the state of the alerts, and reads them again if there are more.
func (a *Alerts) Show(s store.AlertState) {
	changed := s.Newest != a.state.Newest
	a.state = s
	text := s.Problem
	if s.Test {
		text = "Sending..."
	}
	a.notification.SetText(text)
	if changed || s.Unseen > 0 && a.app.WindowFocused() {
		a.Refresh()
	}
}

// Refresh reads the rules and alerts again in the background.
func (a *Alerts) Refresh() {
	if a.active {
		a.save(nil)
	}
}

// save makes a change in the background, if fn is not nil, and then shows what
// there is.
func (a *Alerts) save(fn func(context.Context) error) {
	a.loads++
	load, seen := a.loads, a.app.WindowFocused()
	var devices []store.Device
	var rules []alert.Rule
	var alerts []store.Alert
	var err, readErr error
	async := a.app.Async
	if fn != nil {
		async = func(work, done func()) { saveAsync(a.app, work, done) }
	}
	async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		if fn != nil {
			err = fn(ctx)
		}
		if devices, readErr = a.source.Devices(ctx); readErr != nil {
			return
		}
		if rules, readErr = a.source.Rules(ctx); readErr != nil {
			return
		}
		if alerts, readErr = a.source.Alerts(ctx); readErr == nil && len(alerts) > 0 && seen {
			readErr = a.source.SeeAlerts(ctx, alerts[0].ID)
		}
	}, func() {
		problem := ""
		if err != nil {
			problem = "Could not change that: " + err.Error()
		} else if readErr != nil {
			problem = "Could not read the alerts: " + readErr.Error()
		}
		if problem != "" || load == a.loads {
			a.problem.SetText(problem)
		}
		if load == a.loads && readErr == nil {
			a.show(devices, rules, alerts)
		}
	})
}

func (a *Alerts) show(devices []store.Device, rules []alert.Rule, alerts []store.Alert) {
	a.devices, a.rules = devices, rules
	order := func(mac string) int {
		return slices.IndexFunc(devices, func(d store.Device) bool { return d.MAC == mac })
	}
	slices.SortStableFunc(a.rules, func(x, y alert.Rule) int { return order(x.MAC) - order(y.MAC) })

	none := ""
	switch {
	case len(devices) == 0:
		none = "No plug has been recorded yet."
	case len(rules) == 0:
		none = "There are no rules yet. Choose Add to be told when a plug does something, also while this window is closed."
	}
	a.noRule.SetText(none)

	a.filling = true
	defer func() { a.filling = false }()
	rows := make([][]string, len(rules))
	selected := -1
	for i, r := range a.rules {
		on := "Yes"
		if !r.Enabled {
			on = "No"
		}
		rows[i] = []string{a.name(r.MAC), r.Describe(), on}
		if r.ID == a.selected {
			selected = i
		}
	}
	a.ruleTable.SetRows(rows)
	if selected >= 0 {
		a.ruleTable.SetSelected(selected)
	} else {
		a.selected = 0
		a.ruleTable.ClearSelection()
	}
	rows = make([][]string, len(alerts))
	for i, e := range alerts {
		rows[i] = []string{e.At.Format("Mon 2 Jan 15:04"), e.Title, e.Text}
	}
	a.alertTable.SetRows(rows)
	a.enableButtons()
}

func (a *Alerts) enableButtons() {
	_, ok := a.rule()
	a.add.SetEnabled(len(a.devices) > 0)
	for _, b := range []*ui.Button{a.change, a.enable, a.remove} {
		b.SetEnabled(ok)
	}
}

// rule returns the selected rule.
func (a *Alerts) rule() (alert.Rule, bool) {
	i := slices.IndexFunc(a.rules, func(r alert.Rule) bool { return r.ID == a.selected })
	if i < 0 {
		return alert.Rule{}, false
	}
	return a.rules[i], true
}

func (a *Alerts) name(mac string) string { return plugName(a.devices, mac) }

// plugName is store.PlugName, or says that it is all plugs if mac is empty.
func plugName(devices []store.Device, mac string) string {
	if mac == "" {
		return allPlugsName
	}
	return store.PlugName(devices, mac)
}

// formatUnseen says how many alerts are new.
func formatUnseen(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 new alert. See the Alerts tab."
	}
	return fmt.Sprintf("%d new alerts. See the Alerts tab.", n)
}
