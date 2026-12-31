package ui

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

// thisBill is the choice in the dropdown after the usual periods.
var thisBill = graph.Period(len(graph.PeriodNames()))

// costColumns is which columns the table has.
type costColumns int

const (
	usualColumns costColumns = iota
	changeColumns
	billColumns
)

// Costs is the content of the costs tab. Like all widgets, it must only be used
// from the UI goroutine.
type Costs struct {
	app    *ui.App
	source graph.Source

	root          *ui.Container
	total, energy *ui.Label
	note          *ui.Label
	origin        *ui.Label // how the use is known, if not recorded
	table         *ui.Table
	againstMenu   *graphTitle
	texts         *ui.Container // about the bill or the comparison, if any
	columns       costColumns

	period  graph.Period // or thisBill
	against graph.Against
	years   bool // whether there are enough readings to compare years
	active  bool
	loads   int // identifies the newest load, as they can finish out of order
}

// NewCosts returns costs of the readings in source. editPrices opens the prices
// screen.
func NewCosts(app *ui.App, source graph.Source, editPrices func()) *Costs {
	c := &Costs{
		app:    app,
		source: source,
		root:   newBox(ui.VBox(12)),
		total:  ui.NewLabel(noValue, ui.LabelFont(ui.DefaultFont(32))),
		energy: ui.NewLabel(""),
		note:   ui.NewLabel(""),
		origin: ui.NewLabel(""),
		period: graph.ThisMonth,
		texts:  newBox(ui.VBox(2)),
	}
	periods := ui.NewDropdown(append(graph.PeriodNames(), "This bill"), ui.DropdownSelected(int(c.period)))
	periods.OnSelect(func(i int) {
		c.period = graph.Period(i)
		c.Refresh()
	})
	prices := ui.NewButton("Prices")
	prices.OnClick(editPrices)
	bar := newBox(ui.HBox(12))
	bar.Add(periods)
	c.againstMenu = newGraphTitle(func(i int) {
		c.against = graph.Against(i)
		c.Refresh()
	}, graph.AgainstNames()[:graph.YearBefore]...)
	bar.Add(c.againstMenu.box)
	bar.Add(prices)

	c.root.SetPadding(padding)
	c.root.Add(bar)
	c.root.Add(c.total)
	c.root.Add(c.energy)
	c.root.Add(c.texts)
	c.root.Add(c.note)
	c.root.Add(c.origin)
	c.newTable(usualColumns)
	return c
}

// newTable replaces the table, as its columns are fixed.
func (c *Costs) newTable(which costColumns) {
	c.columns = which
	if c.table != nil {
		c.root.Remove(c.table)
	}
	columns := []ui.Column{
		{Title: "Plug", Weight: 3, MinWidth: 120},
		{Title: "Energy", Weight: 2, MinWidth: 95, Less: lessNumber},
		{Title: "Cost", Weight: 2, MinWidth: 95, Less: lessNumber},
		{Title: "Share", Weight: 1, MinWidth: 80, Less: lessNumber},
	}
	switch which {
	case billColumns:
		columns[2].Title = "Cost so far"
		columns[3] = ui.Column{Title: "Estimated", Weight: 2, MinWidth: 95, Less: lessNumber}
	case changeColumns:
		change := ui.Column{Title: "Change", Weight: 3, MinWidth: 180, Less: lessNumber}
		columns = []ui.Column{columns[0], columns[1], change, columns[2], change}
	}
	c.table = ui.NewTable(columns)
	c.table.SetStriped(true)
	c.root.Add(c.table, ui.Weight(1))
}

// Widget returns the widget to show in the tab.
func (c *Costs) Widget() ui.Widget { return c.root }

// SetActive says whether the tab is showing. Costs are only worked out while it
// is.
func (c *Costs) SetActive(active bool) {
	c.active = active
	c.Refresh()
}

// Refresh works out the costs again in the background.
func (c *Costs) Refresh() {
	if !c.active {
		return
	}
	c.loads++
	load, period, against := c.loads, c.period, c.against
	var bill graph.Bill // of which only Costs is used for other periods
	var before graph.Costs
	var first time.Time
	now := time.Now()
	var err error
	c.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		if period == thisBill {
			bill, err = graph.LoadBill(ctx, c.source, now)
		} else {
			bill.Costs, err = graph.LoadCosts(ctx, c.source, period, now)
		}
		switch {
		case err != nil || against == graph.Nothing:
		case period == thisBill:
			before, err = graph.LoadBillBefore(ctx, c.source, against, now)
		default:
			before, err = graph.LoadCostsBefore(ctx, c.source, period, against, now)
		}
		if err == nil {
			first, err = c.source.First(ctx)
		}
	}, func() {
		if load != c.loads {
			return
		}
		if err != nil {
			c.note.SetText("Could not work out the costs: " + err.Error())
			return
		}
		if graph.HasYear(first, now) && !c.years {
			c.years = true
			c.againstMenu.setNames(graph.AgainstNames())
		}
		columns := usualColumns
		switch {
		case against != graph.Nothing:
			columns = changeColumns
		case period == thisBill:
			columns = billColumns
		}
		if columns != c.columns {
			c.newTable(columns)
		}
		clearBox(c.texts)
		c.show(bill.Costs)
		if period == thisBill {
			c.showBill(bill, now)
		}
		if against != graph.Nothing {
			c.compare(bill.Costs, before, now)
		}
	})
}

