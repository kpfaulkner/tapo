// Package graph turns recorded readings into the points and bars of a graph.
package graph

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

// Source is where the readings come from. *store.Store is one.
type Source interface {
	Devices(ctx context.Context) ([]store.Device, error)
	Power(ctx context.Context, mac string, from, to time.Time, step time.Duration) (map[int]float64, error)
	Totals(ctx context.Context, mac string, from, to time.Time, fn func(store.Total)) error
	MonthTotal(ctx context.Context, mac string, from, to time.Time) (int, error)
	Prices(ctx context.Context) (price.Book, error)
}

// Range is a period that ends now.
type Range int

// The ranges, shortest first.
const (
	LastHour Range = iota
	LastDay
	LastWeek
	LastMonth
)

// day stands for a calendar day, which is not always 24 hours.
const day = 24 * time.Hour

var ranges = []struct {
	name          string
	length        time.Duration
	step, barStep time.Duration
}{
	LastHour:  {"Last hour", time.Hour, time.Minute, 5 * time.Minute},
	LastDay:   {"Last day", day, 5 * time.Minute, time.Hour},
	LastWeek:  {"Last week", 7 * day, 30 * time.Minute, day},
	LastMonth: {"Last month", 30 * day, 2 * time.Hour, day},
}

// RangeNames returns the name of each range, indexed by Range.
func RangeNames() []string {
	out := make([]string, len(ranges))
	for i, r := range ranges {
		out[i] = r.name
	}
	return out
}

// Point is the value of a period starting at Start. OK is false if there are no
// readings for it, which is not the same as zero.
type Point struct {
	Start time.Time
	Value float64
	OK    bool
}

// Data is what the graphs show.
type Data struct {
	Devices []store.Device
	Power   []Point // average, in watts
	Energy  []Point // used, in kWh
	Cost    []Point // of that energy, in dollars. Never OK if there are no prices.
	Priced  bool    // whether there are any prices
}

// Load reads the data for one plug, or for all of them if mac is empty. Hours
// and days are those of now's time zone.
func Load(ctx context.Context, src Source, mac string, r Range, now time.Time) (Data, error) {
	var d Data
	var err error
	if d.Devices, err = src.Devices(ctx); err != nil {
		return Data{}, err
	}
	spec := ranges[r]
	d.Power = periods(now, spec.step, int(spec.length/spec.step))
	power, err := src.Power(ctx, mac, d.Power[0].Start, now, spec.step)
	if err != nil {
		return Data{}, err
	}
	for i, mw := range power {
		if i < len(d.Power) {
			d.Power[i].Value, d.Power[i].OK = mw/1000, true
		}
	}

	book, err := src.Prices(ctx)
	if err != nil {
		return Data{}, err
	}
	d.Priced = len(book) > 0
	d.Energy = periods(now, spec.barStep, int(spec.length/spec.barStep))
	d.Cost = slices.Clone(d.Energy)
	err = usage(ctx, src, mac, d.Energy[0].Start, now, book, func(at time.Time, kWh, cost float64) {
		// The last period starting at or before then.
		i := sort.Search(len(d.Energy), func(i int) bool { return d.Energy[i].Start.After(at) }) - 1
		d.Energy[i].Value += kWh
		d.Energy[i].OK = true
		d.Cost[i].Value += cost
		d.Cost[i].OK = d.Priced
	})
	if err != nil {
		return Data{}, err
	}
	return d, nil
}

// usage calls fn with all the energy used from one time to another, and its cost
// in dollars. An empty mac means all plugs.
func usage(ctx context.Context, src Source, mac string, from, to time.Time, book price.Book,
	fn func(at time.Time, kWh, cost float64)) error {
	var prev store.Total
	return src.Totals(ctx, mac, from, to, func(t store.Total) {
		use(prev, t, to.Location(), func(at time.Time, wh float64) {
			if at.Before(from) {
				return
			}
			perKWh, _ := book.At(at)
			fn(at, wh/1000, wh/1000*float64(perKWh)/1e6)
		})
		prev = t
	})
}

// periods returns n periods of the given length, the last one holding now. They
// start on whole steps of the local day.
func periods(now time.Time, step time.Duration, n int) []Point {
	out := make([]Point, n)
	y, m, d := now.Date()
	sinceMidnight := time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute
	last := now.Truncate(time.Minute).Add(-(sinceMidnight % step))
	for i := range out {
		back := n - 1 - i
		if step == day {
			out[i].Start = time.Date(y, m, d-back, 0, 0, 0, 0, now.Location())
		} else {
			out[i].Start = last.Add(-time.Duration(back) * step)
		}
	}
	return out
}

// longGap is how far apart readings must be before the energy used between them
// is spread over that time. For shorter gaps a new day only shows as a drop in
// the total, as the plug's clock can be slightly behind ours at midnight.
const longGap = 10 * time.Minute

// use calls fn with the energy used between two totals, in Wh, and when. After a
// long gap that is an estimate: it is spread evenly. The plug's count starts again
// from zero each day, so if the app missed the change of day, what was used
// before midnight is unknown and left out.
func use(prev, next store.Total, loc *time.Location, fn func(at time.Time, wh float64)) {
	at := next.Minute.In(loc)
	y, m, d := at.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)

	wh, from := next.TodayWh, midnight
	if prev.DeviceID == next.DeviceID {
		gap := next.Minute.Sub(prev.Minute)
		if gap <= longGap || !prev.Minute.Before(midnight) {
			if next.TodayWh >= prev.TodayWh {
				wh -= prev.TodayWh
			}
			from = prev.Minute.In(loc).Add(time.Minute)
		}
		if gap <= longGap {
			from = at
		}
	}
	n := int(at.Sub(from)/time.Minute) + 1
	for i := range n {
		fn(from.Add(time.Duration(i)*time.Minute), float64(wh)/float64(n))
	}
}
