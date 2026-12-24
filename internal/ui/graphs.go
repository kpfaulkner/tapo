package ui

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/chart"
	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/store"
)

const loadTimeout = 30 * time.Second

// Graphs is the content of the graphs tab. Like all widgets, it must only be
// used from the UI goroutine.
type Graphs struct {
	app    *ui.App
	source graph.Source

	root, filters        *ui.Container
	plugs                *ui.DropdownCombo
	problem              *ui.Label
	power, today, month  *ui.Label
	powerChart, barChart *chart.Chart

	devices []store.Device
	mac     string // of the chosen plug, or empty for all
	period  graph.Range
	costs   bool // the bars show costs, not energy
	data    graph.Data
	shown   graph.Range // the range of data
	active  bool
	loads   int                       // identifies the newest load, as they can finish out of order
	latest  map[string]monitor.Status // by address
}

// NewGraphs returns graphs of the readings in source.
func NewGraphs(app *ui.App, source graph.Source) *Graphs {
	g := &Graphs{
		app:        app,
		source:     source,
		root:       newBox(ui.VBox(12)),
		filters:    newBox(ui.HBox(12)),
		problem:    ui.NewLabel(""),
		powerChart: chart.NewLine(powerTitle),
		barChart:   chart.NewBars(energyTitle),
		period:     graph.LastDay,
		latest:     map[string]monitor.Status{},
	}
	periods := ui.NewDropdown(graph.RangeNames(), ui.DropdownSelected(int(g.period)))
	periods.OnSelect(func(i int) {
		g.period = graph.Range(i)
		g.Refresh()
	})
	g.filters.Add(periods)
	bars := ui.NewDropdown([]string{"Energy used", "Cost"}, ui.DropdownSelected(0))
	bars.OnSelect(func(i int) {
		g.costs = i == 1
		g.draw()
	})
	g.filters.Add(bars)
	g.showDevices(nil)

	figures := newBox(ui.HBox(48))
	figure := func(name string) *ui.Label {
		value := ui.NewLabel(noValue, ui.LabelFont(ui.DefaultFont(24)))
		box := newBox(ui.VBox(2))
		box.Add(ui.NewLabel(name))
		box.Add(value)
		figures.Add(box)
		return value
	}
	g.power, g.today, g.month = figure("Power now"), figure("Today"), figure("This month")

	g.root.SetPadding(padding)
	g.root.Add(g.filters)
	g.root.Add(figures)
	g.root.Add(g.problem)
	g.root.Add(g.powerChart.Widget(), ui.Weight(1))
	g.root.Add(g.barChart.Widget(), ui.Weight(1))
	return g
}

func newBox(l ui.Layout) *ui.Container {
	c := ui.NewContainer()
	c.SetLayout(l)
	return c
}

// Widget returns the widget to show in the tab.
func (g *Graphs) Widget() ui.Widget { return g.root }

// SetActive says whether the tab is showing. Data is only loaded while it is.
func (g *Graphs) SetActive(active bool) {
	g.active = active
	g.Refresh()
}

// Show shows the latest status of every plug in the figures.
func (g *Graphs) Show(plugs []monitor.Status) {
	g.latest = byAddress(plugs)
	g.updateFigures()
}

func (g *Graphs) updateFigures() {
	var watts float64
	var today, month int
	live, counted := false, false
	for _, s := range g.latest {
		if g.mac != "" && s.Info.MAC != g.mac {
			continue
		}
		if s.Err == nil {
			live = true
			watts += s.Reading.PowerWatts()
		}
		if u := s.Reading.Usage; u != nil {
			counted = true
			today += u.TodayWh
			month += u.MonthWh
		}
	}
	power, todayText, monthText := noValue, noValue, noValue
	if live {
		power = formatWatts(watts)
	}
	if counted {
		todayText, monthText = formatEnergy(today), formatEnergy(month)
	}
	g.power.SetText(power)
	g.today.SetText(todayText)
	g.month.SetText(monthText)
}

// Refresh loads the charts again in the background. The old ones stay until the
// new data arrives.
func (g *Graphs) Refresh() {
	if !g.active {
		return
	}
	g.loads++
	load, mac, period := g.loads, g.mac, g.period
	var data graph.Data
	var err error
	g.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		data, err = graph.Load(ctx, g.source, mac, period, time.Now())
	}, func() {
		if load != g.loads {
			return
		}
		if err != nil {
			g.problem.SetText("Could not load the graphs: " + err.Error())
			return
		}
		if !slices.Equal(data.Devices, g.devices) {
			g.showDevices(data.Devices)
		}
		g.data, g.shown = data, period
		g.draw()
	})
}

