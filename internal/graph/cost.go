package graph

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

// Period is a calendar period in local time, unlike a Range, so that it can be
// compared with a bill.
type Period int

// The periods.
const (
	Today Period = iota
	Yesterday
	ThisMonth
	PreviousMonth
)

// PeriodNames returns the name of each period, indexed by Period.
func PeriodNames() []string { return []string{"Today", "Yesterday", "This month", "Last month"} }

// span returns when the period starts and ends. The end is not after now.
func (p Period) span(now time.Time) (from, to time.Time) {
	y, m, d := now.Date()
	date := func(m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, now.Location()) }
	switch p {
	case Yesterday:
		return date(m, d-1), date(m, d)
	case ThisMonth:
		return date(m, 1), now
	case PreviousMonth:
		return date(m-1, 1), date(m, 1)
	}
	return date(m, d), now
}

// PlugCost is what one plug used.
type PlugCost struct {
	Device store.Device
	KWh    float64
	Cost   float64 // in dollars
}

// Costs is what all plugs used.
type Costs struct {
	Plugs  []PlugCost // highest cost first
	KWh    float64
	Cost   float64
	Priced bool // false if there are no prices, so all costs are zero

	// Counted is the energy according to the plugs themselves. It is only known
	// for months, and is more than KWh if some was used while nothing recorded.
	Counted float64
}

// LoadCosts works out what each plug used and what that cost.
func LoadCosts(ctx context.Context, src Source, p Period, now time.Time) (Costs, error) {
	devices, err := src.Devices(ctx)
	if err != nil {
		return Costs{}, err
	}
	book, err := src.Prices(ctx)
	if err != nil {
		return Costs{}, err
	}
	c := Costs{Priced: len(book) > 0}
	from, to := p.span(now)
	for _, d := range devices {
		plug := PlugCost{Device: d}
		if err := usage(ctx, src, d.MAC, from, to, book, func(_ time.Time, kWh, cost float64) {
			plug.KWh += kWh
			plug.Cost += cost
		}); err != nil {
			return Costs{}, err
		}
		c.Plugs = append(c.Plugs, plug)
		c.KWh += plug.KWh
		c.Cost += plug.Cost
		if p == ThisMonth || p == PreviousMonth {
			wh, err := src.MonthTotal(ctx, d.MAC, from, to)
			if err != nil {
				return Costs{}, err
			}
			c.Counted += float64(wh) / 1000
		}
	}
	slices.SortStableFunc(c.Plugs, func(a, b PlugCost) int {
		return cmp.Or(cmp.Compare(b.Cost, a.Cost), cmp.Compare(b.KWh, a.KWh))
	})
	return c, nil
}
