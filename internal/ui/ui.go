// Package ui is the content of the main window: a tab with totals across all
// plugs above a table with a row for each, and a tab with graphs.
package ui

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
)

const (
	addrColumn = 1
	noValue    = "-"
)

var padding = geom.UniformInsets(16)

// View is the content of the plugs tab. Like all widgets, it must only be used
// from the UI goroutine.
type View struct {
	root   *ui.Container
	note   *ui.Label
	power  *ui.Label
	energy *ui.Label
	online *ui.Label
	alerts *ui.Label
	table  *ui.Table

	latest map[string]monitor.Status // by address
}

// NewView returns a view without any plugs.
func NewView() *View {
	v := &View{
		note:   ui.NewLabel(""),
		power:  ui.NewLabel("", ui.LabelFont(ui.DefaultFont(32))),
		energy: ui.NewLabel(""),
		online: ui.NewLabel(""),
		alerts: ui.NewLabel(""),
		latest: map[string]monitor.Status{},
	}

	title := ui.NewContainer()
	title.SetLayout(ui.HBox(12))
	title.Add(ui.NewLabel("Total power"), ui.Weight(1))
	title.Add(v.note)

	summary := ui.NewContainer()
	summary.SetLayout(ui.HBox(24))
	summary.Add(v.energy)
	summary.Add(v.online)
	summary.Add(v.alerts)

	v.table = ui.NewTable([]ui.Column{
		{Title: "Name", Weight: 3, MinWidth: 120},
		{Title: "Address", Weight: 3, MinWidth: 120},
		{Title: "Power", Weight: 2, MinWidth: 80, Less: lessNumber},
		{Title: "Voltage", Weight: 2, MinWidth: 80, Less: lessNumber},
		{Title: "Current", Weight: 2, MinWidth: 80, Less: lessNumber},
		{Title: "Today", Weight: 2, MinWidth: 95, Less: lessNumber},
		{Title: "This month", Weight: 2, MinWidth: 95, Less: lessNumber},
		{Title: "Status", Weight: 2, MinWidth: 100},
	})
	v.table.SetStriped(true)
	v.table.SetHorizontalScroll(true)

	v.root = ui.NewContainer()
	v.root.SetLayout(ui.VBox(10))
	v.root.SetPadding(padding)
	v.root.Add(title)
	v.root.Add(v.power)
	v.root.Add(summary)
	v.root.Add(v.table, ui.Weight(1))
	v.updateSummary()
	return v
}

// Widget returns the widget to show in the tab.
func (v *View) Widget() ui.Widget { return v.root }

// SetNote replaces the note beside the title.
func (v *View) SetNote(note string) { v.note.SetText(note) }

// SetAlerts shows how many alerts are new.
func (v *View) SetAlerts(unseen int) { v.alerts.SetText(formatUnseen(unseen)) }

// Show shows the latest status of every plug. Plugs that are no longer among
// them lose their row.
func (v *View) Show(plugs []monitor.Status) {
	v.latest = byAddress(plugs)
	// Sorting moves rows, so go by the address in them.
	shown := map[string]bool{}
	for i := v.table.RowCount() - 1; i >= 0; i-- {
		addr := v.table.Row(i)[addrColumn]
		s, ok := v.latest[addr]
		if !ok {
			v.table.RemoveRow(i)
			continue
		}
		shown[addr] = true
		v.table.SetRow(i, cells(s)...)
	}
	for _, s := range plugs {
		if !shown[s.Addr] {
			v.table.AddRow(cells(s)...)
		}
	}
	v.updateSummary()
}

func byAddress(plugs []monitor.Status) map[string]monitor.Status {
	out := make(map[string]monitor.Status, len(plugs))
	for _, s := range plugs {
		out[s.Addr] = s
	}
	return out
}

func (v *View) updateSummary() {
	var watts float64
	var todayWh, online int
	for _, s := range v.latest {
		if s.Err == nil {
			online++
			watts += s.Reading.PowerWatts()
		}
		// Energy already used still counts when a plug is unreachable.
		if s.Reading.Usage != nil {
			todayWh += s.Reading.Usage.TodayWh
		}
	}
	v.power.SetText(formatWatts(watts))
	v.energy.SetText("Today: " + formatEnergy(todayWh))
	v.online.SetText(fmt.Sprintf("%d of %d plugs online", online, v.table.RowCount()))
}

// cells formats a table row. An unreachable plug keeps its energy totals but not
// its live values, which would be out of date.
func cells(s monitor.Status) []string {
	name, power, volts, amps, today, month := noValue, noValue, noValue, noValue, noValue, noValue
	if s.Info.Name != "" {
		name = s.Info.Name
	}
	if u := s.Reading.Usage; u != nil {
		today, month = formatEnergy(u.TodayWh), formatEnergy(u.MonthWh)
	}
	if s.Err == nil {
		power = formatWatts(s.Reading.PowerWatts())
		if m := s.Reading.Meter; m != nil {
			volts = fmt.Sprintf("%.1f V", float64(m.VoltageMillivolts)/1000)
			amps = fmt.Sprintf("%.2f A", float64(m.CurrentMilliamps)/1000)
		}
	}
	return []string{name, s.Addr, power, volts, amps, today, month, statusText(s)}
}

func statusText(s monitor.Status) string {
	switch {
	case errors.Is(s.Err, plug.ErrAuthRejected):
		return "Login rejected"
	case errors.Is(s.Err, recorder.ErrNotRunning):
		return "Waiting"
	case s.Err != nil:
		return "Unreachable"
	case s.Info.On:
		return "On"
	}
	return "Off"
}

func formatWatts(w float64) string { return fmt.Sprintf("%.1f W", w) }

func formatEnergy(wh int) string { return fmt.Sprintf("%.2f kWh", float64(wh)/1000) }

// lessNumber compares cells such as "12.5 W" and "-$0.35 (-4 %)" by value. Cells
// without a number sort first.
func lessNumber(a, b string) bool { return leadingNumber(a) < leadingNumber(b) }

func leadingNumber(s string) float64 {
	number, _, _ := strings.Cut(strings.Replace(s, "$", "", 1), " ")
	f, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return math.Inf(-1)
	}
	return f
}
