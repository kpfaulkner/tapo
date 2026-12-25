package graph

import "time"

// View is what the graphs cover: a Range, which moves along with the time, or fixed
// times.
type View struct {
	Range Range // also where a view with fixed times came from
	// From and To are at the edges of bars. They are zero for the Range.
	From, To time.Time

	zoomed bool // not just moved, so its length is not that of the Range
}

// Live reports whether the view is a Range, and so moves along with the time.
func (v View) Live() bool { return v.From.IsZero() }

// WholeDay reports whether the view is WholeToday or WholeYesterday.
func (v View) WholeDay() bool {
	return v.Live() && (v.Range == WholeToday || v.Range == WholeYesterday)
}

// ShowsNow reports whether the view is a Range that includes now.
func (v View) ShowsNow() bool { return v.Live() && v.Range != WholeYesterday }

// fixed returns a WholeDay with the times it has now, and other views as they are.
func (v View) fixed(now time.Time) View {
	if v.WholeDay() {
		v.From = alignDown(now, day)
		if v.Range == WholeYesterday {
			v.From = v.From.AddDate(0, 0, -1)
		}
		v.To = Next(v.From, day)
	}
	return v
}

// detail is how long each point and bar is.
type detail struct{ step, barStep time.Duration }

// details gives the detail for lengths up to a limit. Lengths of days have some
// room, as a day is an hour longer when daylight saving time ends.
var details = []struct {
	upTo time.Duration
	detail
}{
	{2 * time.Hour, detail{time.Minute, 5 * time.Minute}},
	{8 * time.Hour, detail{3 * time.Minute, 15 * time.Minute}},
	{36 * time.Hour, detail{5 * time.Minute, time.Hour}},
	{4 * day, detail{15 * time.Minute, 3 * time.Hour}},
	{8 * day, detail{30 * time.Minute, day}},
	{16 * day, detail{time.Hour, day}},
}

func detailFor(length time.Duration) detail {
	for _, d := range details {
		if length <= d.upTo {
			return d.detail
		}
	}
	return detail{2 * time.Hour, day}
}

func (v View) detail() detail {
	if v.Live() {
		return detail{ranges[v.Range].step, ranges[v.Range].barStep}
	}
	return detailFor(v.To.Sub(v.From))
}

// layout returns the empty points and bars, and until when there can be readings.
func (v View) layout(now time.Time) (points, bars []Point, end time.Time) {
	d := v.detail()
	v = v.fixed(now)
	if v.Live() {
		length := ranges[v.Range].length
		return periods(now, d.step, int(length/d.step)), periods(now, d.barStep, int(length/d.barStep)), now
	}
	between := func(step time.Duration) (out []Point) {
		for t := v.From; t.Before(v.To); t = Next(t, step) {
			out = append(out, Point{Start: t})
		}
		return out
	}
	end = v.To
	if now.Before(end) {
		end = now
	}
	return between(d.step), between(d.barStep), end
}

// Next returns when the period after the one starting at t starts.
func Next(t time.Time, step time.Duration) time.Time {
	if step == day {
		y, m, d := t.Date()
		return time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
	}
	return t.Add(step)
}

// alignDown returns the start of the period that holds t. They start on whole
// steps of the local day.
func alignDown(t time.Time, step time.Duration) time.Time {
	if step == day {
		y, m, d := t.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
	}
	sinceMidnight := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
	return t.Truncate(time.Minute).Add(-(sinceMidnight % step))
}

// bounds returns when the bars start and end.
func (v View) bounds(now time.Time) (from, to time.Time) {
	v = v.fixed(now)
	if !v.Live() {
		return v.From, v.To
	}
	_, bars, _ := v.layout(now)
	return bars[0].Start, Next(bars[len(bars)-1].Start, v.detail().barStep)
}

func wholeDays(from, to time.Time) bool {
	return alignDown(from, day).Equal(from) && alignDown(to, day).Equal(to)
}

// shift returns t moved by the time between from and to, n times. If those are
// whole days, it moves by days, which are not all 24 hours.
func shift(t, from, to time.Time, n int) time.Time {
	length := to.Sub(from)
	if wholeDays(from, to) {
		return t.AddDate(0, 0, n*int(length.Round(day)/day))
	}
	return t.Add(time.Duration(n) * length)
}

// Earlier returns the view of the same length just before this one.
func (v View) Earlier(now time.Time) View {
	from, to := v.bounds(now)
	return View{Range: v.Range, From: shift(from, from, to, -1), To: from, zoomed: v.zoomed}.settle(now)
}

// settle turns a view that was moved to where its Range is into that Range.
func (v View) settle(now time.Time) View {
	r := View{Range: v.Range}
	if f := r.fixed(now); !v.zoomed && r.WholeDay() && f.From.Equal(v.From) && f.To.Equal(v.To) {
		return r
	}
	return v
}

// Later returns the view of the same length just after this one, but not past
// now. There, a Range that was only moved is live again.
func (v View) Later(now time.Time) View {
	if v.ShowsNow() {
		return v
	}
	v = v.fixed(now)
	step := v.detail().barStep
	if wholeDays(v.From, v.To) {
		step = day // after yesterday comes today, not the last 24 hours
	}
	end := Next(alignDown(now, step), step)
	to := shift(v.To, v.From, v.To, 1)
	if to.Before(end) {
		return View{Range: v.Range, From: v.To, To: to, zoomed: v.zoomed}.settle(now)
	}
	if !v.zoomed && v.Range != WholeYesterday {
		return View{Range: v.Range}
	}
	return View{Range: v.Range, From: shift(end, v.From, v.To, -1), To: end, zoomed: v.zoomed}
}

// HasEarlier reports whether there are readings before the view. first is the
// first there is, or zero.
func (v View) HasEarlier(first, now time.Time) bool {
	from, _ := v.bounds(now)
	return !first.IsZero() && first.Before(from)
}

// HasLater reports whether the view ends before now.
func (v View) HasLater(now time.Time) bool {
	return !v.ShowsNow() && !v.fixed(now).To.After(now)
}

// minZoom is the shortest view, as there is one reading a minute.
const minZoom = 10 * time.Minute

// Zoom returns a view of the given times, widened to whole bars.
func (v View) Zoom(from, to time.Time) View {
	if short := minZoom - to.Sub(from); short > 0 {
		from = from.Add(-short / 2).Truncate(time.Minute)
		to = from.Add(minZoom)
	}
	// Widening it can change the length of the bars.
	for range 10 {
		step := detailFor(to.Sub(from)).barStep
		start, end := alignDown(from, step), alignDown(to, step)
		if end.Before(to) {
			end = Next(end, step)
		}
		if start.Equal(from) && end.Equal(to) {
			break
		}
		from, to = start, end
	}
	return View{Range: v.Range, From: from, To: to, zoomed: true}
}
