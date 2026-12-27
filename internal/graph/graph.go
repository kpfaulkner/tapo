// Package graph turns recorded readings into the points and bars of a graph.
package graph

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

// Source is where the readings come from. *store.Store is one.
type Source interface {
	Devices(ctx context.Context) ([]store.Device, error)
	Power(ctx context.Context, mac string, from, to time.Time, step time.Duration) (map[int]store.Power, error)
	PeakTogether(ctx context.Context, macs []string, from, to time.Time, step time.Duration) (map[int]float64, error)
	Totals(ctx context.Context, mac string, from, to time.Time, fn func(store.Total)) error
	First(ctx context.Context) (time.Time, error)
	Hours(ctx context.Context, mac string, from time.Time) ([]store.Hour, error)
	GapPower(ctx context.Context, mac string, from, to time.Time) ([]store.PowerAt, error)
	MonthTotal(ctx context.Context, mac string, from, to time.Time) (int, error)
	Prices(ctx context.Context) (price.Book, error)
	Cycle(ctx context.Context) (price.Cycle, error)
}

// Range is a period that moves along with the time. Most end now, but WholeToday and
// WholeYesterday are whole days, from midnight to midnight. Today's includes the time to
// come.
type Range int

// The ranges, in the order in which they are offered.
const (
	LastHour Range = iota
	LastDay
	WholeToday
	WholeYesterday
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
	LastHour:       {"Last hour", time.Hour, time.Minute, 5 * time.Minute},
	LastDay:        {"Last 24 hours", day, 5 * time.Minute, time.Hour},
	WholeToday:     {"Today", day, 5 * time.Minute, time.Hour},
	WholeYesterday: {"Yesterday", day, 5 * time.Minute, time.Hour},
	LastWeek:       {"Last 7 days", 7 * day, 30 * time.Minute, day},
	LastMonth:      {"Last 30 days", 30 * day, 2 * time.Hour, day},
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
	// FromPlug is for power that was not recorded, but comes from the plug's own
	// history: what it measured every PowerStep, rather than an average.
	FromPlug bool
	// Peak is the highest power during the period, of any whole minute or in the
	// plug's own history. Only power has it. It is 0 if it is not known, as for
	// plugs that were added up by Combine.
	Peak float64
}

// Separate is how many plugs the graphs show on their own. Any more are added up.
const Separate = 8

// Series is what the graphs show of one plug, or of several combined.
type Series struct {
	Device store.Device
	Power  []Point // average, in watts
	Energy []Point // used, in kWh
	Cost   []Point // of that energy, in dollars. Never OK if there are no prices.
	// CaughtUp and Estimated are the parts of Energy that were not recorded as they
	// were used. See Origin.
	CaughtUp, Estimated []Point
	// CostSoFar has the same periods as Power. Each is the cost in dollars from
	// the start of the first period to the end of that one. It is OK from the first
	// known use until now, also while there are no readings, and never without prices.
	CostSoFar []Point
	// Known is for how long the use in the bars was recorded, and Complete whether
	// that is nearly all of it.
	Known    time.Duration
	Complete bool
}

// Data is what the graphs show. There is always a series for every plug, and
// they all have the same periods.
type Data struct {
	Plugs  []Series // in the order they were first seen
	Priced bool     // whether there are any prices
	// PerKWh is the average price in dollars during each point of Power. It is
	// empty if there are no prices.
	PerKWh []float64

	Step, BarStep time.Duration // the length of each point and bar
	First         time.Time     // the first reading there is, or zero
	From, To      time.Time     // what the bars cover, without the time after now

	peaks, restPeaks []Point // for Combined and Rest, or empty if not known
}

// Combined adds up all plugs.
func (d Data) Combined() Series { return withPeaks(Combine(d.Plugs), d.peaks) }

// Rest adds up the plugs after the first Separate.
func (d Data) Rest() Series { return withPeaks(Combine(d.Plugs[Separate:]), d.restPeaks) }

func withPeaks(s Series, peaks []Point) Series {
	for i, p := range peaks {
		s.Power[i].Peak = p.Peak
	}
	return s
}

