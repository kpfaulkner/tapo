package recorder

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/store"
)

// alerts applies the alert rules. Only the methods save and answered are for use
// by the pollers.
type alerts struct {
	*recorder
	checkers map[int64]*alert.Checker // by rule
	reach    alert.Reach
	problem  string // last logged

	mu      sync.Mutex
	minutes []savedMinute
	answers map[string]bool // whether each plug that was polled does, by MAC address
}

type savedMinute struct {
	mac     string
	reading alert.Reading
}

func newAlerts(r *recorder) *alerts {
	return &alerts{recorder: r, checkers: map[int64]*alert.Checker{}, answers: map[string]bool{}}
}

// Save saves a minute and passes it on to be checked. It implements
// history.Saver.
func (a *alerts) Save(ctx context.Context, d store.Device, m store.Minute) error {
	if err := a.DB.Save(ctx, d, m); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.minutes = append(a.minutes, savedMinute{d.MAC, readingOf(m)})
	return nil
}

func readingOf(m store.Minute) alert.Reading {
	return alert.Reading{Start: m.Start, Milliwatts: m.PowerAvgMilliwatts}
}

func (a *alerts) answered(mac string, ok bool) {
	if mac == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answers[mac] = ok
}

// check is called every second or so.
func (a *alerts) check(ctx context.Context, now time.Time) {
	a.mu.Lock()
	minutes := a.minutes
	a.minutes = nil
	a.mu.Unlock()

	err := a.test(ctx)
	rules, rulesErr := a.DB.Rules(ctx)
	if rulesErr == nil {
		err = errors.Join(err, a.checkPower(ctx, now, rules, minutes), a.checkReach(ctx, now, rules))
	}
	if err = errors.Join(err, rulesErr); err == nil {
		a.problem = ""
	} else if ctx.Err() == nil && err.Error() != a.problem {
		a.problem = err.Error()
		a.Log.Print("alerts: ", err)
	}
}

// test shows a test notification if one is wanted.
func (a *alerts) test(ctx context.Context) error {
	state, err := a.DB.AlertState(ctx)
	if err == nil && state.Test {
		a.notify("Test", "This is what an alert looks like.")
	}
	return err
}

func (a *alerts) checkPower(ctx context.Context, now time.Time, rules []alert.Rule, minutes []savedMinute) error {
	var errs []error
	used := map[int64]bool{}
	for _, rule := range rules {
		if !rule.Enabled || rule.Kind == alert.Unreachable {
			continue
		}
		used[rule.ID] = true
		c := a.checkers[rule.ID]
		if c == nil {
			// The history has everything up to now, also what is in minutes.
			e, pending, err := alert.Event{}, false, error(nil)
			if c, e, pending, err = a.resume(ctx, now, rule); err != nil {
				errs = append(errs, err)
				continue
			}
			// Kept even if the alert can't be saved, or it would be shown every time.
			a.checkers[rule.ID] = c
			if pending {
				errs = append(errs, a.raise(ctx, rule, rule.MAC, e.At, rule.Text(e)))
			}
		}
		for _, m := range minutes {
			if m.mac != rule.MAC {
				continue
			}
			if e, ok := c.Add(m.reading); ok {
				errs = append(errs, a.raise(ctx, rule, rule.MAC, e.At, rule.Text(e)))
			}
		}
	}
	for id := range a.checkers {
		if !used[id] {
			delete(a.checkers, id)
		}
	}
	return errors.Join(errs...)
}

// resume returns a checker for a rule that is new, or was used before a restart,
// and the event that is still to be alerted, if any.
func (a *alerts) resume(ctx context.Context, now time.Time, rule alert.Rule) (c *alert.Checker, e alert.Event, pending bool, err error) {
	history, err := a.DB.Minutes(ctx, rule.MAC, now.Add(-rule.History()), now.Add(time.Minute))
	if err != nil {
		return nil, e, false, err
	}
	last, err := a.DB.LastAlert(ctx, rule.ID, rule.MAC)
	if err != nil {
		return nil, e, false, err
	}
	c = &alert.Checker{Rule: rule}
	for _, m := range history {
		c.Add(readingOf(m))
	}
	e, pending = c.Pending(last, now)
	return c, e, pending, nil
}

func (a *alerts) checkReach(ctx context.Context, now time.Time, rules []alert.Rule) error {
	var wanted []alert.Rule
	for _, r := range rules {
		if r.Enabled && r.Kind == alert.Unreachable {
			wanted = append(wanted, r)
		}
	}
	a.mu.Lock()
	answers := make(map[string]bool, len(a.answers))
	for mac, ok := range a.answers {
		answers[mac] = ok
	}
	a.mu.Unlock()
	if len(a.Fixed) == 0 && len(wanted) > 0 {
		// Plugs that have not been found are missing too.
		devices, err := a.DB.Devices(ctx)
		if err != nil {
			return err
		}
		for _, d := range devices {
			answers[d.MAC] = answers[d.MAC]
		}
	}

	var errs []error
	missing := a.reach.Check(now, answers, wanted, func(rule int64, mac string) bool {
		alerted, err := a.DB.LastAlert(ctx, rule, mac)
		var answered time.Time
		if err == nil && mac == "" {
			answered, err = a.DB.Newest(ctx)
		} else if err == nil {
			answered, err = a.DB.LastReading(ctx, mac)
		}
		if err != nil {
			errs = append(errs, err)
		}
		return alerted.After(answered)
	})
	for _, m := range missing {
		text := m.Rule.Text(alert.Event{})
		if m.MAC == "" {
			text = "None of your plugs can be reached. It may be your network."
		}
		errs = append(errs, a.raise(ctx, m.Rule, m.MAC, now, text))
	}
	return errors.Join(errs...)
}

// raise saves an alert and shows it. It is shown even if it can't be saved.
func (a *alerts) raise(ctx context.Context, rule alert.Rule, mac string, at time.Time, text string) error {
	title := "All plugs"
	if mac != "" {
		title = mac
		devices, err := a.DB.Devices(ctx)
		if err != nil {
			a.Log.Print("read the name of a plug: ", err)
		}
		for _, d := range devices {
			if d.MAC == mac && d.Name != "" {
				title = d.Name
			}
		}
	}
	a.Log.Printf("alert: %s: %s", title, text)
	err := a.write(func(ctx context.Context) error {
		return a.DB.SaveAlert(ctx, store.Alert{RuleID: rule.ID, MAC: mac, At: at, Title: title, Text: text})
	})
	a.notify(title, text)
	return err
}

// notify shows a notification, if this system can.
func (a *alerts) notify(title, text string) {
	problem := "Notifications are not available on this system. Alerts show here."
	if a.Notify != nil {
		problem = ""
		if err := a.Notify(title, text); err != nil {
			problem = "No notifications: " + err.Error()
			a.Log.Print("show a notification: ", err)
		}
	}
	if err := a.write(func(ctx context.Context) error { return a.DB.Notified(ctx, problem) }); err != nil {
		a.Log.Print("save alert state: ", err)
	}
}
