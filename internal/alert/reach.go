package alert

import (
	"cmp"
	"slices"
	"time"
)

const (
	// Ticks further apart than this mean that the computer was asleep.
	maxTick = 30 * time.Second
	// If no plug has answered for this long, it is taken to be the network.
	allMissing = time.Minute
)

// Missing is a plug that a rule should alert about. The rule is not set and MAC
// is empty if it is about all plugs together.
type Missing struct {
	Rule Rule
	MAC  string
}

// Reach notices plugs that can't be reached. The zero value is ready for use.
type Reach struct {
	last    time.Time
	missing map[string]time.Duration // by MAC address, while awake
	given   map[target]bool
	all     bool // the last alert was about all plugs
}

type target struct {
	rule int64
	mac  string
}

// Check looks at the plugs. It is to be called every second or so, with whether
// each plug answers. alerted reports whether an alert, which has a zero rule and
// no address if it was about all plugs, was given since the plug last answered.
// It is asked when that is not known here, such as after a restart.
func (r *Reach) Check(now time.Time, answers map[string]bool, rules []Rule, alerted func(rule int64, mac string) bool) []Missing {
	now = now.Round(0) // use the wall clock, which goes on during sleep
	passed := now.Sub(r.last)
	if r.last.IsZero() || passed < 0 || passed > maxTick {
		passed = 0
	}
	r.last = now
	if r.missing == nil {
		r.missing, r.given = map[string]time.Duration{}, map[target]bool{}
	}

	none, shortest := len(answers) > 0, MaxFor
	for mac, ok := range answers {
		if !ok {
			r.missing[mac] += passed
			shortest = min(shortest, r.missing[mac])
			continue
		}
		none = false
		r.missing[mac] = 0
		for _, rule := range rules {
			r.given[target{rule.ID, mac}] = false
		}
	}
	if !none && r.all {
		// The network is back, so those that are still missing are news.
		r.all = false
		clear(r.given)
		for mac := range r.missing {
			r.missing[mac] = 0
		}
	}

	var due []Missing
	for _, rule := range rules {
		for mac, ok := range answers {
			if ok || rule.MAC != "" && rule.MAC != mac || r.missing[mac] < rule.For {
				continue
			}
			t := target{rule.ID, mac}
			given, known := r.given[t]
			if !known {
				given = alerted(rule.ID, mac)
			}
			r.given[t] = true
			if !given {
				due = append(due, Missing{rule, mac})
			}
		}
	}
	if len(due) > 0 && none && len(answers) > 1 && shortest >= allMissing {
		already := r.all || alerted(0, "")
		r.all = true
		if already {
			return nil
		}
		return []Missing{{}}
	}
	// One plug can have two such rules, and one for all plugs. The first is kept.
	slices.SortStableFunc(due, func(a, b Missing) int { return cmp.Compare(a.MAC, b.MAC) })
	return slices.CompactFunc(due, func(a, b Missing) bool { return a.MAC == b.MAC })
}
