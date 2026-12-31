package ui

import (
	"fmt"
	"math"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/graph"
)

// showBill shows the bill until now, and what it will be. Unless it is also
// compared, that includes each plug.
func (c *Costs) showBill(b graph.Bill, now time.Time) {
	last := formatSpan(b.Until.AddDate(0, 0, -1), b.Until, now)
	if b.Priced {
		total := formatCost(b.Cost+b.Supply) + " so far"
		plugs := fmt.Sprintf("Plugs: %s, %s so far", formatKWh(b.KWh), formatCost(b.Cost))
		if b.HasEstimate() {
			total += ", " + formatAbout(b.Estimated+b.SupplyInAll, b.Cost+b.Supply) + " by " + last
			plugs += ", " + formatAbout(b.Estimated, b.Cost) + " in all"
		}
		if b.SupplyInAll > 0 {
			plugs += fmt.Sprintf(". Supply charge: %s so far, %s in all", formatCost(b.Supply), formatCost(b.SupplyInAll))
		}
		c.total.SetText(total)
		c.energy.SetText(plugs + ".")
	}
	c.texts.Add(ui.NewLabel(formatSpan(b.From, b.To, now) + ", bill until " + last +
		". This only covers what is plugged into your Tapo plugs, so the real bill is higher."))
	if b.Priced && !b.HasEstimate() {
		c.texts.Add(ui.NewLabel(fmt.Sprintf(
			"No estimate yet: it needs %d full days with readings, and there are %d.", graph.DaysNeeded, b.Days)))
	}
	if c.columns != billColumns {
		return
	}
	if b.Priced {
		c.note.SetText(partlyText(b.Costs, now))
	}
	names := costNames(b.Costs)
	rows := make([][]string, len(b.Plugs))
	for i, p := range b.Plugs {
		cost, estimate := noValue, noValue
		if b.Priced {
			cost = formatCost(p.Cost)
		}
		if v, ok := b.Estimates[p.Device.MAC]; ok {
			estimate = formatDollars(v, p.Cost)
		} else if b.HasEstimate() {
			estimate = "Too new"
		}
		rows[i] = []string{names[i], formatKWh(p.KWh), cost, estimate}
	}
	c.setRows(rows)
}

// formatAbout writes an estimate in words.
func formatAbout(v, soFar float64) string {
	if text := formatDollars(v, soFar); text != underDollar {
		return "about " + text
	}
	return underDollar
}

const underDollar = "under $1"

// formatDollars writes an estimate in whole dollars, as it is not more exact than
// that. It is not less than what was already used.
func formatDollars(v, soFar float64) string {
	whole := max(math.Round(v), math.Ceil(soFar))
	if v < 1 {
		return underDollar
	}
	return fmt.Sprintf("$%.0f", whole)
}
