package graph

import (
	"context"
	"time"

	"github.com/kpfaulkner/tapo/internal/price"
)

const (
	usualDays = 28 // that usual use is worked out from
	minDays   = 7  // with readings, before today, for any estimate
)

// Bill is the bill for all plugs that now is in.
type Bill struct {
	Costs           // until now, without the supply charge
	Until time.Time // the first day of the next bill

	// The supply charge in dollars, for the days until now and for all of them.
	Supply, SupplyInAll float64

	// Days is on how many days before today there were readings, of the last 28. If
	// that is less than DaysNeeded, there is no estimate.
	Days int
	// Estimates is what each plug will have cost at the end, by MAC address. Plugs
	// with less than a day of readings are missing.
	Estimates map[string]float64
	// Estimated is the total of the plugs. Those that are missing count with their
	// cost until now.
	Estimated float64
}

// DaysNeeded is how many days with readings an estimate needs.
const DaysNeeded = minDays

// HasEstimate reports whether there is an estimate.
func (b Bill) HasEstimate() bool { return b.Priced && b.Days >= minDays }

// slotOf returns which of the 48 hours of a weekday and a day at the weekend t is
// in.
func slotOf(t time.Time) int {
	if d := t.Weekday(); d == time.Saturday || d == time.Sunday {
		return 24 + t.Hour()
	}
	return t.Hour()
}

// habit is what a plug usually uses.
type habit struct {
	kWh   [48]float64
	known [48]time.Duration
	days  map[time.Time]bool // before today, with readings
	last  time.Time          // until when there were readings, or zero
}

func (h *habit) total() (kWh float64, known time.Duration) {
	for i := range h.kWh {
		kWh += h.kWh[i]
		known += h.known[i]
	}
	return kWh, known
}

// perMinute returns the usual use in a slot, in kWh. An hour that was hardly ever
// recorded gets that of the other kind of day, or else the average.
func (h *habit) perMinute(slot int) float64 {
	for _, i := range []int{slot, (slot + 24) % 48} {
		if h.known[i] >= 30*time.Minute {
			return h.kWh[i] / h.known[i].Minutes()
		}
	}
	kWh, known := h.total()
	return kWh / known.Minutes()
}

func loadHabit(ctx context.Context, src Source, mac string, now time.Time) (*habit, error) {
	h := &habit{days: map[time.Time]bool{}}
	today := alignDown(now, day)
	err := usageAndSpans(ctx, src, mac, today.AddDate(0, 0, -usualDays), now, nil,
		func(at time.Time, kWh, _ float64, _ Origin) { h.kWh[slotOf(at)] += kWh },
		func(start, end time.Time) {
			for t := start.In(now.Location()); t.Before(end); {
				next := alignDown(t, time.Hour).Add(time.Hour)
				if end.Before(next) {
					next = end
				}
				h.known[slotOf(t)] += next.Sub(t)
				if d := alignDown(t, day); d.Before(today) {
					h.days[d] = true
				}
				t = next
			}
			h.last = end
		})
	return h, err
}

// LoadBill works out the bill until now, and what it will be. now can be in the
// past, to see how good the estimate was.
func LoadBill(ctx context.Context, src Source, now time.Time) (Bill, error) {
	cycle, err := src.Cycle(ctx)
	if err != nil {
		return Bill{}, err
	}
	book, err := src.Prices(ctx)
	if err != nil {
		return Bill{}, err
	}
	from, until := cycle.Bill(now)
	costs, err := loadCosts(ctx, src, from, now, false)
	if err != nil {
		return Bill{}, err
	}
	b := Bill{Costs: costs, Until: until, Estimates: map[string]float64{}}
	var supply, inAll price.Micro
	for d := from; d.Before(until); d = Next(d, day) {
		charge := book.SupplyOn(d)
		inAll += charge
		if !d.After(now) {
			supply += charge
		}
	}
	b.Supply, b.SupplyInAll = float64(supply)/1e6, float64(inAll)/1e6

	habits := make([]*habit, len(costs.Plugs))
	days := map[time.Time]bool{}
	var newest time.Time
	for i, p := range costs.Plugs {
		h, err := loadHabit(ctx, src, p.Device.MAC, now)
		if err != nil {
			return Bill{}, err
		}
		habits[i] = h
		for d := range h.days {
			days[d] = true
		}
		if h.last.After(newest) {
			newest = h.last
		}
	}
	b.Days = len(days)
	if !b.HasEstimate() {
		return b, nil
	}

	// The price in dollars of using 1 kWh in every minute to come, for each slot.
	var prices [48]float64
	for t := now.Truncate(time.Minute); t.Before(until); t = t.Add(time.Minute) {
		perKWh, _ := book.At(t)
		prices[slotOf(t)] += float64(perKWh) / 1e6
	}
	for i, p := range costs.Plugs {
		h, estimate := habits[i], p.Cost
		// A plug that others have outlived for days is not used any more.
		if !h.last.IsZero() && newest.Sub(h.last) < 2*day {
			if _, known := h.total(); known < day {
				b.Estimated += p.Cost
				continue
			}
			for slot, dollars := range prices {
				estimate += dollars * h.perMinute(slot)
			}
		}
		b.Estimates[p.Device.MAC] = estimate
		b.Estimated += estimate
	}
	return b, nil
}

// LoadBillBefore works out the costs of the same part of an earlier bill: just as
// many days, or until the same date a year earlier.
func LoadBillBefore(ctx context.Context, src Source, a Against, now time.Time) (Costs, error) {
	cycle, err := src.Cycle(ctx)
	if err != nil {
		return Costs{}, err
	}
	from, to := billBefore(cycle, a, now)
	return loadCosts(ctx, src, from, to, false)
}

func billBefore(cycle price.Cycle, a Against, now time.Time) (from, to time.Time) {
	from, _ = cycle.Bill(now)
	if a == YearBefore {
		from, _ = cycle.Bill(monthsBack(from, 12).AddDate(0, 0, 3)) // a 28 or 29 February can move
		return from, monthsBack(now, 12)
	}
	days := int(date(now).Sub(date(from)) / day)
	from, end := cycle.Bill(from.AddDate(0, 0, -1))
	to = from.AddDate(0, 0, days)
	to = time.Date(to.Year(), to.Month(), to.Day(), now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), now.Location())
	if to.After(end) {
		to = end
	}
	return from, to
}
