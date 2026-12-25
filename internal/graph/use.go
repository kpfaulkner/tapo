package graph

import (
	"context"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

// Use is the energy a plug used in each hour or day, and its cost.
type Use struct {
	Device store.Device
	Energy []Point // in kWh
	Cost   []Point // in dollars. Never OK if there are no prices.
	// The parts of Energy that were not recorded as they were used. See Origin.
	CaughtUp, Estimated []Point
}

// LoadUse works out what each plug used in every local day between two times, or
// in every hour. It adds up to the same as LoadCosts.
func LoadUse(ctx context.Context, src Source, hourly bool, from, to time.Time) ([]Use, error) {
	devices, err := src.Devices(ctx)
	if err != nil {
		return nil, err
	}
	book, err := src.Prices(ctx)
	if err != nil {
		return nil, err
	}
	step := day
	if hourly {
		step = time.Hour
	}
	var periods []Point
	for t := alignDown(from, step); t.Before(to); t = Next(t, step) {
		periods = append(periods, Point{Start: t})
	}
	var out []Use
	for _, d := range devices {
		u := Use{Device: d, Energy: append([]Point(nil), periods...), Cost: append([]Point(nil), periods...),
			CaughtUp: append([]Point(nil), periods...), Estimated: append([]Point(nil), periods...)}
		_, err := usage(ctx, src, d.MAC, from, to, book, func(at time.Time, kWh, cost float64, o Origin) {
			i := periodAt(periods, at)
			addOrigin(u.CaughtUp, u.Estimated, i, kWh, o)
			u.Energy[i].Value += kWh
			u.Energy[i].OK = true
			u.Cost[i].Value += cost
			u.Cost[i].OK = len(book) > 0
		})
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}
