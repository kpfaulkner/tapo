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

// Span returns when the period starts and ends. The end is not after now.
func (p Period) Span(now time.Time) (from, to time.Time) {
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
	Cost   float64       // in dollars
	Known  time.Duration // how much of the period this covers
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

	// The parts of KWh that were not recorded as they were used. See Origin.
	CaughtUp, Estimated float64

	From, To time.Time
}

// LoadCosts works out what each plug used and what that cost.
func LoadCosts(ctx context.Context, src Source, p Period, now time.Time) (Costs, error) {
	from, to := p.Span(now)
	return loadCosts(ctx, src, from, to, p == ThisMonth || p == PreviousMonth)
}

// loadCosts does that for any times. month says whether they are in one month and
// start with it.
func loadCosts(ctx context.Context, src Source, from, to time.Time, month bool) (Costs, error) {
	devices, err := src.Devices(ctx)
	if err != nil {
		return Costs{}, err
	}
	book, err := src.Prices(ctx)
	if err != nil {
		return Costs{}, err
	}
	c := Costs{Priced: len(book) > 0, From: from, To: to}
	for _, d := range devices {
		plug := PlugCost{Device: d}
		plug.Known, err = usage(ctx, src, d.MAC, from, to, book, func(_ time.Time, kWh, cost float64, o Origin) {
			switch o {
			case CaughtUp:
				c.CaughtUp += kWh
			case Estimated:
				c.Estimated += kWh
			}
			plug.KWh += kWh
			plug.Cost += cost
		})
		if err != nil {
			return Costs{}, err
		}
		c.Plugs = append(c.Plugs, plug)
		c.KWh += plug.KWh
		c.Cost += plug.Cost
		if month {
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
