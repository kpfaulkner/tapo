// Package graph turns recorded readings into the points and bars of a graph.
package graph

import (
	"context"
	"sort"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

// Source is where the readings come from. *store.Store is one.
type Source interface {
	Devices(ctx context.Context) ([]store.Device, error)
	Power(ctx context.Context, mac string, from, to time.Time, step time.Duration) (map[int]float64, error)
	Totals(ctx context.Context, mac string, from, to time.Time, fn func(store.Total)) error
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

	d.Energy = periods(now, spec.barStep, int(spec.length/spec.barStep))
	var prev store.Total
	err = src.Totals(ctx, mac, d.Energy[0].Start, now, func(t store.Total) {
		wh := increase(prev, t, now.Location())
		prev = t
		// The last period starting at or before the reading.
		i := sort.Search(len(d.Energy), func(i int) bool { return d.Energy[i].Start.After(t.Minute) }) - 1
		if i >= 0 {
			d.Energy[i].Value += float64(wh) / 1000
			d.Energy[i].OK = true
		}
	})
	if err != nil {
		return Data{}, err
	}
	return d, nil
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

// longGap is how far apart readings must be before the date alone shows that a
// new day started. For shorter gaps the total must also have dropped, as the
// plug's clock can be slightly behind ours at midnight.
const longGap = 10 * time.Minute

// increase returns the energy used between two totals. The plug's count starts
// again from zero each day. If the app missed the change of day, what was used
// before midnight is unknown and left out.
func increase(prev, next store.Total, loc *time.Location) int {
	if prev.DeviceID != next.DeviceID || next.TodayWh < prev.TodayWh {
		return next.TodayWh
	}
	if next.Minute.Sub(prev.Minute) > longGap {
		y1, m1, d1 := prev.Minute.In(loc).Date()
		y2, m2, d2 := next.Minute.In(loc).Date()
		if y1 != y2 || m1 != m2 || d1 != d2 {
			return next.TodayWh
		}
	}
	return next.TodayWh - prev.TodayWh
}
