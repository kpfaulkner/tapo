package graph

import (
	"context"
	"slices"
	"time"
)

// Against is the earlier time that a Period is compared with.
type Against int

// What a period can be compared with.
const (
	Nothing Against = iota
	PeriodBefore
	YearBefore
)

// AgainstNames returns the name of each Against, indexed by it.
func AgainstNames() []string {
	return []string{"No comparison", "The period before", "Same time last year"}
}

// Back is how far back the graphs are compared, in days. These are whole weeks if
// they are longer than one, so that weekends are compared with weekends.
type Back int

// The choices for Back.
const (
	NotBack   Back = 0
	DayBack   Back = 1
	WeekBack  Back = 7
	MonthBack Back = 28
	YearBack  Back = 364
)

// HasYear reports whether readings go back far enough to compare years. first is
// the first there is, or zero.
func HasYear(first, now time.Time) bool {
	return !first.IsZero() && first.Before(now.AddDate(-1, 0, 0))
}

// monthsBack returns the same date and time in an earlier month. If that month is
// too short, it returns its end.
func monthsBack(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	end := time.Date(y, m-time.Month(n)+1, 1, 0, 0, 0, 0, t.Location())
	if d > end.AddDate(0, 0, -1).Day() {
		return end
	}
	return time.Date(y, m-time.Month(n), d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

// SpanBefore returns the times to compare a period with. If the period has not
// ended, they are the same part of the earlier one.
func (p Period) SpanBefore(a Against, now time.Time) (from, to time.Time) {
	from, to = p.Span(now)
	if p == ThisMonth || p == PreviousMonth {
		n := 1
		if a == YearBefore {
			n = 12
		}
		return monthsBack(from, n), monthsBack(to, n)
	}
	// 29 February is compared with the 28th.
	days := 1
	if a == YearBefore {
		last := monthsBack(from, 12)
		if last.Day() != from.Day() {
			last = last.AddDate(0, 0, -1)
		}
		y, m, d := last.Date()
		days = int(date(from).Sub(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)) / day)
	}
	return from.AddDate(0, 0, -days), to.AddDate(0, 0, -days)
}

// date returns the date of t in UTC, where all days are 24 hours.
func date(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// complete reports whether so much of a period was recorded that a percentage
// makes sense.
func complete(known, length time.Duration) bool {
	return length-known <= max(length/10, longGap)
}

// Complete reports whether nearly all use of a plug was recorded.
func (c Costs) Complete(p PlugCost) bool { return complete(p.Known, c.To.Sub(c.From)) }

// LoadCostsBefore works out the costs that those of p are compared with.
func LoadCostsBefore(ctx context.Context, src Source, p Period, a Against, now time.Time) (Costs, error) {
	from, to := p.SpanBefore(a, now)
	return loadCosts(ctx, src, from, to, p == ThisMonth || p == PreviousMonth)
}

// earlierStarts returns the starts of periods some days earlier, at the same time
// of the clock. When daylight saving time changes, some don't exist, and others
// would come twice. Those are not ok, and start with the next so that all are in
// order.
func earlierStarts(points []Point, back Back) (out []Point, ok []bool) {
	out, ok = slices.Clone(points), make([]bool, len(points))
	for i := len(points) - 1; i >= 0; i-- {
		t := points[i].Start
		b := t.AddDate(0, 0, -int(back))
		ok[i] = b.Hour() == t.Hour() && b.Minute() == t.Minute()
		if i+1 < len(points) && (!ok[i] || !b.Before(out[i+1].Start)) {
			b, ok[i] = out[i+1].Start, false
		}
		out[i].Start = b
	}
	return out, ok
}

// LoadBefore reads what Load does, but some days earlier. Its points and bars
// match those of Load, with their own start times, and end at the same time of
// the clock as now.
func LoadBefore(ctx context.Context, src Source, v View, back Back, now time.Time) (Data, error) {
	devices, err := src.Devices(ctx)
	if err != nil {
		return Data{}, err
	}
	book, err := src.Prices(ctx)
	if err != nil {
		return Data{}, err
	}
	points, bars, end := v.layout(now)
	detail := v.detail()
	end = end.AddDate(0, 0, -int(back))
	earlier, ok := earlierStarts(points, back)
	bars, _ = earlierStarts(bars, back)
	d := Data{Priced: len(book) > 0, PerKWh: averagePrices(book, earlier, detail.step, end),
		Step: detail.step, BarStep: detail.barStep, From: bars[0].Start, To: end}
	// The points are only evenly spaced between changes of daylight saving time. This
	// calls fn with each part of them, and its end.
	parts := func(points []Point, fn func(part []Point, to time.Time) error) error {
		for i := 0; i < len(earlier); {
			if !ok[i] {
				i++
				continue
			}
			n := 1
			for i+n < len(earlier) && ok[i+n] && earlier[i+n].Start.Sub(earlier[i+n-1].Start) == detail.step {
				n++
			}
			to := earlier[i+n-1].Start.Add(detail.step)
			if end.Before(to) {
				to = end
			}
			if err := fn(points[i:i+n], to); err != nil {
				return err
			}
			i += n
		}
		return nil
	}
	for _, device := range devices {
		s := Series{Device: device, Power: slices.Clone(earlier), Energy: slices.Clone(bars)}
		if err := parts(s.Power, func(part []Point, to time.Time) error {
			return loadPower(ctx, src, device.MAC, detail.step, to, part)
		}); err != nil {
			return Data{}, err
		}
		if err := loadUsage(ctx, src, book, end, &s); err != nil {
			return Data{}, err
		}
		d.Plugs = append(d.Plugs, s)
	}
	err = d.loadPeaks(func(macs []string, sum []Point) error {
		return parts(sum, func(part []Point, to time.Time) error {
			return loadPeaks(ctx, src, macs, detail.step, to, part)
		})
	})
	return d, err
}
