// Package alert decides when a plug does something that the user asked to be
// told about.
package alert

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MaxGap is how far apart readings can be before it is unknown what happened in
// between.
const MaxGap = 10 * time.Minute

// MinRun is how long a plug must have been above the limit before it can have
// finished.
const MinRun = 2 * time.Minute

// The shortest and longest time a rule can wait.
const (
	MinFor = time.Minute
	MaxFor = 7 * 24 * time.Hour
)

// Kind is what a rule looks at. The values are saved, so never change them.
type Kind int

// The kinds of rule.
const (
	Below       Kind = 1 // power stays below the limit
	Above       Kind = 2 // power stays above the limit
	Finished    Kind = 3 // power was above the limit, and is no longer
	Unreachable Kind = 4 // the plug does not answer
)

// Rule says when to alert about a plug.
type Rule struct {
	ID         int64
	MAC        string // of the plug, or empty for all of them, which only Unreachable can have
	Kind       Kind
	Milliwatts int // the limit, except for Unreachable
	For        time.Duration
	Enabled    bool
}

// Reading is the average power during one minute.
type Reading struct {
	Start      time.Time
	Milliwatts int
}

// Event is a rule being met.
type Event struct {
	Since time.Time     // when the condition started
	At    time.Time     // when that was long enough
	Ran   time.Duration // how long the run was, for Finished
}

// Checker applies a rule to the readings of a plug, oldest first. The rule can be
// of any kind but Unreachable.
type Checker struct {
	Rule Rule

	first, last time.Time     // of the readings, by their start
	since       time.Time     // when the condition started, or zero
	given       bool          // this time has been alerted
	started     time.Time     // of the run, or zero
	above       time.Duration // during the run

	event   Event // the latest
	longest time.Duration
}

// Add adds a reading and reports whether it makes the rule be met.
func (c *Checker) Add(r Reading) (Event, bool) {
	gap := r.Start.Sub(c.last)
	switch {
	case c.last.IsZero():
		c.first = r.Start
	case gap > MaxGap, gap < -MaxGap: // the clock can also be set back
		*c = Checker{Rule: c.Rule, first: c.first, event: c.event, longest: c.longest}
	case gap <= 0:
		return Event{}, false // the rest of a minute that was already added
	}
	c.last = r.Start

	above := r.Milliwatts > c.Rule.Milliwatts
	if c.Rule.Kind == Finished && above {
		if c.started.IsZero() {
			c.started = r.Start
		}
		c.above += time.Minute
	}
	met := !above
	switch c.Rule.Kind {
	case Above:
		met = above
	case Below:
		met = r.Milliwatts < c.Rule.Milliwatts
	case Finished:
		met = met && !c.started.IsZero()
	}
	if !met {
		c.since, c.given = time.Time{}, false
		return Event{}, false
	}
	if c.since.IsZero() {
		c.since = r.Start
	}
	end := r.Start.Add(time.Minute)
	length := end.Sub(c.since)
	c.longest = max(c.longest, length)
	if c.given || length < c.Rule.For {
		return Event{}, false
	}
	e := Event{Since: c.since, At: end}
	if c.Rule.Kind == Finished {
		e.Ran = c.since.Sub(c.started)
		enough := c.above >= MinRun
		c.since, c.started, c.above = time.Time{}, time.Time{}, 0
		if !enough {
			return Event{}, false
		}
	} else {
		c.given = true
	}
	c.event = e
	return e, true
}

// Pending returns an event that was met by the readings so far, and should still
// be alerted if that has not been done yet. last is when this rule last alerted,
// or zero. It is for use after a restart, when the readings come from the
// history.
func (c *Checker) Pending(last, now time.Time) (Event, bool) {
	e := c.event
	if e.At.IsZero() || now.Sub(c.last).Abs() > MaxGap {
		return Event{}, false
	}
	if c.Rule.Kind == Finished {
		return e, now.Sub(e.At) <= MaxGap && last.Before(e.Since)
	}
	if !c.given {
		return Event{}, false
	}
	// A condition that already held at the first reading started before it, so an
	// earlier alert can have been about it.
	return e, last.IsZero() || !c.since.Equal(c.first) && last.Before(e.Since)
}

// Trial is what a rule would have done in the past.
type Trial struct {
	Readings int
	Events   []Event
	Longest  time.Duration // that the condition held
}

// Try applies a rule to past readings.
func Try(rule Rule, readings []Reading) Trial {
	c := Checker{Rule: rule}
	t := Trial{Readings: len(readings)}
	for _, r := range readings {
		if e, ok := c.Add(r); ok {
			t.Events = append(t.Events, e)
		}
	}
	t.Longest = c.longest
	return t
}

// History returns how much history a checker needs to go on where it was.
func (r Rule) History() time.Duration { return r.For + 24*time.Hour }

// Describe says what a rule does.
func (r Rule) Describe() string {
	length := FormatLength(r.For)
	switch r.Kind {
	case Below:
		return "Stays below " + FormatWatts(r.Milliwatts) + " for " + length
	case Above:
		return "Stays above " + FormatWatts(r.Milliwatts) + " for " + length
	case Finished:
		return "Finished: above " + FormatWatts(r.Milliwatts) + ", then below for " + length
	case Unreachable:
		return "Can't be reached for " + length
	}
	return "Unknown rule, from a newer version"
}

// Text says what happened, for an alert.
func (r Rule) Text(e Event) string {
	switch r.Kind {
	case Below:
		return "Below " + FormatWatts(r.Milliwatts) + " for " + FormatLength(r.For) + ", since " + formatSince(e) + "."
	case Above:
		return "Above " + FormatWatts(r.Milliwatts) + " for " + FormatLength(r.For) + ", since " + formatSince(e) + "."
	case Finished:
		return "Finished at " + formatSince(e) + ", after " + FormatLength(e.Ran) + "."
	}
	return "Could not be reached for " + FormatLength(r.For) + "."
}

func formatSince(e Event) string {
	if e.Since.Format(time.DateOnly) != e.At.Format(time.DateOnly) {
		return e.Since.Format("15:04 on Mon 2 Jan")
	}
	return e.Since.Format("15:04")
}

// FormatWatts formats a power limit, such as "10 W".
func FormatWatts(milliwatts int) string {
	return strconv.FormatFloat(float64(milliwatts)/1000, 'f', -1, 64) + " W"
}

// FormatLength formats a time in whole minutes, such as "1 hour 30 minutes".
func FormatLength(d time.Duration) string {
	minutes := int(d.Round(time.Minute) / time.Minute)
	var parts []string
	for _, u := range []struct {
		name    string
		minutes int
	}{{"day", 24 * 60}, {"hour", 60}, {"minute", 1}} {
		n := minutes / u.minutes
		minutes %= u.minutes
		if n == 1 {
			parts = append(parts, "1 "+u.name)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %ss", n, u.name))
		}
	}
	if len(parts) == 0 {
		return "0 minutes"
	}
	return strings.Join(parts, " ")
}