// Load reads the data in the view for every plug. Hours and days are those of now's time
// zone.
func Load(ctx context.Context, src Source, v View, now time.Time) (Data, error) {
	devices, err := src.Devices(ctx)
	if err != nil {
		return Data{}, err
	}
	book, err := src.Prices(ctx)
	if err != nil {
		return Data{}, err
	}
	first, err := src.First(ctx)
	if err != nil {
		return Data{}, err
	}
	points, bars, end := v.layout(now)
	detail := v.detail()
	d := Data{Priced: len(book) > 0, PerKWh: averagePrices(book, points, detail.step, now),
		Step: detail.step, BarStep: detail.barStep, First: first, From: bars[0].Start, To: end}
	for _, device := range devices {
		s := Series{Device: device, Power: slices.Clone(points), Energy: slices.Clone(bars)}
		if err := loadPower(ctx, src, device.MAC, detail.step, end, s.Power); err != nil {
			return Data{}, err
		}
		if err := loadUsage(ctx, src, book, end, &s); err != nil {
			return Data{}, err
		}
		d.Plugs = append(d.Plugs, s)
	}
	err = d.loadPeaks(func(macs []string, sum []Point) error {
		return loadPeaks(ctx, src, macs, detail.step, end, sum)
	})
	return d, err
}

// loadPeaks finds the peaks of plugs that are added up. load does so for some of
// them, given their combined power.
func (d *Data) loadPeaks(load func(macs []string, sum []Point) error) error {
	find := func(plugs []Series) ([]Point, error) {
		sum := Combine(plugs).Power
		if len(plugs) < 2 {
			return sum, nil // Combine keeps the peaks of a single one
		}
		var macs []string
		for _, p := range plugs {
			macs = append(macs, p.Device.MAC)
		}
		return sum, load(macs, sum)
	}
	var err error
	if d.peaks, err = find(d.Plugs); err != nil || len(d.Plugs) <= Separate {
		return err
	}
	d.restPeaks, err = find(d.Plugs[Separate:])
	return err
}

// averagePrices returns the average price in dollars during each point of the
// power graph. The price can change within one. Only the time until now counts.
func averagePrices(book price.Book, points []Point, step time.Duration, now time.Time) []float64 {
	if len(book) == 0 {
		return nil
	}
	out := make([]float64, len(points))
	for i, p := range points {
		var sum price.Micro
		minutes := 0
		for t := p.Start; t.Before(p.Start.Add(step)) && (minutes == 0 || t.Before(now)); t = t.Add(time.Minute) {
			perKWh, _ := book.At(t)
			sum += perKWh
			minutes++
		}
		out[i] = float64(sum) / float64(minutes) / 1e6
	}
	return out
}

// loadPower fills in the empty points, which are step long, with readings until end.
// Points without any get what the plug remembers.
func loadPower(ctx context.Context, src Source, mac string, step time.Duration, end time.Time, points []Point) error {
	power, err := src.Power(ctx, mac, points[0].Start, end, step)
	if err != nil {
		return err
	}
	for i, p := range power {
		if i < len(points) {
			points[i].Value, points[i].Peak, points[i].OK = p.Average/1000, p.Peak/1000, true
		}
	}

	remembered, err := src.GapPower(ctx, mac, points[0].Start.Add(1-plug.PowerStep), end)
	if err != nil {
		return err
	}
	counts := make([]int, len(points))
	for _, p := range remembered {
		if !p.OK {
			continue
		}
		eachPoint(points, step, p.At, end, func(i int) {
			if points[i].OK && !points[i].FromPlug {
				return
			}
			watts := float64(p.Watts)
			counts[i]++
			points[i].Value += (watts - points[i].Value) / float64(counts[i])
			points[i].Peak = max(points[i].Peak, watts)
			points[i].OK, points[i].FromPlug = true, true
		})
	}
	return nil
}

// eachPoint calls fn with the points for which a plug remembers its power at a time.
// It is taken to last until the next one, which can be several points.
func eachPoint(points []Point, step time.Duration, at, end time.Time, fn func(i int)) {
	for t := at; t.Before(at.Add(plug.PowerStep)) && t.Before(end); t = t.Add(min(step, plug.PowerStep)) {
		if i := periodAt(points, t); i >= 0 && t.Before(points[i].Start.Add(step)) {
			fn(i)
		}
	}
}

