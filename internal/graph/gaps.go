package graph

import (
	"context"
	"slices"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
)

// Origin is how it is known when energy was used.
type Origin int

const (
	Recorded  Origin = iota // to the minute, from the readings
	CaughtUp                // to the hour, from the plug's own history
	Estimated               // only in total, and spread evenly
)

// plugHours has the hours from a plug's own history, by their start in Unix seconds.
type plugHours map[int64]store.Hour

func loadHours(ctx context.Context, src Source, mac string, from time.Time) (plugHours, error) {
	list, err := src.Hours(ctx, mac, from)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	out := plugHours{}
	for _, h := range list {
		out[h.Start.Unix()] = h
	}
	return out, nil
}

// perMinute returns the use in Wh during a minute without readings.
func (p plugHours) perMinute(t time.Time) (wh float64, ok bool) {
	if len(p) == 0 {
		return 0, false
	}
	h, ok := p[alignDown(t, time.Hour).Unix()]
	if !ok || h.GapMinutes <= 0 {
		return 0, false
	}
	return float64(h.GapWh) / float64(h.GapMinutes), true
}

// useInGap is what use does for a gap that is longer than longGap, from the minute
// after prev to that of at. wh is the known use since midnight, or since prev if
// that was later.
func useInGap(from, midnight, at time.Time, wh float64, hours plugHours,
	fn func(at time.Time, wh float64, o Origin), span func(start, end time.Time)) {
	// Before midnight only the plug's history knows the use.
	for ; from.Before(midnight); from = from.Add(time.Minute) {
		if use, ok := hours.perMinute(from); ok {
			fn(from, use, CaughtUp)
			span(from, from.Add(time.Minute))
		}
	}

	// After it the total is exact, and the history says how to divide it. Minutes
	// without history get an even part of what is left.
	var known float64
	covered, minutes := 0, 0
	for t := from; !t.After(at); t = t.Add(time.Minute) {
		if use, ok := hours.perMinute(t); ok {
			known += use
			covered++
		}
		minutes++
	}
	scale, even := 1.0, 0.0
	switch rest := wh - known; {
	case known == 0 && wh > 0 && covered == minutes:
		hours = nil // the history says nothing about this use
		even = wh / float64(minutes)
	case rest < 0 || covered == minutes:
		if known > 0 {
			scale = wh / known
		}
	default:
		even = rest / float64(minutes-covered)
	}
	for t := from; !t.After(at); t = t.Add(time.Minute) {
		if use, ok := hours.perMinute(t); ok {
			fn(t, use*scale, CaughtUp)
		} else {
			fn(t, even, Estimated)
		}
	}
	span(from, at.Add(time.Minute))
}

// GapHour is an hour in which there are not always readings.
type GapHour struct {
	Start    time.Time
	Minutes  int // without readings
	Recorded int // Wh used in the rest of it
}

// MissingHours returns the hours since from that a gap in the readings of a plug
// touches, unless its own history of them is there already. They are in order, and
// those of now's time zone. from must be the start of an hour.
func MissingHours(ctx context.Context, src Source, mac string, from, now time.Time) ([]GapHour, error) {
	have, err := loadHours(ctx, src, mac, from)
	if err != nil {
		return nil, err
	}
	found := map[int64]*GapHour{}
	hour := func(t time.Time) *GapHour {
		start := alignDown(t.In(now.Location()), time.Hour)
		h := found[start.Unix()]
		if h == nil {
			h = &GapHour{Start: start}
			found[start.Unix()] = h
		}
		return h
	}
	var prev *store.Total
	err = src.Totals(ctx, mac, from, now, func(t store.Total) {
		if prev != nil {
			if t.Minute.Sub(prev.Minute) > longGap {
				for m := prev.Minute.Add(time.Minute); !m.After(t.Minute); m = m.Add(time.Minute) {
					if !m.Before(from) {
						hour(m).Minutes++
					}
				}
			} else if !t.Minute.Before(from) {
				wh := t.TodayWh
				if wh >= prev.TodayWh {
					wh -= prev.TodayWh
				}
				hour(t.Minute).Recorded += wh
			}
		}
		prev = &t
	})
	if err != nil {
		return nil, err
	}
	var out []GapHour
	for start, h := range found {
		if _, ok := have[start]; !ok && h.Minutes > 0 {
			out = append(out, *h)
		}
	}
	slices.SortFunc(out, func(a, b GapHour) int { return a.Start.Compare(b.Start) })
	return out, nil
}

// MissingPower returns the moments between two times, plug.PowerStep apart, that are in
// a gap in the readings of a plug and for which its own history was not asked yet.
func MissingPower(ctx context.Context, src Source, mac string, from, to time.Time) ([]time.Time, error) {
	saved, err := src.GapPower(ctx, mac, from, to)
	if err != nil {
		return nil, err
	}
	have := map[int64]bool{}
	for _, p := range saved {
		have[p.At.Unix()] = true
	}
	var out []time.Time
	var prev time.Time
	err = src.Totals(ctx, mac, from, to, func(t store.Total) {
		if !prev.IsZero() && t.Minute.Sub(prev) > longGap {
			for at := prev.Truncate(plug.PowerStep).Add(plug.PowerStep); at.Before(t.Minute) && at.Before(to); at = at.Add(plug.PowerStep) {
				if !at.Before(from) && !have[at.Unix()] {
					out = append(out, at)
				}
			}
		}
		prev = t.Minute
	})
	return out, err
}
