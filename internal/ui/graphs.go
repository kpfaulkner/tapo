package ui

import (
	"cmp"
	"context"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/chart"
	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/store"
)

const loadTimeout = 30 * time.Second

// What the graphs can show instead of a single plug's MAC address.
const (
	allPlugs = ""         // each in its own colour
	combined = "combined" // added up
)

// What the line graph can show, in the order of its dropdown. All but the first
// need prices.
const (
	linePower = iota
	lineCost  // per hour
	lineTotal // cost since the start of the graph
)

// What the bars can show, in the same way.
const (
	barEnergy = iota
	barCost
)

// plugColours are given to plugs in the order they were first seen. Neighbours
// were checked to be distinct on the app's background, also for colour-blind
// people. More colours could not be told apart.
var plugColours = []color.Color{
	color.RGBA{R: 0x33, G: 0x8c, B: 0xed, A: 0xff}, // blue
	color.RGBA{R: 0xe7, G: 0x66, B: 0x24, A: 0xff}, // orange
	color.RGBA{R: 0x00, G: 0xa8, B: 0x88, A: 0xff}, // aqua
	color.RGBA{R: 0xd2, G: 0x8e, B: 0x05, A: 0xff}, // yellow
	color.RGBA{R: 0xe2, G: 0x4d, B: 0x8b, A: 0xff}, // magenta
	color.RGBA{R: 0x0a, G: 0xac, B: 0x23, A: 0xff}, // green
	color.RGBA{R: 0x98, G: 0x87, B: 0xef, A: 0xff}, // violet
	color.RGBA{R: 0xeb, G: 0x62, B: 0x63, A: 0xff}, // red
}

// The plugs beyond those are added up, under this key and colour.
const otherPlugs = "other"

var otherColour = color.RGBA{R: 0x9a, G: 0x9a, B: 0xa2, A: 0xff}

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
	legend               *chart.Legend
	powerTitle, barTitle *graphTitle

	// What was chosen for each graph. Without prices, they show power and energy.
	lineChoice, barChoice int

	devices []store.Device  // in the dropdown, by name
	choice  string          // allPlugs, combined, or the MAC address of a plug
	hidden  map[string]bool // by MAC address, or otherPlugs
	period  graph.Range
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
		powerChart: chart.NewLine(),
		barChart:   chart.NewBars(),
		period:     graph.LastDay,
		latest:     map[string]monitor.Status{},
		hidden:     map[string]bool{},
	}
	g.legend = chart.NewLegend(app, func(key string) {
		g.hidden[key] = !g.hidden[key]
		g.draw()
	}, func(name string) {
		g.powerChart.Highlight(name)
		g.barChart.Highlight(name)
	})
	periods := ui.NewDropdown(graph.RangeNames(), ui.DropdownSelected(int(g.period)))
	periods.OnSelect(func(i int) {
		g.period = graph.Range(i)
		g.Refresh()
	})
	g.filters.Add(periods)
	g.powerTitle = newGraphTitle(func(i int) {
		g.lineChoice = i
		g.draw()
	}, "Average power (W)", "Cost (cents per hour)", "Total cost so far ($)")
	g.barTitle = newGraphTitle(func(i int) {
		g.barChoice = i
		g.draw()
	}, "Energy used (kWh)", "Cost ($)")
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
	g.root.Add(g.legend)
	g.root.Add(g.powerTitle.box)
	g.root.Add(g.powerChart.Widget(), ui.Weight(1))
	g.root.Add(g.barTitle.box)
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

// single reports whether a single plug is chosen.
func (g *Graphs) single() bool { return g.choice != allPlugs && g.choice != combined }