// loadPeaks fills in the peaks of several plugs together, given their combined
// power.
func loadPeaks(ctx context.Context, src Source, macs []string, step time.Duration, end time.Time, sum []Point) error {
	from := sum[0].Start
	peaks, err := src.PeakTogether(ctx, macs, from, end, step)
	if err != nil {
		return err
	}
	for i, mw := range peaks {
		if i < len(sum) {
			sum[i].Peak = mw / 1000
		}
	}

	remembered := map[time.Time]float64{} // all plugs added up
	for _, mac := range macs {
		power, err := src.GapPower(ctx, mac, from.Add(1-plug.PowerStep), end)
		if err != nil {
			return err
		}
		for _, p := range power {
			if p.OK {
				remembered[p.At] += float64(p.Watts)
			}
		}
	}
	for at, watts := range remembered {
		eachPoint(sum, step, at, end, func(i int) {
			if sum[i].FromPlug {
				sum[i].Peak = max(sum[i].Peak, watts)
			}
		})
	}
	// Plugs can have readings at different times. The peak is never below the average.
	for i, p := range sum {
		if p.OK {
			sum[i].Peak = max(p.Peak, p.Value)
		}
	}
	return nil
}

// loadUsage fills in the empty bars of s, and the costs, with readings until end.
func loadUsage(ctx context.Context, src Source, book price.Book, end time.Time, s *Series) error {
	empty := func(points []Point) []Point {
		out := make([]Point, len(points))
		for i, p := range points {
			out[i].Start = p.Start
		}
		return out
	}
	s.Cost, s.CostSoFar = empty(s.Energy), empty(s.Power)
	s.CaughtUp, s.Estimated = empty(s.Energy), empty(s.Energy)
	// The points and the bars don't start at the same time.
	from := s.Energy[0].Start
	if s.Power[0].Start.Before(from) {
		from = s.Power[0].Start
	}
	priced := len(book) > 0
	known, err := usage(ctx, src, s.Device.MAC, from, end, book, func(at time.Time, kWh, cost float64, o Origin) {
		if i := periodAt(s.Energy, at); i >= 0 {
			addOrigin(s.CaughtUp, s.Estimated, i, kWh, o)
			s.Energy[i].Value += kWh
			s.Energy[i].OK = true
			s.Cost[i].Value += cost
			s.Cost[i].OK = priced
		}
		if i := periodAt(s.CostSoFar, at); i >= 0 {
			s.CostSoFar[i].Value += cost
			s.CostSoFar[i].OK = priced
		}
	})
	s.Known, s.Complete = known, complete(known, end.Sub(from))
	for i := 1; i < len(s.CostSoFar); i++ {
		before := s.CostSoFar[i-1]
		s.CostSoFar[i].Value += before.Value
		s.CostSoFar[i].OK = s.CostSoFar[i].OK || before.OK && !s.CostSoFar[i].Start.After(end)
	}
	return err
}

// addOrigin adds energy to period i of the points for its origin, if there are any.
func addOrigin(caughtUp, estimated []Point, i int, kWh float64, o Origin) {
	switch o {
	case CaughtUp:
		caughtUp[i].Value += kWh
		caughtUp[i].OK = true
	case Estimated:
		estimated[i].Value += kWh
		estimated[i].OK = true
	}
}

// periodAt returns the index of the last period starting at or before a time, or
// -1 if they all start later.
func periodAt(points []Point, at time.Time) int {
	return sort.Search(len(points), func(i int) bool { return points[i].Start.After(at) }) - 1
}

