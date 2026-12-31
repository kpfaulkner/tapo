package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/store"
)

const (
	trialPeriod = 7 * 24 * time.Hour
	maxWatts    = 100_000
)

// ruleKind is a choice in the form, with what to start with.
type ruleKind struct {
	kind          alert.Kind
	name, hint    string
	watts, length string
	hours         bool
}

var ruleKinds = []ruleKind{
	{alert.Below, "Stays below", "For something that should keep running, such as a fridge. A plug that is switched off uses 0 W, so this covers that too.\n" +
		"If the plug itself loses power it can't be reached. Add a rule for that as well.", "10", "3", true},
	{alert.Above, "Stays above", "For something that should not be left on, such as a heater.", "500", "4", true},
	{alert.Finished, "Finished", "For something that runs and then stops, such as a washing machine. It has finished when it has stayed below the limit\n" +
		"for this long, so choose more than its longest pause.", "10", "5", false},
	{alert.Unreachable, "Can't be reached", "For a plug that has lost its power or its Wi-Fi. Only time that this computer is awake and recording counts.", "", "1", true},
}

// ruleForm is the screen to enter a rule.
type ruleForm struct {
	app     *ui.App
	source  Source
	close   func()
	rule    alert.Rule // that is being changed
	devices []store.Device

	root    *ui.Container
	fields  *ui.Container // which depend on the kind
	kind    int           // in ruleKinds
	mac     string
	watts   *ui.TextField // nil for Unreachable
	length  *ui.TextField
	hours   bool
	trial   *ui.Label
	message *ui.Label
	save    *ui.Button

	readings map[string][]alert.Reading // of the last days, by MAC address
	failed   map[string]error
}

// showRule opens the form. close is called to go back.
func showRule(app *ui.App, source Source, rule alert.Rule, devices []store.Device, close func()) {
	f := &ruleForm{app: app, source: source, close: close, rule: rule, devices: devices, mac: rule.MAC,
		root: newBox(ui.VBox(12)), fields: newBox(ui.VBox(12)), trial: ui.NewLabel(""), message: ui.NewLabel(""),
		readings: map[string][]alert.Reading{}, failed: map[string]error{}}
	title := "Change a rule"
	if rule.ID == 0 {
		title = "Add a rule"
	} else {
		f.kind = max(0, slices.IndexFunc(ruleKinds, func(k ruleKind) bool { return k.kind == rule.Kind }))
	}
	f.root.SetPadding(padding)
	f.root.Add(ui.NewLabel(title, ui.LabelFont(ui.DefaultFont(24))))
	f.root.Add(f.fields)
	f.root.Add(f.trial)
	f.root.Add(f.message)
	f.save = ui.NewButton("Save")
	f.save.OnClick(f.submit)
	cancel := ui.NewButton("Cancel", ui.ButtonFlat())
	cancel.OnClick(close)
	buttons := newBox(ui.HBox(12))
	buttons.Add(f.save)
	buttons.Add(cancel)
	f.root.Add(buttons)

	k := ruleKinds[f.kind]
	if rule.ID == 0 {
		f.fill(k.watts, k.length, k.hours)
	} else {
		watts := strings.TrimSuffix(alert.FormatWatts(rule.Milliwatts), " W")
		if rule.For%time.Hour == 0 {
			f.fill(watts, strconv.Itoa(int(rule.For/time.Hour)), true)
		} else {
			f.fill(watts, strconv.Itoa(int(rule.For/time.Minute)), false)
		}
	}
	app.SetContent(f.root)
}

// fill shows the fields for the kind.
func (f *ruleForm) fill(watts, length string, hours bool) {
	clearBox(f.fields)
	k := ruleKinds[f.kind]
	label := func(text string) *ui.Label { return ui.NewLabel(text) }
	bar := func(widgets ...ui.Widget) {
		b := newBox(ui.HBox(12))
		for _, w := range widgets {
			b.Add(w)
		}
		f.fields.Add(b)
	}

	var macs, names []string
	if k.kind == alert.Unreachable {
		macs, names = []string{""}, []string{allPlugsName}
	}
	for _, d := range f.devices {
		macs, names = append(macs, d.MAC), append(names, plugName(f.devices, d.MAC))
	}
	if f.mac != "" && !slices.Contains(macs, f.mac) { // a plug this database no longer has
		macs, names = append(macs, f.mac), append(names, f.mac)
	}
	selected := max(0, slices.Index(macs, f.mac))
	if len(macs) > 0 {
		f.mac = macs[selected]
	}
	plugs := ui.NewDropdown(names, ui.DropdownSelected(selected))
	plugs.OnSelect(func(i int) {
		f.mac = macs[i]
		f.try()
	})
	kindNames := make([]string, len(ruleKinds))
	for i, k := range ruleKinds {
		kindNames[i] = k.name
	}
	kinds := ui.NewDropdown(kindNames, ui.DropdownSelected(f.kind))
	kinds.OnSelect(func(i int) {
		if i == f.kind {
			return
		}
		f.kind = i
		k := ruleKinds[i]
		// The dropdown is replaced, so let it finish first.
		f.app.Do(func() { f.fill(k.watts, k.length, k.hours) })
	})
	bar(label("Plug"), plugs, label("Alert when"), kinds)

	f.watts = nil
	f.length = ui.NewTextField()
	f.length.SetText(length)
	f.length.OnChange(func(string) { f.try() })
	f.hours = hours
	unit := 0
	if hours {
		unit = 1
	}
	units := ui.NewDropdown([]string{"minutes", "hours"}, ui.DropdownSelected(unit))
	units.OnSelect(func(i int) {
		f.hours = i == 1
		f.try()
	})
	if k.kind == alert.Unreachable {
		bar(label("For"), f.length, units)
	} else {
		f.watts = ui.NewTextField()
		f.watts.SetText(watts)
		f.watts.OnChange(func(string) { f.try() })
		limit, then := "Limit", "W, for"
		if k.kind == alert.Finished {
			limit, then = "Was above", "W, then below for"
		}
		bar(label(limit), f.watts, label(then), f.length, units)
	}
	for _, line := range strings.Split(k.hint, "\n") {
		f.fields.Add(label(line))
	}
	f.try()
}