const (
	powerTitle  = "Average power (W)"
	energyTitle = "Energy used (kWh)"
	costTitle   = "Cost ($)"
)

// draw shows the loaded data.
func (g *Graphs) draw() {
	problem := ""
	title, bars := energyTitle, g.data.Energy
	switch {
	case !g.costs:
	case g.data.Priced:
		title, bars = costTitle, g.data.Cost
	case g.data.Energy != nil:
		problem = "There are no prices yet, so this shows energy. Enter them in the Costs tab."
	}
	g.problem.SetText(problem)

	power := slots(g.data.Power, g.shown, powerName(g.shown))
	for i, p := range g.data.Power {
		power[i].Text = formatWatts(p.Value)
	}
	g.powerChart.Show(powerTitle, power)

	used := slots(bars, g.shown, energyName(g.shown))
	for i := range used {
		used[i].Text = formatKWh(g.data.Energy[i].Value)
		if g.data.Priced {
			used[i].Text += ", " + formatCost(g.data.Cost[i].Value)
		}
	}
	g.barChart.Show(title, used)
}

// showDevices puts the plugs in the dropdown, which has to be replaced as its
// options are fixed.
func (g *Graphs) showDevices(devices []store.Device) {
	g.devices = devices
	names := []string{"All plugs"}
	selected := 0
	for i, d := range devices {
		name := d.Name
		sameName := func(o store.Device) bool { return o.MAC != d.MAC && o.Name == d.Name }
		if name == "" || slices.ContainsFunc(devices, sameName) {
			name = fmt.Sprintf("%s (%s)", name, d.MAC)
		}
		names = append(names, name)
		if d.MAC == g.mac {
			selected = i + 1
		}
	}
	if g.plugs != nil {
		g.filters.Remove(g.plugs)
	}
	g.plugs = ui.NewDropdown(names, ui.DropdownSelected(selected))
	g.plugs.OnSelect(func(i int) {
		g.mac = ""
		if i > 0 {
			g.mac = g.devices[i-1].MAC
		}
		g.updateFigures()
		g.Refresh()
	})
	g.filters.Add(g.plugs)
}

// powerName and energyName name one point or bar.
func powerName(r graph.Range) func(time.Time) string {
	layout := "Mon 2 Jan 15:04"
	if r == graph.LastHour {
		layout = "15:04"
	}
	return func(t time.Time) string { return t.Format(layout) }
}

func energyName(r graph.Range) func(time.Time) string {
	return func(t time.Time) string {
		switch r {
		case graph.LastHour:
			return t.Format("15:04") + " to " + t.Add(5*time.Minute).Format("15:04")
		case graph.LastDay:
			return t.Format("Mon 15:04") + " to " + t.Add(time.Hour).Format("15:04")
		}
		return t.Format("Mon 2 Jan")
	}
}

// slots converts points for a chart. There is an axis label wherever a new
// 10 minutes, 4 hours or day starts, depending on the range.
func slots(points []graph.Point, r graph.Range, name func(time.Time) string) []chart.Slot {
	layout := map[graph.Range]string{graph.LastHour: "15:04", graph.LastDay: "15:04",
		graph.LastWeek: "Mon 2", graph.LastMonth: "2 Jan"}[r]
	group := func(t time.Time) int {
		switch r {
		case graph.LastHour:
			return t.Hour()*6 + t.Minute()/10
		case graph.LastDay:
			return t.Hour() / 4
		}
		return t.YearDay()
	}
	out := make([]chart.Slot, len(points))
	for i, p := range points {
		out[i] = chart.Slot{Name: name(p.Start), Value: p.Value, OK: p.OK}
		// The period before the first point is not known to be another group,
		// except that day bars always start one.
		dayBar := i == 0 && len(points) > 1 && points[1].Start.Sub(p.Start) > 12*time.Hour
		if dayBar || i > 0 && group(p.Start) != group(points[i-1].Start) {
			out[i].Tick = p.Start.Format(layout)
		}
	}
	return out
}

func formatKWh(v float64) string { return fmt.Sprintf("%.3f kWh", v) }

// formatCost uses an extra decimal for small amounts, as a small plug can cost
// less than a cent a day.
func formatCost(dollars float64) string {
	if dollars > 0 && dollars < 0.0995 {
		return fmt.Sprintf("$%.3f", dollars)
	}
	return fmt.Sprintf("$%.2f", dollars)
}
