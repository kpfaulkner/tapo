package ui

import (
	"cmp"
	"context"
	"fmt"
	"image/color"
	"math"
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

// What the line graph can show, in the order of its dropdown. The costs
// need prices.
const (
	linePower = iota // average
	linePeak         // the highest minute
	lineCost         // per hour
	lineTotal        // cost since the start of the graph
)

// What the bars can show, in the same way.
const (
	barEnergy = iota
	barCost
)

// plugColours are given to plugs in the order they were first seen. Any two of
// them must be easy to tell apart, as lines cross and any plugs can be hidden.
// So they differ in lightness as well as in hue, which also helps colour-blind
// people. More colours could not be told apart, so there are graph.Separate.
var plugColours = []color.Color{
	color.RGBA{R: 0x33, G: 0x8c, B: 0xed, A: 0xff}, // blue
	color.RGBA{R: 0xf0, G: 0x80, B: 0x30, A: 0xff}, // orange
	color.RGBA{R: 0x72, G: 0xea, B: 0xf0, A: 0xff}, // light cyan
	color.RGBA{R: 0xd4, G: 0x20, B: 0x9a, A: 0xff}, // magenta
	color.RGBA{R: 0xf2, G: 0xe5, B: 0x2a, A: 0xff}, // yellow
	color.RGBA{R: 0x2f, G: 0xb5, B: 0x67, A: 0xff}, // green
	color.RGBA{R: 0xf0, G: 0x90, B: 0xd0, A: 0xff}, // pink
	color.RGBA{R: 0x8a, G: 0x6a, B: 0x1e, A: 0xff}, // brown
}

// The plugs beyond those are added up, under this key and colour.
const otherPlugs = "other"

var otherColour = color.RGBA{R: 0x9a, G: 0x9a, B: 0xa2, A: 0xff}

// Graphs is the content of the graphs tab. Like all widgets, it must only be
// used from the UI goroutine.
type Graphs struct {
	app    *ui.App
	source GraphSource

	root, filters        *ui.Container
	plugs                *ui.DropdownCombo
	problem              *ui.Label
	figures              [4]figure // any that are not needed are empty, at the end
	times                *ui.Label // what the graphs cover, unless they end now
	powerChart, barChart *chart.Chart
	legend               *chart.Legend
	powerTitle, barTitle *graphTitle

	// What was chosen for each graph. Without prices, they show power and energy.
	lineChoice, barChoice int

	devices []store.Device  // in the dropdown, by name
	choice  string          // allPlugs, combined, or the MAC address of a plug
	hidden  map[string]bool // by MAC address, or otherPlugs
	view    graph.View
	past    []graph.View // for Back, newest last
	data    graph.Data
	shown   graph.View // the view of data

	compare     graph.Back // what was chosen
	before      graph.Data // the earlier period, if shownBack is not 0
	shownBack   graph.Back
	compareMenu *graphTitle
	plugsBox    *ui.Container
	missed      bool // data that arrived during a drag was not shown
	active      bool
	loads       int                       // identifies the newest load, as they can finish out of order
	latest      map[string]monitor.Status // by address

	earlier, later, back, reset *ui.Button
	points, bars                []graph.Point // the slots of the graphs

	notes     []store.Note // all of them
	noteLines []noteLine   // what the power graph shows
	marks     []chart.Mark // in the power graph
	marked    []store.Note // that the marks are for
}

// figure is a number at the top, with its name.
type figure struct{ name, value *ui.Label }

func (f figure) set(name, value string) {
	f.name.SetText(name)
	f.value.SetText(value)
}

// NewGraphs returns graphs of the readings in source.
func NewGraphs(app *ui.App, source GraphSource) *Graphs {
	g := &Graphs{
		app:        app,
		source:     source,
		root:       newBox(ui.VBox(12)),
		filters:    newBox(ui.HBox(12)),
		problem:    ui.NewLabel(""),
		powerChart: chart.NewLine(),
		barChart:   chart.NewBars(),
		times:      ui.NewLabel(""),
		view:       graph.View{Range: graph.LastDay},
		latest:     map[string]monitor.Status{},
		hidden:     map[string]bool{},
		plugsBox:   newBox(ui.HBox(0)),
	}
	g.legend = chart.NewLegend(app, func(key string) {
		if key == nowKey {
			return // there would be nothing to compare with
		}
		g.hidden[key] = !g.hidden[key]
		g.draw()
	}, func(name string) {
		g.powerChart.Highlight(name)
		g.barChart.Highlight(name)
	})
	periods := ui.NewDropdown(graph.RangeNames(), ui.DropdownSelected(int(g.view.Range)))
	periods.OnSelect(func(i int) { g.showRange(graph.Range(i)) })
	g.compareMenu = newGraphTitle(func(i int) { g.compareWith(backs[i]) }, backNames[:len(backNames)-1]...)
	g.filters.Add(periods)
	g.filters.Add(g.plugsBox)
	g.filters.Add(g.compareMenu.box)
	g.powerTitle = newGraphTitle(func(i int) {
		g.lineChoice = i
		g.draw()
	}, "Average power (W)", "Peak power (W)", "Cost (cents per hour)", "Total cost so far ($)")
	g.barTitle = newGraphTitle(func(i int) {
		g.barChoice = i
		g.draw()
	}, "Energy used (kWh)", "Cost ($)")
	g.showDevices(nil)

	figures := newBox(ui.HBox(48))
	for i := range g.figures {
		f := figure{ui.NewLabel(""), ui.NewLabel(noValue, ui.LabelFont(ui.DefaultFont(24)))}
		box := newBox(ui.VBox(2))
		box.Add(f.name)
		box.Add(f.value)
		figures.Add(box)
		g.figures[i] = f
	}

	button := func(text string, onClick func()) *ui.Button {
		b := ui.NewButton(text)
		b.OnClick(onClick)
		return b
	}
	g.earlier = button("Earlier", func() { g.move(g.view.Earlier(time.Now())) })
	g.later = button("Later", func() { g.move(g.view.Later(time.Now())) })
	g.back = button("Back", func() {
		last := len(g.past) - 1
		g.view, g.past = g.past[last], g.past[:last]
		g.Refresh()
	})
	g.reset = button("Reset", func() { g.showRange(g.view.Range) })
	moves := newBox(ui.HBox(12))
	for _, b := range []*ui.Button{g.earlier, g.later, g.back, g.reset} {
		moves.Add(b)
	}
	top := newBox(ui.HBox(12))
	top.Add(g.filters)
	top.Add(moves)
	powerRow := newBox(ui.HBox(12))
	powerRow.Add(g.powerTitle.box)
	powerRow.Add(g.times)
	powerRow.Add(ui.NewLabel("Click a line to add a note", ui.LabelColour(app.Theme().Palette.TextMuted)))
	g.enableMoves()
	g.zoomOnDrag(g.powerChart, func() ([]graph.Point, time.Duration) { return g.points, g.data.Step })
	g.powerChart.OnClick(g.clicked)
	g.zoomOnDrag(g.barChart, func() ([]graph.Point, time.Duration) { return g.bars, g.data.BarStep })
	g.updateFigures()

	g.root.SetPadding(padding)
	g.root.Add(top)
	g.root.Add(figures)
	g.root.Add(g.problem)
	g.root.Add(g.legend)
	g.root.Add(powerRow)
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

// showRange shows a range from the dropdown, forgetting all zooms and moves.
func (g *Graphs) showRange(r graph.Range) {
	g.view, g.past = graph.View{Range: r}, nil
	g.Refresh()
}

// move shows other times, which Back undoes.
func (g *Graphs) move(v graph.View) {
	if v == g.view {
		return
	}
	g.past = append(g.past, g.view)
	g.view = v
	g.Refresh()
}

func (g *Graphs) enableMoves() {
	now := time.Now()
	g.earlier.SetEnabled(g.view.HasEarlier(g.data.First, now))
	g.later.SetEnabled(g.view.HasLater(now))
	g.back.SetEnabled(len(g.past) > 0)
	g.reset.SetEnabled(!g.view.Live())
}

// zoomOnDrag zooms in on what is dragged over. slots returns what the chart
// shows, and how long each slot is.
func (g *Graphs) zoomOnDrag(c *chart.Chart, slots func() ([]graph.Point, time.Duration)) {
	times := func(first, last int) (from, to time.Time) {
		points, step := slots()
		return points[first].Start, graph.Next(points[last].Start, step)
	}
	c.OnDrag(func(first, last int) string {
		from, to := times(first, last)
		return formatTimes(from, to) + " (" + formatLength(to.Sub(from)) + ")"
	}, func(first, last int, ok bool) {
		if ok {
			g.move(g.view.Zoom(times(first, last)))
		}
		if g.missed {
			g.missed = false
			g.Refresh()
		}
	})
}

// updateFigures shows figures for the times in the graphs, and the power now if
// those include now. The average only counts the time with readings.
func (g *Graphs) updateFigures() {
	var other graph.Data
	if g.compares() {
		other = g.before
	}
	now := g.sum(g.data, other)
	power, energy, cost := noValue, noValue, noValue
	if now.powered {
		power = formatWatts(now.watts)
	}
	if now.used {
		energy, cost = formatKWh(now.kWh), formatCost(now.dollars)
	}
	powerName, energyName, costName := "Average power", "Energy used", "Cost"
	if g.compares() {
		was := g.sum(g.before, g.data)
		sure := now.complete && was.complete
		if now.powered && was.powered {
			powerName += ", " + formatChange(now.watts, was.watts, sure, formatWatts)
		}
		if now.used && was.used {
			energyName += ", " + formatChange(now.kWh, was.kWh, sure, formatKWh)
			costName += ", " + formatChange(now.dollars, was.dollars, sure, formatCost)
		}
	}
	texts := [][2]string{{powerName, power}, {energyName, energy}}
	if g.data.Priced {
		texts = append(texts, [2]string{costName, cost})
	}
	if g.shown.ShowsNow() {
		texts = append(texts, [2]string{"Power now", g.powerNow()})
	}
	for i, f := range g.figures {
		if i < len(texts) {
			f.set(texts[i][0], texts[i][1])
		} else {
			f.set("", "")
		}
	}
}

// powerNow returns the latest power of the chosen plugs.
func (g *Graphs) powerNow() string {
	var watts float64
	live := false
	for _, s := range g.latest {
		if s.Err == nil && (!g.single() || s.Info.MAC == g.choice) {
			live = true
			watts += s.Reading.PowerWatts()
		}
	}
	if !live {
		return noValue
	}
	return formatWatts(watts)
}

// sums is what the chosen plugs used in a graph.
type sums struct {
	watts, kWh, dollars     float64
	powered, used, complete bool // whether there are readings, and for nearly all of it
}

// sum adds up what was used in d. A plug with nothing recorded there and in other,
// which d is compared with, is not taken for a gap.
func (g *Graphs) sum(d, other graph.Data) sums {
	s := sums{complete: true}
	for _, p := range d.Plugs {
		if g.single() && p.Device.MAC != g.choice {
			continue
		}
		if sum, n := sumPoints(p.Power); n > 0 {
			s.watts += sum / float64(n)
			s.powered = true
		}
		sum, n := sumPoints(p.Energy)
		s.kWh += sum
		s.used = s.used || n > 0
		sum, _ = sumPoints(p.Cost)
		s.dollars += sum
		if p.Known > 0 || slices.ContainsFunc(other.Plugs, func(o graph.Series) bool {
			return o.Device.MAC == p.Device.MAC && o.Known > 0
		}) {
			s.complete = s.complete && p.Complete
		}
	}
	return s
}

// sumPoints adds up the points that have a value, and counts them.
func sumPoints(points []graph.Point) (sum float64, n int) {
	for _, p := range points {
		if p.OK {
			sum += p.Value
			n++
		}
	}
	return sum, n
}

// Refresh loads the charts again in the background. The old ones stay until the
// new data arrives.
func (g *Graphs) Refresh() {
	g.enableMoves()
	if !g.active {
		return
	}
	g.loads++
	load, view, back := g.loads, g.view, g.compare
	var data, before graph.Data
	var notes []store.Note
	var err error
	g.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		now := time.Now()
		data, err = graph.Load(ctx, g.source, view, now)
		if err == nil && back > 0 {
			before, err = graph.LoadBefore(ctx, g.source, view, back, now)
		}
		if err == nil {
			notes, err = g.source.Notes(ctx)
		}
	}, func() {
		if load != g.loads {
			return
		}
		if err != nil {
			g.problem.SetText("Could not load the graphs: " + err.Error())
			return
		}
		if g.powerChart.Dragging() || g.barChart.Dragging() {
			g.missed = true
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
		g.data, g.shown, g.notes = data, view, notes
		g.before, g.shownBack = before, back
		if graph.HasYear(data.First, time.Now()) {
			g.compareMenu.setNames(backNames)
		}
		g.enableMoves()
		g.updateFigures()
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
	t.replace(choice)
}

// setNames changes the choices, keeping the one that was made.
func (t *graphTitle) setNames(names []string) {
	if len(names) != len(t.names) {
		t.names = names
		t.replace(t.menu.Selected())
	}
}

func (t *graphTitle) replace(choice int) {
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
func (g *Graphs) lines(d graph.Data) []line {
	plugs := d.Plugs
	if g.choice == combined && len(plugs) > 0 {
		return []line{{Series: d.Combined()}}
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
		out = append(out, line{Series: d.Rest(),
			key: otherPlugs, name: "Other plugs", colour: otherColour})
	}
	return out
}

// draw shows the loaded data.
func (g *Graphs) draw() {
	lines := g.lines(g.data)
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
		barShows = barEnergy
		if lineShows != linePeak {
			lineShows = linePower
		}
	}
	if (lineShows != g.lineChoice || barShows != g.barChoice) && len(lines) > 0 {
		problem = "There are no prices yet, so costs can't be shown. Enter them in the Costs tab."
	}
	g.problem.SetText(problem)
	times := ""
	if !g.shown.Live() && !g.compares() { // otherwise it's in the legend
		times = formatTimes(g.shown.From, g.shown.To)
	} else if g.shown.WholeDay() && !g.compares() {
		times = formatTimes(g.data.From, graph.Next(g.data.From, 24*time.Hour))
	}
	g.times.SetText(times)
	g.powerTitle.show(lineShows)
	g.barTitle.show(barShows)

	if g.compares() && len(lines) == 1 {
		g.drawCompared(lines[0], lineShows, barShows)
		return
	}
	empty := "No readings in this period"
	if len(shown) == 0 && len(lines) > 0 {
		empty = "All plugs are hidden"
	}
	power := func(s graph.Series) []chart.Value { return powerValues(g.data, s, lineShows) }
	used := func(s graph.Series) []chart.Value { return useValues(g.data, s, barShows) }
	var powers, uses []chart.Series
	var all []graph.Series
	var marked []noteLine
	for _, l := range shown {
		marked = append(marked, noteLine{l.Power, l.key})
		powers = append(powers, chart.Series{Name: l.name, Colour: l.colour, Values: power(l.Series)})
		uses = append(uses, chart.Series{Name: l.name, Colour: l.colour, Values: used(l.Series)})
		all = append(all, l.Series)
	}
	total := graph.Combine(all)
	g.points, g.bars = total.Power, total.Energy
	totals := power(total)
	if lineShows == linePeak {
		totals = nil // the peaks are at different times, so they don't add up
	}
	g.powerChart.Show(slots(g.points, g.data.Step, powerName), powers, totals, empty)
	g.showNotes(marked...)
	g.barChart.Show(slots(g.bars, g.data.BarStep, energyName), uses, used(total), empty)
}

// powerValues returns what the line graph shows for a series in d.
func powerValues(d graph.Data, s graph.Series, shows int) []chart.Value {
	if shows == lineTotal {
		return values(s.CostSoFar, func(i int) string { return formatCost(s.CostSoFar[i].Value) + " so far" })
	}
	out := values(s.Power, func(i int) string {
		average, peak := formatWatts(s.Power[i].Value), formatWatts(s.Power[i].Peak)
		switch {
		case shows == lineCost || s.Power[i].Peak == 0 || average == peak:
			return average
		case shows == linePeak:
			return "peak " + peak + ", average " + average
		}
		return average + " average, peak " + peak
	})
	for i := range out {
		out[i].Dashed = s.Power[i].FromPlug
		if shows == linePeak {
			out[i].Value = s.Power[i].Peak
			continue
		}
		if !d.Priced {
			continue
		}
		cents := s.Power[i].Value / 1000 * d.PerKWh[i] * 100 // per hour
		out[i].Text += ", " + formatRate(cents)
		if shows == lineCost {
			out[i].Value = cents
		}
	}
	for i := range out {
		if out[i].Dashed {
			out[i].Text += " (plug's history)"
		}
	}
	return out
}

// useValues returns what the bars show for a series in d.
func useValues(d graph.Data, s graph.Series, shows int) []chart.Value {
	points := s.Energy
	if shows == barCost {
		points = s.Cost
	}
	return values(points, func(i int) string {
		text := formatKWh(s.Energy[i].Value)
		if d.Priced {
			text += ", " + formatCost(s.Cost[i].Value)
		}
		return text + originText(s.CaughtUp[i].Value, s.Estimated[i].Value)
	})
}

func values(points []graph.Point, text func(i int) string) []chart.Value {
	out := make([]chart.Value, len(points))
	for i, p := range points {
		out[i] = chart.Value{Value: p.Value, Text: text(i), OK: p.OK}
	}
	return out
}

func (g *Graphs) name(d store.Device) string { return deviceName(g.devices, d) }

// deviceName returns the name of a plug, with its MAC address if there is another
// with the same name.
func deviceName(devices []store.Device, d store.Device) string {
	sameName := func(o store.Device) bool { return o.MAC != d.MAC && o.Name == d.Name }
	if d.Name == "" || slices.ContainsFunc(devices, sameName) {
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
	clearBox(g.plugsBox)
	g.plugs = ui.NewDropdown(names, ui.DropdownSelected(max(0, slices.Index(choices, g.choice))))
	g.plugs.OnSelect(func(i int) {
		g.choice = choices[i]
		if g.choice == allPlugs {
			g.compare = graph.NotBack
			g.compareMenu.show(0)
		}
		g.updateFigures()
		g.draw()
	})
	g.plugsBox.Add(g.plugs)
}

// powerName and energyName name one point or bar in a graph of the given length.
func powerName(p graph.Point, step, length time.Duration) string {
	if length <= 2*time.Hour {
		return p.Start.Format("15:04") + untilText(p, step)
	}
	return p.Start.Format("Mon 2 Jan 15:04") + untilText(p, step)
}

// untilText says when a point ends, unless it is a single minute.
func untilText(p graph.Point, step time.Duration) string {
	if step <= time.Minute {
		return ""
	}
	return " to " + graph.Next(p.Start, step).Format("15:04")
}

func energyName(p graph.Point, step, length time.Duration) string {
	end := graph.Next(p.Start, step)
	switch {
	case step > 12*time.Hour:
		return p.Start.Format("Mon 2 Jan")
	case length <= 2*time.Hour:
		return p.Start.Format("15:04") + " to " + end.Format("15:04")
	}
	return p.Start.Format("Mon 15:04") + " to " + end.Format("15:04")
}

// tick says how often there is a label on the horizontal axis, and what it says,
// for graphs of up to a certain length.
type tick struct {
	upTo    time.Duration
	minutes int
	layout  string
}

var ticks = []tick{
	{30 * time.Minute, 5, "15:04"},
	{90 * time.Minute, 10, "15:04"},
	{4 * time.Hour, 30, "15:04"},
	{12 * time.Hour, 60, "15:04"},
	{36 * time.Hour, 240, "15:04"},
	{10 * 24 * time.Hour, 24 * 60, "Mon 2"},
	{math.MaxInt64, 24 * 60, "2 Jan"},
}

// slots returns the horizontal axis for a chart of points that are step long.
// There is a label at the first point of each new 4 hours, day and so on.
func slots(points []graph.Point, step time.Duration, name func(p graph.Point, step, length time.Duration) string) []chart.Slot {
	if len(points) == 0 {
		return nil
	}
	length := graph.Next(points[len(points)-1].Start, step).Sub(points[0].Start)
	tick := ticks[slices.IndexFunc(ticks, func(t tick) bool { return length <= t.upTo })]
	// Which label a point belongs to, and whether it is right at it.
	group := func(t time.Time) (label int, exact bool) {
		minutes := t.Hour()*60 + t.Minute()
		return t.YearDay()*10_000 + minutes/tick.minutes, minutes%tick.minutes == 0
	}
	out := make([]chart.Slot, len(points))
	last := 0
	for i, p := range points {
		out[i] = chart.Slot{Name: name(p, step, length)}
		label, exact := group(p.Start)
		if i == 0 && exact || i > 0 && label != last {
			out[i].Tick = p.Start.Format(tick.layout)
		}
		last = label
	}
	return out
}

// formatTimes names the time between two times, leaving out what is obvious.
func formatTimes(from, to time.Time) string {
	const date, dateTime = "Mon 2 Jan 2006", "Mon 2 Jan 2006 15:04"
	midnight := func(t time.Time) bool { return t.Hour() == 0 && t.Minute() == 0 }
	lastDay := to.Add(-time.Nanosecond) // midnight belongs to the day before
	sameDay := from.Format(date) == lastDay.Format(date)
	switch {
	case midnight(from) && midnight(to) && sameDay:
		return from.Format(date)
	case midnight(from) && midnight(to):
		return from.Format(date) + " to " + lastDay.Format(date)
	case sameDay:
		return from.Format("Mon 2 Jan 2006, 15:04") + " to " + to.Format("15:04")
	}
	return from.Format(dateTime) + " to " + to.Format(dateTime)
}

// formatLength writes a length as days, or as hours and minutes.
func formatLength(d time.Duration) string {
	const day = 24 * time.Hour
	// Daylight saving time makes some days an hour longer or shorter.
	if days := d.Round(day); days >= 2*day && (d-days).Abs() <= time.Hour {
		return fmt.Sprintf("%d days", days/day)
	}
	hours, minutes := int(d.Hours()), int(d.Minutes())%60
	switch {
	case hours == 0:
		return fmt.Sprintf("%d min", minutes)
	case minutes == 0:
		return fmt.Sprintf("%d h", hours)
	}
	return fmt.Sprintf("%d h %d min", hours, minutes)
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
