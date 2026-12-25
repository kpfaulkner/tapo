package recorder

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
)

const (
	historyTimeout = 25 * time.Second
	catchUpRetry   = 10 * time.Minute // after a failure
	catchUpTries   = 6                // before leaving it for a day
	catchUpAgain   = 24 * time.Hour   // to look for gaps that went unnoticed
	// An hour is asked for when it has been over for a little while.
	catchUpMargin = time.Minute
	// If the plug's clock is further off than this, its hours are not ours.
	maxClockError = 5 * time.Minute
	// The power at a moment is asked for this long after it.
	powerMargin = 10 * time.Minute
)

// historian is a plug that remembers its use. *plug.Client is one.
type historian interface {
	History(ctx context.Context, last time.Time, days int) (plug.History, error)
}

// powerHistorian is a plug that also remembers its power. *plug.Client is one.
type powerHistorian interface {
	PowerHistory(ctx context.Context, from, to time.Time) ([]plug.PowerPoint, error)
}

// catchUp fills gaps in the history of one plug from the plug's own memory. It is
// only for use by its poller, between two polls.
type catchUp struct {
	*recorder
	device monitor.Device

	last    time.Time // the last good poll
	due     time.Time // when to look for gaps
	tries   int       // that failed in a row
	refused bool      // the plug can't do this
	noPower bool      // it can, but doesn't remember its power
	clockOK bool      // its clock was right since it could last be reached
	filled  int       // moments with power since the last line in the log
	problem string    // last logged
}

// check is called after every poll has been saved.
func (c *catchUp) check(ctx context.Context, s monitor.Status) {
	h, ok := c.device.(historian)
	if !ok || c.refused || s.Err != nil || s.Info.MAC == "" {
		return
	}
	now := s.Time.Round(0) // the wall clock goes on during sleep
	if c.last.IsZero() || now.Sub(c.last).Abs() > graph.LongGap {
		// The gap only shows once the current minute is over and saved.
		c.due, c.tries, c.clockOK = now.Truncate(time.Minute).Add(time.Minute), 0, false
	}
	c.last = now
	if now.Before(c.due) {
		return
	}
	next, problem := c.fill(ctx, h, s.Info, now)
	giveUp := now.Add(catchUpAgain)
	if problem == "" {
		giveUp = next // the next hour doesn't have to wait for the power
		var again time.Time
		if again, problem = c.fillPower(ctx, h, s.Info, now); again.Before(next) {
			next = again
		}
	}
	if ctx.Err() != nil {
		return
	}
	if problem != "" && problem != c.problem {
		c.Log.Printf("%s: fill gaps from its own history: %s", s.Addr, problem)
	}
	c.problem = problem
	if problem == "" {
		c.tries = 0
	} else if c.tries++; c.tries >= catchUpTries {
		c.tries, next = 0, giveUp
	}
	c.due = next
}

// fill asks for the hours that are missing and over, and saves them. It returns
// when to do this again, and what went wrong, if anything.
func (c *catchUp) fill(ctx context.Context, h historian, info plug.Info, now time.Time) (next time.Time, problem string) {
	retry := now.Add(catchUpRetry)
	y, m, d := now.Date()
	from := time.Date(y, m, d-plug.MaxHistoryDays+1, 0, 0, 0, 0, now.Location())
	missing, err := graph.MissingHours(ctx, c.DB, info.MAC, from, now)
	if err != nil {
		return retry, err.Error()
	}
	next = now.Add(catchUpAgain)
	var over []graph.GapHour
	for _, g := range missing {
		if at := g.Start.Add(time.Hour + catchUpMargin); at.After(now) {
			next = at
			break
		}
		over = append(over, g)
	}
	if len(over) == 0 {
		return next, ""
	}

	days := 1
	for date := over[0].Start; date.Format(time.DateOnly) < now.Format(time.DateOnly); date = date.AddDate(0, 0, 1) {
		days++
	}
	asking, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	got, err := h.History(asking, now, days)
	if errors.Is(err, plug.ErrRefused) {
		c.refused = true
		return retry, "it can't do that: " + err.Error()
	}
	if err != nil {
		return retry, err.Error()
	}
	if problem := c.checkClock(got, now); problem != "" {
		return retry, problem
	}
	hours := combine(over, got)
	if err := c.write(func(ctx context.Context) error { return c.DB.SaveHours(ctx, info.MAC, hours) }); err != nil {
		return retry, err.Error()
	}
	if len(hours) > 0 {
		c.Log.Printf("%s: filled gaps in %d hours from its own history", info.Name, len(hours))
	}
	if len(hours) < len(over) {
		return retry, "it did not give all hours"
	}
	return next, ""
}