func (g *Graphs) updateFigures() {
	var watts float64
	var today, month int
	live, counted := false, false
	for _, s := range g.latest {
		if g.single() && s.Info.MAC != g.choice {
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
	load, period := g.loads, g.period
	var data graph.Data
	var err error
	g.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		data, err = graph.Load(ctx, g.source, period, time.Now())
	}, func() {
		if load != g.loads {
			return
		}
		if err != nil {
			g.problem.SetText("Could not load the graphs: " + err.Error())
			return
		}
		var devices []store.Device
		for _, p := range data.Plugs {
			devices = append(devices, p.Device)
		}
		slices.SortStableFunc(devices, func(a, b store.Device) int {
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		if !slices.Equal(devices, g.devices) {
			g.showDevices(devices)
		}
		g.data, g.shown = data, period
		g.draw()
	})
}

// graphTitle is the title of a graph, and chooses what it shows.
type graphTitle struct {
	box      *ui.Container // keeps the dropdown from being stretched
	menu     *ui.DropdownCombo
	names    []string
	onChange func(choice int)
}

func newGraphTitle(onChange func(choice int), names ...string) *graphTitle {
	t := &graphTitle{box: newBox(ui.HBox(0)), names: names, onChange: onChange}
	t.show(0)
	return t
}

// show makes the title say what the graph shows. A dropdown's choice is fixed, so
// that needs a new one.
func (t *graphTitle) show(choice int) {
	if t.menu != nil && t.menu.Selected() == choice {
		return
	}
	clearBox(t.box)
	t.menu = ui.NewDropdown(t.names, ui.DropdownSelected(choice))
	t.menu.OnSelect(t.onChange)
	t.box.Add(t.menu)
}

// line is what is drawn in one colour: a plug, or several added up.
type line struct {
	graph.Series
	key, name string
	colour    color.Color // nil for the usual one
}

// lines returns what the choice in the dropdown shows, including hidden plugs.
func (g *Graphs) lines() []line {
	plugs := g.data.Plugs
	if g.choice == combined && len(plugs) > 0 {
		return []line{{Series: graph.Combine(plugs)}}
	}
	var out []line
	for i, p := range plugs {
		l := line{Series: p, key: p.Device.MAC, name: g.name(p.Device)}
		switch {
		case g.choice == p.Device.MAC:
			return []line{l}
		case i < len(plugColours):
			l.colour = plugColours[i]
			out = append(out, l)
		}
	}
	if len(plugs) > len(plugColours) {
		out = append(out, line{Series: graph.Combine(plugs[len(plugColours):]),
			key: otherPlugs, name: "Other plugs", colour: otherColour})
	}
	return out
}

// draw shows the loaded data.
func (g *Graphs) draw() {
	lines := g.lines()
	var legend []chart.Item
	var shown []line
	for _, l := range lines {
		hidden := g.choice == allPlugs && g.hidden[l.key]
		legend = append(legend, chart.Item{Key: l.key, Name: l.name, Colour: l.colour, Hidden: hidden})
		if !hidden {
			shown = append(shown, l)
		}
	}
	if g.choice != allPlugs {
		legend = nil
	}
	g.legend.SetItems(legend)
	g.legend.SetVisible(legend != nil)

	problem := ""
	lineShows, barShows := g.lineChoice, g.barChoice
	if !g.data.Priced {
		lineShows, barShows = linePower, barEnergy
	}
	if (lineShows != g.lineChoice || barShows != g.barChoice) && len(lines) > 0 {
		problem = "There are no prices yet, so costs can't be shown. Enter them in the Costs tab."
	}
	g.problem.SetText(problem)
	g.powerTitle.show(lineShows)
	g.barTitle.show(barShows)

	empty := "No readings in this period"
	if len(shown) == 0 && len(lines) > 0 {
		empty = "All plugs are hidden"
	}
	power := func(s graph.Series) []chart.Value {
		if lineShows == lineTotal {
			return values(s.CostSoFar, func(i int) string { return formatCost(s.CostSoFar[i].Value) + " so far" })
		}
		out := values(s.Power, func(i int) string { return formatWatts(s.Power[i].Value) })
		if !g.data.Priced {
			return out
		}
		for i := range out {
			cents := s.Power[i].Value / 1000 * g.data.PerKWh[i] * 100 // per hour
			out[i].Text += ", " + formatRate(cents)
			if lineShows == lineCost {
				out[i].Value = cents
			}
		}
		return out
	}
	used := func(s graph.Series) []chart.Value {
		points := s.Energy
		if barShows == barCost {
			points = s.Cost
		}
		return values(points, func(i int) string {
			text := formatKWh(s.Energy[i].Value)
			if g.data.Priced {
				text += ", " + formatCost(s.Cost[i].Value)
			}
			return text
		})
	}
	var powers, uses []chart.Series
	var all []graph.Series
	for _, l := range shown {
		powers = append(powers, chart.Series{Name: l.name, Colour: l.colour, Values: power(l.Series)})
		uses = append(uses, chart.Series{Name: l.name, Colour: l.colour, Values: used(l.Series)})
		all = append(all, l.Series)
	}
	total := graph.Combine(all)
	g.powerChart.Show(slots(total.Power, g.shown, powerName(g.shown)), powers, power(total), empty)
	g.barChart.Show(slots(total.Energy, g.shown, energyName(g.shown)), uses, used(total), empty)
}

func values(points []graph.Point, text func(i int) string) []chart.Value {
	out := make([]chart.Value, len(points))
	for i, p := range points {
		out[i] = chart.Value{Value: p.Value, Text: text(i), OK: p.OK}
	}
	return out
}

// name returns the name of a plug, with its MAC address if there is another with
// the same name.
func (g *Graphs) name(d store.Device) string {
	sameName := func(o store.Device) bool { return o.MAC != d.MAC && o.Name == d.Name }
	if d.Name == "" || slices.ContainsFunc(g.devices, sameName) {
		return strings.TrimSpace(fmt.Sprintf("%s (%s)", d.Name, d.MAC))
	}
	return d.Name
}

// showDevices puts the plugs in the dropdown, which has to be replaced as its
// options are fixed.
func (g *Graphs) showDevices(devices []store.Device) {
	g.devices = devices
	names := []string{"All plugs", "Combined"}
	choices := []string{allPlugs, combined}
	for _, d := range devices {
		names = append(names, g.name(d))
		choices = append(choices, d.MAC)
	}
	if g.plugs != nil {
		g.filters.Remove(g.plugs)
	}
	g.plugs = ui.NewDropdown(names, ui.DropdownSelected(max(0, slices.Index(choices, g.choice))))
	g.plugs.OnSelect(func(i int) {
		g.choice = choices[i]
		g.updateFigures()
		g.draw()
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

// slots returns the horizontal axis for a chart of points. There is an axis label wherever a new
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
		out[i] = chart.Slot{Name: name(p.Start)}
		// The period before the first point is not known to be another group,
		// except that day bars always start one.
		dayBar := i == 0 && len(points) > 1 && points[1].Start.Sub(p.Start) > 12*time.Hour
		if dayBar || i > 0 && group(p.Start) != group(points[i-1].Start) {
			out[i].Tick = p.Start.Format(layout)
		}
	}
	return out
}

// formatRate uses an extra decimal for small amounts.
func formatRate(cents float64) string {
	if cents > 0 && cents < 0.995 {
		return fmt.Sprintf("%.2f cents/hour", cents)
	}
	return fmt.Sprintf("%.1f cents/hour", cents)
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