// Combine adds up plugs from the same Data. A period has a value if any of them
// has one. It can't tell the peak of several, as each has its own at another time.
func Combine(plugs []Series) Series {
	add := func(points func(Series) []Point) []Point {
		var sum []Point
		for _, p := range plugs {
			if sum == nil {
				sum = slices.Clone(points(p))
				continue
			}
			for i, v := range points(p) {
				sum[i].Value += v.Value
				sum[i].OK = sum[i].OK || v.OK
				sum[i].FromPlug = sum[i].FromPlug || v.FromPlug
				sum[i].Peak = 0
			}
		}
		return sum
	}
	return Series{
		Power:     add(func(s Series) []Point { return s.Power }),
		Energy:    add(func(s Series) []Point { return s.Energy }),
		Cost:      add(func(s Series) []Point { return s.Cost }),
		CostSoFar: add(func(s Series) []Point { return s.CostSoFar }),
		CaughtUp:  add(func(s Series) []Point { return s.CaughtUp }),
		Estimated: add(func(s Series) []Point { return s.Estimated }),
	}
}

// usage calls fn with all the energy a plug used from one time to another, its cost
// in dollars, and how that is known. known is how much of that time this covers.
func usage(ctx context.Context, src Source, mac string, from, to time.Time, book price.Book,
	fn func(at time.Time, kWh, cost float64, o Origin)) (known time.Duration, err error) {
	err = usageAndSpans(ctx, src, mac, from, to, book, fn, func(start, end time.Time) { known += end.Sub(start) })
	return known, err
}

// usageAndSpans is like usage, but calls span with each time that is covered.
func usageAndSpans(ctx context.Context, src Source, mac string, from, to time.Time, book price.Book,
	fn func(at time.Time, kWh, cost float64, o Origin), span func(start, end time.Time)) error {
	// All hours of a day are needed to divide the use in a gap, also those before
	// from.
	hours, err := loadHours(ctx, src, mac, alignDown(from.In(to.Location()), day))
	if err != nil {
		return err
	}
	var prev *store.Total
	return src.Totals(ctx, mac, from, to, func(t store.Total) {
		use(prev, t, to.Location(), hours, func(at time.Time, wh float64, o Origin) {
			if at.Before(from) || !at.Before(to) {
				return
			}
			perKWh, _ := book.At(at)
			fn(at, wh/1000, wh/1000*float64(perKWh)/1e6, o)
		}, func(start, end time.Time) {
			if start.Before(from) {
				start = from
			}
			if to.Before(end) {
				end = to
			}
			if start.Before(end) {
				span(start, end)
			}
		})
		prev = &t
	})
}

// periods returns n periods of the given length, the last one holding now. They
// start on whole steps of the local day.
func periods(now time.Time, step time.Duration, n int) []Point {
	out := make([]Point, n)
	last := alignDown(now, step)
	for i := range out {
		back := n - 1 - i
		if step == day {
			out[i].Start = last.AddDate(0, 0, -back)
		} else {
			out[i].Start = last.Add(-time.Duration(back) * step)
		}
	}
	return out
}

// LongGap is how far apart readings must be before it is not known when the energy
// between them was used. For shorter gaps a new day only shows as a drop in the
// total, as the plug's clock can be slightly behind ours at midnight.
const LongGap = 10 * time.Minute

const longGap = LongGap

// use calls fn with the energy used between two totals, in Wh, and when. After a
// long gap that comes from the plug's own history, if hours has it. Otherwise it is
// an estimate: the use is spread evenly. The plug's count starts again from zero
// each day, so without that history, what was used before a midnight in a gap is
// unknown and left out. prev is nil for the first reading ever. It calls span with
// each time for which the use is known.
func use(prev *store.Total, next store.Total, loc *time.Location, hours plugHours,
	fn func(at time.Time, wh float64, o Origin), span func(start, end time.Time)) {
	at := next.Minute.In(loc)
	midnight := alignDown(at, day)
	wh := next.TodayWh
	if prev == nil {
		useInGap(midnight, midnight, at, float64(wh), nil, fn, span)
		return
	}
	gap := next.Minute.Sub(prev.Minute)
	if (gap <= longGap || !prev.Minute.Before(midnight)) && wh >= prev.TodayWh {
		wh -= prev.TodayWh
	}
	from := prev.Minute.In(loc).Add(time.Minute)
	if gap <= longGap {
		fn(at, float64(wh), Recorded)
		span(from, at.Add(time.Minute))
		return
	}
	useInGap(from, midnight, at, float64(wh), hours, fn, span)
}