// read returns the rule as entered.
func (f *ruleForm) read() (alert.Rule, error) {
	r := alert.Rule{ID: f.rule.ID, MAC: f.mac, Kind: ruleKinds[f.kind].kind, Enabled: f.rule.Enabled}
	if f.watts != nil {
		w, err := strconv.ParseFloat(strings.TrimSpace(f.watts.Text()), 64)
		if err != nil || !(w >= 0.001 && w <= maxWatts) {
			return r, errors.New("Enter the limit in watts, such as 10.")
		}
		r.Milliwatts = int(math.Round(w * 1000))
	}
	n, err := strconv.Atoi(strings.TrimSpace(f.length.Text()))
	unit := time.Minute
	if f.hours {
		unit = time.Hour
	}
	if err != nil || n < 1 || n > int(alert.MaxFor/unit) {
		return r, errors.New("Enter how long, from 1 minute to 7 days (168 hours), as a whole number.")
	}
	r.For = time.Duration(n) * unit
	return r, nil
}

// try shows what the rule would have done lately.
func (f *ruleForm) try() {
	f.message.SetText("")
	r, err := f.read()
	readings, loaded := f.readings[r.MAC]
	switch {
	case err != nil:
		f.trial.SetText(err.Error())
	case r.Kind == alert.Unreachable:
		f.trial.SetText("")
	case f.failed[r.MAC] != nil:
		f.trial.SetText("Could not read the history: " + f.failed[r.MAC].Error())
	case loaded:
		f.trial.SetText(formatTrial(r, alert.Try(r, readings)))
	default:
		f.trial.SetText("Trying it on the last 7 days...")
		f.load(r.MAC)
	}
}

func (f *ruleForm) load(mac string) {
	var readings []alert.Reading
	var err error
	f.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		now := time.Now()
		var minutes []store.Minute
		minutes, err = f.source.Minutes(ctx, mac, now.Add(-trialPeriod), now)
		for _, m := range minutes {
			readings = append(readings, alert.Reading{Start: m.Start, Milliwatts: m.PowerAvgMilliwatts})
		}
	}, func() {
		f.readings[mac], f.failed[mac] = readings, err
		f.try()
	})
}

func formatTrial(r alert.Rule, t alert.Trial) string {
	if t.Readings == 0 {
		return "This plug has no readings from the last 7 days to try it on."
	}
	if n := len(t.Events); n > 0 {
		times := "once"
		if n > 1 {
			times = fmt.Sprintf("%d times, last", n)
		}
		return "In the last 7 days this would have alerted " + times + " on " + t.Events[n-1].At.Format("Mon 2 Jan at 15:04") + "."
	}
	text := "In the last 7 days this would not have alerted."
	limit := alert.FormatWatts(r.Milliwatts)
	switch {
	case r.Kind == alert.Finished && t.Longest == 0:
		text += " It was never above " + limit + ", or has not stopped."
	case r.Kind == alert.Finished:
		text += " It was not above " + limit + " for long enough, or not below it afterwards."
	case r.Kind == alert.Below:
		text += " The longest time below " + limit + " was " + alert.FormatLength(t.Longest) + "."
	case r.Kind == alert.Above:
		text += " The longest time above " + limit + " was " + alert.FormatLength(t.Longest) + "."
	}
	return text
}

func (f *ruleForm) submit() {
	r, err := f.read()
	if err != nil {
		f.message.SetText(err.Error())
		return
	}
	f.save.SetEnabled(false)
	saveAsync(f.app, func() {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		err = f.source.SaveRule(ctx, r)
	}, func() {
		if err != nil {
			f.save.SetEnabled(true)
			f.message.SetText("Could not save: " + err.Error())
			return
		}
		f.close()
	})
}