func (c *Costs) show(costs graph.Costs) {
	total := noValue
	if costs.Priced {
		total = formatCost(costs.Cost)
	}
	c.total.SetText(total)
	c.energy.SetText(formatKWh(costs.KWh))
	c.origin.SetText(originNote(costs.CaughtUp, costs.Estimated))

	note := ""
	switch {
	case !costs.Priced:
		note = "There are no prices yet. Choose Prices to enter them."
	case costs.KWh < 0.99*costs.Counted:
		note = fmt.Sprintf("Recorded %.2f of %.2f kWh. The rest was used while nothing was recording, so the cost is too low.",
			costs.KWh, costs.Counted)
	}
	c.note.SetText(note)

	if c.columns != usualColumns {
		return
	}
	names := costNames(costs)
	rows := make([][]string, len(costs.Plugs))
	for i, p := range costs.Plugs {
		cost, share := noValue, noValue
		if costs.Priced {
			cost = formatCost(p.Cost)
		}
		if costs.Cost > 0 {
			share = fmt.Sprintf("%.0f %%", 100*p.Cost/costs.Cost)
		}
		rows[i] = []string{names[i], formatKWh(p.KWh), cost, share}
	}
	c.setRows(rows)
}

// setRows fills the table, and sorts it as it was.
func (c *Costs) setRows(rows [][]string) {
	column, ascending := c.table.SortColumn()
	c.table.SetRows(rows)
	if column >= 0 {
		c.table.SortBy(column, ascending)
	}
}

// costNames returns the name of each of the plugs, in the same order.
func costNames(c graph.Costs) []string {
	devices := make([]store.Device, len(c.Plugs))
	for i, p := range c.Plugs {
		devices[i] = p.Device
	}
	names := make([]string, len(devices))
	for i, d := range devices {
		names[i] = store.PlugName(devices, d.MAC)
	}
	return names
}

// compare shows the change since an earlier period.
func (c *Costs) compare(now, before graph.Costs, at time.Time) {
	earlier := map[string]graph.PlugCost{}
	for _, p := range before.Plugs {
		earlier[p.Device.MAC] = p
	}
	names := costNames(now)
	rows := make([][]string, len(now.Plugs))
	allSure := true
	for i, p := range now.Plugs {
		was := earlier[p.Device.MAC]
		sure := now.Complete(p) && before.Complete(was)
		energy, cost := noValue, noValue
		switch {
		case p.Known == 0 && was.Known == 0:
			sure = true // it isn't in either, so nothing is missing
		case was.Known == 0:
			energy, cost = "New", "New"
		case p.Known == 0:
			energy, cost = "No readings", "No readings"
		default:
			energy = formatChange(p.KWh, was.KWh, sure, formatKWh)
			cost = formatChange(p.Cost, was.Cost, sure, formatCost)
		}
		allSure = allSure && sure
		price := formatCost(p.Cost)
		if !now.Priced {
			price, cost = noValue, noValue
		}
		rows[i] = []string{names[i], formatKWh(p.KWh), energy, price, cost}
	}
	c.setRows(rows)

	if !slices.ContainsFunc(before.Plugs, func(p graph.PlugCost) bool { return p.Known > 0 }) {
		c.texts.Add(ui.NewLabel("There is nothing to compare with: no readings from " + formatSpan(before.From, before.To, at) + "."))
		return
	}
	text := "Change: " + formatChange(now.KWh, before.KWh, allSure, formatKWh)
	if now.Priced {
		text += ", " + formatChange(now.Cost, before.Cost, allSure, formatCost)
	}
	c.texts.Add(ui.NewLabel(text + ". " + formatSpan(now.From, now.To, at) + " against " + formatSpan(before.From, before.To, at) + "."))
	c.texts.Add(ui.NewLabel(missingText(now, before, at)))
}

// missingText says which period has the plug with the least readings, if that is
// why there are no percentages.
func missingText(now, before graph.Costs, at time.Time) string {
	for _, c := range []graph.Costs{before, now} {
		if text := partlyText(c, at); text != "" {
			return text + " So there is no percentage."
		}
	}
	return ""
}

// partlyText names the plug with the least readings, if any use is missing.
func partlyText(c graph.Costs, at time.Time) string {
	var least graph.PlugCost
	name, n := "", 0
	names := costNames(c)
	for i, p := range c.Plugs {
		if p.Known == 0 || c.Complete(p) {
			continue
		}
		if n == 0 || p.Known < least.Known {
			least, name = p, names[i]
		}
		n++
	}
	if n == 0 {
		return ""
	}
	others := ""
	switch {
	case n == 2:
		others = " and 1 other plug"
	case n > 2:
		others = fmt.Sprintf(" and %d other plugs", n-1)
	}
	return fmt.Sprintf("Only partly recorded in %s: %s (%s of %s)%s.",
		formatSpan(c.From, c.To, at), name, roughLength(least.Known), roughLength(c.To.Sub(c.From)), others)
}
