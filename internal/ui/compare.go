package ui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/kpfaulkner/tapo/internal/chart"
	"github.com/kpfaulkner/tapo/internal/graph"
)

// formatChange writes how much more or less now is, such as "+$3.10 (+46 %)". The
// percentage is left out if it isn't wanted, or before was so little that it says
// nothing.
func formatChange(now, before float64, percent bool, format func(float64) string) string {
	text := withSign(now-before, format)
	part := 100 * (now - before) / before
	if !percent || before <= 0 || part >= 1000 {
		return text
	}
	return text + " (" + withSign(part, func(v float64) string { return fmt.Sprintf("%.0f %%", v) }) + ")"
}

// withSign puts a sign in front, unless it is written as zero.
func withSign(v float64, format func(float64) string) string {
	text := format(math.Abs(v))
	switch {
	case leadingNumber(text) == 0:
		return format(0)
	case v < 0:
		return "-" + text
	}
	return "+" + text
}

// formatSpan names a day, or a part of a month, and until what time if it doesn't
// end at midnight. The year is left out if it is that of now.
func formatSpan(from, to, now time.Time) string {
	last := to.Add(-time.Nanosecond) // midnight belongs to the day before
	if last.Before(from) {
		last = from
	}
	layout := "2 Jan"
	if last.Year() != now.Year() {
		layout = "2 Jan 2006"
	}
	text := last.Format(layout)
	if first := from.Format(layout); first != text {
		if from.Month() == last.Month() {
			first = from.Format("2")
		}
		text = first + " to " + text
	}
	if to.Hour() != 0 || to.Minute() != 0 {
		text += " until " + to.Format("15:04")
	}
	return text
}

// roughLength is a length in whole days if there are several.
func roughLength(d time.Duration) string {
	const day = 24 * time.Hour
	if d >= 2*day {
		return fmt.Sprintf("%d days", d.Round(day)/day)
	}
	return formatLength(d)
}

// The keys in the legend while comparing.
const (
	nowKey    = "now"
	beforeKey = "before"
)

var nowColour = plugColours[0]

// How far back the graphs can be compared, in the order of the dropdown.
var backs = []graph.Back{graph.NotBack, graph.DayBack, graph.WeekBack, graph.MonthBack, graph.YearBack}

var backNames = []string{"No comparison", "Day before", "Week before", "4 weeks before", "Year before"}

// compares reports whether the graphs show an earlier period too.
func (g *Graphs) compares() bool {
	return g.compare > 0 && g.compare == g.shownBack && g.choice != allPlugs
}

// compareWith shows an earlier period beside the current one.
func (g *Graphs) compareWith(back graph.Back) {
	g.compare = back
	if back > 0 && g.choice == allPlugs {
		// There would be too many lines.
		g.choice = combined
		g.showDevices(g.devices)
	}
	g.Refresh()
	g.updateFigures()
	g.draw()
}

// drawCompared shows the plug or plugs of l, and the same earlier.
func (g *Graphs) drawCompared(l line, lineShows, barShows int) {
	earlier := g.lines(g.before)
	if len(earlier) != 1 {
		return // a plug that was only just added
	}
	b := earlier[0]
	g.points, g.bars = l.Power, l.Energy
	if now, was := g.sum(g.data, g.before), g.sum(g.before, g.data); g.problem.Text() == "" && now.used && was.used && !(now.complete && was.complete) {
		g.problem.SetText("Some use wasn't recorded, so the change in total has no percentage.")
	}

	name := backNames[slices.Index(backs, g.shownBack)]
	items := []chart.Item{
		{Key: nowKey, Name: "Now: " + formatTimes(g.data.From, g.data.To.Truncate(time.Minute)), Colour: nowColour},
		{Key: beforeKey, Name: name + ": " + formatTimes(g.before.From, g.before.To.Truncate(time.Minute)),
			Colour: otherColour, Hidden: g.hidden[beforeKey]},
	}
	g.legend.SetItems(items)
	g.legend.SetVisible(true)

	const empty = "No readings in either period"
	show := func(c *chart.Chart, points, was []graph.Point, step time.Duration,
		name func(graph.Point, time.Duration, time.Duration) string, now, before []chart.Value, format func(float64) string) {
		s := chart.Series{Name: items[0].Name, Colour: nowColour, Values: now}
		dated := slots(points, step, name)
		if g.hidden[beforeKey] {
			c.Show(dated, []chart.Series{s}, now, empty)
			return
		}
		other := chart.Comparison{Series: chart.Series{Name: items[1].Name, Colour: otherColour, Values: before}}
		for i, v := range now {
			other.Slots = append(other.Slots, name(was[i], step, 0))
			change := ""
			if v.OK && before[i].OK {
				change = formatChange(v.Value, before[i].Value, true, format)
			}
			other.Changes = append(other.Changes, change)
		}
		c.ShowCompared(dated, s, other, empty)
	}
	format := []func(float64) string{linePower: formatWatts, linePeak: formatWatts, lineCost: formatRate, lineTotal: formatCost}[lineShows]
	show(g.powerChart, l.Power, b.Power, g.data.Step, datedPowerName,
		powerValues(g.data, l.Series, lineShows), powerValues(g.before, b.Series, lineShows), format)
	marked := []noteLine{{b.Power, b.key}, {l.Power, l.key}}
	if g.hidden[beforeKey] {
		marked = marked[1:]
	}
	g.showNotes(marked...)
	format = []func(float64) string{barEnergy: formatKWh, barCost: formatCost}[barShows]
	show(g.barChart, l.Energy, b.Energy, g.data.BarStep, datedEnergyName,
		useValues(g.data, l.Series, barShows), useValues(g.before, b.Series, barShows), format)
}

// datedPowerName and datedEnergyName always have the date, as there are two.
func datedPowerName(p graph.Point, step, _ time.Duration) string {
	return p.Start.Format("Mon 2 Jan 2006 15:04") + untilText(p, step)
}

func datedEnergyName(p graph.Point, step, _ time.Duration) string {
	if step > 12*time.Hour {
		return p.Start.Format("Mon 2 Jan 2006")
	}
	return p.Start.Format("Mon 2 Jan 2006 15:04") + " to " + graph.Next(p.Start, step).Format("15:04")
}
