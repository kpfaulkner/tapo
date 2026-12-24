package ui

import (
	"context"
	"fmt"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/graph"
)

// Costs is the content of the costs tab. Like all widgets, it must only be used
// from the UI goroutine.
type Costs struct {
	app    *ui.App
	source graph.Source

	root          *ui.Container
	total, energy *ui.Label
	note          *ui.Label
	table         *ui.Table

	period graph.Period
	active bool
	loads  int // identifies the newest load, as they can finish out of order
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
		period: graph.ThisMonth,
	}
	periods := ui.NewDropdown(graph.PeriodNames(), ui.DropdownSelected(int(c.period)))
	periods.OnSelect(func(i int) {
		c.period = graph.Period(i)
		c.Refresh()
	})
	prices := ui.NewButton("Prices")
	prices.OnClick(editPrices)
	bar := newBox(ui.HBox(12))
	bar.Add(periods)
	bar.Add(prices)

	c.table = ui.NewTable([]ui.Column{
		{Title: "Plug", Weight: 3, MinWidth: 120},
		{Title: "Energy", Weight: 2, MinWidth: 95, Less: lessNumber},
		{Title: "Cost", Weight: 2, MinWidth: 95, Less: lessNumber},
		{Title: "Share", Weight: 1, MinWidth: 80, Less: lessNumber},
	})
	c.table.SetStriped(true)

	c.root.SetPadding(padding)
	c.root.Add(bar)
	c.root.Add(c.total)
	c.root.Add(c.energy)
	c.root.Add(c.note)
	c.root.Add(c.table, ui.Weight(1))
	return c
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
	load, period := c.loads, c.period
	var costs graph.Costs
	var err error
	c.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		costs, err = graph.LoadCosts(ctx, c.source, period, time.Now())
	}, func() {
		if load != c.loads {
			return
		}
		if err != nil {
			c.note.SetText("Could not work out the costs: " + err.Error())
			return
		}
		c.show(costs)
	})
}

func (c *Costs) show(costs graph.Costs) {
	total := noValue
	if costs.Priced {
		total = formatCost(costs.Cost)
	}
	c.total.SetText(total)
	c.energy.SetText(formatKWh(costs.KWh))

	note := ""
	switch {
	case !costs.Priced:
		note = "There are no prices yet. Choose Prices to enter them."
	case costs.KWh < 0.99*costs.Counted:
		note = fmt.Sprintf("Recorded %.2f of %.2f kWh. The rest was used while nothing was recording, so the cost is too low.",
			costs.KWh, costs.Counted)
	}
	c.note.SetText(note)

	rows := make([][]string, len(costs.Plugs))
	for i, p := range costs.Plugs {
		name := p.Device.Name
		if name == "" {
			name = p.Device.MAC
		}
		cost, share := noValue, noValue
		if costs.Priced {
			cost = formatCost(p.Cost)
		}
		if costs.Cost > 0 {
			share = fmt.Sprintf("%.0f %%", 100*p.Cost/costs.Cost)
		}
		rows[i] = []string{name, formatKWh(p.KWh), cost, share}
	}
	column, ascending := c.table.SortColumn()
	c.table.SetRows(rows)
	if column >= 0 {
		c.table.SortBy(column, ascending)
	}
}