// checkClock says what is wrong with the plug's clock, if anything.
func (c *catchUp) checkClock(h plug.History, now time.Time) (problem string) {
	off := h.Clock.Sub(now)
	c.clockOK = off.Abs() <= maxClockError
	if c.clockOK {
		return ""
	}
	return "not used, as its clock is " + off.Round(time.Minute).Abs().String() + " off"
}

// fillPower asks for the power in the gaps and saves it. It makes one request at a
// time, so that polls go on in between. It returns the same as fill.
func (c *catchUp) fillPower(ctx context.Context, h historian, info plug.Info, now time.Time) (next time.Time, problem string) {
	retry, never := now.Add(catchUpRetry), now.Add(catchUpAgain)
	p, ok := c.device.(powerHistorian)
	if !ok || c.noPower {
		return never, ""
	}
	y, m, d := now.Date()
	from := time.Date(y, m, d-plug.MaxHistoryDays+1, 0, 0, 0, 0, now.Location())
	missing, err := graph.MissingPower(ctx, c.DB, info.MAC, from, now)
	if err != nil {
		return retry, err.Error()
	}
	if len(missing) == 0 {
		if c.filled > 0 {
			c.Log.Printf("%s: filled the power at %d times from its own history", info.Name, c.filled)
			c.filled = 0
		}
		return never, ""
	}
	// The plug may not have stored the newest ones yet, and what it doesn't know is not
	// asked for again.
	if ready := missing[0].Add(powerMargin); ready.After(now) {
		return ready, ""
	}

	asking, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	if !c.clockOK {
		got, err := h.History(asking, now, 1)
		if err != nil {
			return retry, err.Error()
		}
		if problem := c.checkClock(got, now); problem != "" {
			return retry, problem
		}
	}
	end := missing[0].Add(plug.MaxPowerHistory)
	power := map[int64]store.PowerAt{}
	last := missing[0]
	for _, at := range missing {
		if at.Before(end) && !at.Add(powerMargin).After(now) {
			power[at.Unix()] = store.PowerAt{At: at}
			last = at
		}
	}
	got, err := p.PowerHistory(asking, missing[0], last.Add(plug.PowerStep))
	if errors.Is(err, plug.ErrRefused) {
		c.noPower = true
		return never, "it doesn't remember its power: " + err.Error()
	}
	if err != nil {
		return retry, err.Error()
	}
	known := 0
	for _, g := range got {
		if at, ok := power[g.At.Unix()]; ok && g.OK {
			at.Watts, at.OK = g.Watts, true
			power[g.At.Unix()] = at
			known++
		}
	}
	if err := c.write(func(ctx context.Context) error {
		return c.DB.SaveGapPower(ctx, info.MAC, slices.Collect(maps.Values(power)))
	}); err != nil {
		return retry, err.Error()
	}
	c.filled += known
	return now, "" // for the rest, after the next poll
}

// combine finds what a plug used in the gaps. Hours that it did not give, or that
// are not over by its clock, are left out.
func combine(gaps []graph.GapHour, h plug.History) []store.Hour {
	type key struct {
		date string
		hour int
	}
	used := map[key]int{}
	for _, d := range h.Days {
		for i, wh := range d.Wh {
			used[key{d.Date.Format(time.DateOnly), i}] = wh
		}
	}
	keyOf := func(t time.Time) key { return key{t.Format(time.DateOnly), t.Hour()} }
	var out []store.Hour
	for _, g := range gaps {
		k := keyOf(g.Start)
		wh, ok := used[k]
		if !ok || keyOf(h.Clock) == k {
			continue
		}
		// When the clocks go back, the plug counts both hours with the same name as
		// one. Give half to each.
		if keyOf(g.Start.Add(time.Hour)) == k {
			wh -= wh / 2
		} else if keyOf(g.Start.Add(-time.Hour)) == k {
			wh /= 2
		}
		out = append(out, store.Hour{Start: g.Start, Wh: wh, GapWh: max(0, wh-g.Recorded), GapMinutes: g.Minutes})
	}
	return out
}
