package alert

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)

// readings makes them from parts such as "95x60" for an hour at 95 W, and "gap30"
// for half an hour without any.
func readings(t *testing.T, from time.Time, parts string) []Reading {
	t.Helper()
	var out []Reading
	for p := range strings.FieldsSeq(parts) {
		var watts, minutes int
		if _, err := fmt.Sscanf(p, "gap%d", &minutes); err == nil {
			from = from.Add(time.Duration(minutes) * time.Minute)
			continue
		}
		if _, err := fmt.Sscanf(p, "%dx%d", &watts, &minutes); err != nil {
			t.Fatal(p, err)
		}
		for range minutes {
			out = append(out, Reading{from, watts * 1000})
			from = from.Add(time.Minute)
		}
	}
	return out
}

func TestRules(t *testing.T) {
	below := Rule{Kind: Below, Milliwatts: 10_000, For: 3 * time.Hour}
	above := Rule{Kind: Above, Milliwatts: 500_000, For: 4 * time.Hour}
	finished := Rule{Kind: Finished, Milliwatts: 10_000, For: 5 * time.Minute}
	for _, c := range []struct {
		name, readings string
		rule           Rule
		at             string // minutes after the start
	}{
		{"a fridge that works", strings.Repeat("90x20 2x40 ", 24), below, ""},
		{"stops, once", "90x20 0x600", below, "200"},
		{"just too short", "90x20 0x179 90x5", below, ""},
		{"stops twice", "0x180 90x1 0x180", below, "180 361"},
		{"exactly the limit is not below", "10x300", below, ""},
		{"a short gap is ignored", "0x90 gap9 0x81", below, "180"},
		{"a long gap starts again", "0x170 gap30 0x180", below, "380"},
		{"heater left on", "0x5 2000x400", above, "245"},
		{"heater that switches itself off now and then", "2000x200 0x1 2000x200", above, ""},
		{"washing machine", "0x30 2000x20 200x40 0x30", finished, "95"},
		{"a short pause is not the end", "2000x20 5x4 300x10 5x30", finished, "39"},
		{"two runs", "300x30 0x10 300x30 0x10", finished, "35 75"},
		{"a button press is not a run", "0x9 50x1 0x60", finished, ""},
		{"two presses far apart are not a run", "50x1 0x9 50x1 0x60", finished, ""},
		{"not finished yet", "300x60 0x4", finished, ""},
		{"finished while nothing was recording", "300x60 gap60 0x60", finished, ""},
	} {
		var at []string
		for _, e := range Try(c.rule, readings(t, start, c.readings)).Events {
			at = append(at, fmt.Sprint(e.At.Sub(start).Minutes()))
		}
		if got := strings.Join(at, " "); got != c.at {
			t.Errorf("%s: alerts at %q, want %q", c.name, got, c.at)
		}
	}
	if got := Try(below, readings(t, start, "90x20 2x48 90x5 2x30")).Longest; got != 48*time.Minute {
		t.Errorf("longest %v", got)
	}
}

func TestDaylightSaving(t *testing.T) {
	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skip(err)
	}
	// Clocks go forward at 2:00 on 4 October 2026, and back at 3:00 on 5 April.
	for _, day := range []time.Time{time.Date(2026, 10, 4, 0, 30, 0, 0, sydney), time.Date(2026, 4, 5, 0, 30, 0, 0, sydney)} {
		r := Rule{Kind: Below, Milliwatts: 10_000, For: 3 * time.Hour}
		events := Try(r, readings(t, day, "0x300")).Events
		if len(events) != 1 || events[0].At.Sub(day) != 3*time.Hour {
			t.Errorf("from %v: %+v", day, events)
		}
	}
}

func TestClockSetBack(t *testing.T) {
	c := Checker{Rule: Rule{Kind: Below, Milliwatts: 10_000, For: time.Hour}}
	all := append(readings(t, start.AddDate(1, 0, 0), "0x5"), readings(t, start, "0x60")...)
	events := 0
	for _, r := range all {
		if _, ok := c.Add(r); ok {
			events++
		}
	}
	if events != 1 {
		t.Errorf("%d alerts", events)
	}
}

func TestPending(t *testing.T) {
	below := Rule{Kind: Below, Milliwatts: 10_000, For: time.Hour}
	finished := Rule{Kind: Finished, Milliwatts: 10_000, For: 5 * time.Minute}
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	for _, c := range []struct {
		name, readings string
		rule           Rule
		last, now      time.Time
		want           bool
	}{
		{"already alerted", "90x5 0x100", below, at(65), at(105), false},
		{"not alerted, as the program stopped just then", "90x5 0x60", below, time.Time{}, at(65), true},
		{"alerted the time before", "0x100 90x5 0x60", below, at(60), at(165), true},
		{"over by now", "90x5 0x100 90x1", below, time.Time{}, at(106), false},
		{"new, and started before the readings", "0x100", below, time.Time{}, at(100), true},
		{"alerted before the readings", "0x100", below, at(-5), at(100), false},
		{"new, but not for long enough", "0x30", below, time.Time{}, at(30), false},
		{"last reading is old", "90x5 0x100", below, time.Time{}, at(200), false},
		{"finished just now", "300x10 0x6", finished, time.Time{}, at(16), true},
		{"finished and alerted", "300x10 0x6", finished, at(15), at(16), false},
		{"finished a while ago", "300x10 0x60", finished, time.Time{}, at(70), false},
	} {
		checker := Checker{Rule: c.rule}
		for _, r := range readings(t, start, c.readings) {
			checker.Add(r)
		}
		if _, got := checker.Pending(c.last, c.now); got != c.want {
			t.Errorf("%s: got %t", c.name, got)
		}
	}
}

// reachTest runs a Reach for some minutes and returns who it alerted about.
type reachTest struct {
	reach   Reach
	now     time.Time
	rules   []Rule
	alerted map[string]bool // before a restart
}

func (r *reachTest) run(minutes int, answers map[string]bool) string {
	var out []string
	for range minutes * 60 {
		r.now = r.now.Add(time.Second)
		for _, m := range r.reach.Check(r.now, answers, r.rules, func(_ int64, mac string) bool { return r.alerted[mac] }) {
			if m.MAC == "" {
				m.MAC = "all"
			}
			out = append(out, m.MAC)
		}
	}
	return strings.Join(out, " ")
}

func TestReach(t *testing.T) {
	type answers = map[string]bool
	everything := answers{"a": true, "b": true, "c": true}
	hour := []Rule{{ID: 1, Kind: Unreachable, For: time.Hour}}
	check := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: alerted about %q, want %q", name, got, want)
		}
	}

	r := &reachTest{now: start, rules: hour}
	check("everything answers", r.run(90, everything), "")
	check("not long enough", r.run(59, answers{"a": false, "b": true, "c": true}), "")
	check("long enough, once", r.run(120, answers{"a": false, "b": true, "c": true}), "a")
	check("back", r.run(5, everything), "")
	check("gone again", r.run(61, answers{"a": false, "b": true, "c": true}), "a")

	r = &reachTest{now: start, rules: hour}
	check("the network", r.run(200, answers{"a": false, "b": false, "c": false}), "all")
	check("one stays away", r.run(200, answers{"a": false, "b": true, "c": true}), "a")

	r = &reachTest{now: start, rules: hour}
	r.run(59, everything)
	for range 10 {
		check("asleep", r.run(10, answers{"a": false, "b": true}), "")
		r.now = r.now.Add(8 * time.Hour)
		check("awake", r.run(1, answers{"a": true, "b": true}), "")
	}
	check("before sleep", r.run(30, answers{"a": false, "b": true}), "")
	r.now = r.now.Add(8 * time.Hour)
	check("sleep doesn't count", r.run(29, answers{"a": false, "b": true}), "")
	check("but the rest does", r.run(2, answers{"a": false, "b": true}), "a")

	r = &reachTest{now: start, rules: hour, alerted: answers{"a": true}}
	check("alerted before a restart", r.run(100, answers{"a": false, "b": true}), "")
	check("back, and gone again", r.run(1, everything)+r.run(61, answers{"a": false, "b": true}), "a")

	r = &reachTest{now: start, rules: []Rule{{ID: 1, MAC: "b", Kind: Unreachable, For: time.Hour}}}
	check("a rule for another plug", r.run(100, answers{"a": false, "b": true}), "")
	r = &reachTest{now: start, rules: hour}
	check("the only plug", r.run(100, answers{"a": false}), "a")
	r = &reachTest{now: start, rules: append(slices.Clone(hour), Rule{ID: 2, MAC: "a", Kind: Unreachable, For: time.Hour})}
	check("two rules at once", r.run(100, answers{"a": false, "b": true}), "a")
}

// If a plug breaks two rules at once, the alert is about the first of them.
func TestReachUsesTheFirstRule(t *testing.T) {
	r := &reachTest{now: start}
	rules := []Rule{{ID: 1, Kind: Unreachable, For: time.Hour}, {ID: 2, Kind: Unreachable, For: time.Hour}}
	answers := map[string]bool{"works": true}
	for i := range 30 { // enough for sorting to move equal ones
		answers[string(rune('A'+i))] = false
	}
	never := func(int64, string) bool { return false }
	var got []Missing
	for range 3601 {
		r.now = r.now.Add(time.Second)
		got = append(got, r.reach.Check(r.now, answers, rules, never)...)
	}
	if len(got) != 30 {
		t.Fatalf("%d alerts, want 30", len(got))
	}
	for i, m := range got {
		if m.MAC != string(rune('A'+i)) || m.Rule.ID != 1 {
			t.Errorf("alert %d is about %s and rule %d, want %c and rule 1", i, m.MAC, m.Rule.ID, 'A'+i)
		}
	}
}

func TestTexts(t *testing.T) {
	at := time.Date(2026, 12, 24, 14, 10, 0, 0, time.Local)
	for _, c := range []struct {
		rule           Rule
		event          Event
		describe, text string
	}{
		{Rule{Kind: Below, Milliwatts: 10_000, For: 3 * time.Hour}, Event{Since: at.Add(-3 * time.Hour), At: at},
			"Stays below 10 W for 3 hours", "Below 10 W for 3 hours, since 11:10."},
		{Rule{Kind: Above, Milliwatts: 2_500, For: 90 * time.Minute}, Event{Since: at.Add(-20 * time.Hour), At: at},
			"Stays above 2.5 W for 1 hour 30 minutes", "Above 2.5 W for 1 hour 30 minutes, since 18:10 on Wed 23 Dec."},
		{Rule{Kind: Finished, Milliwatts: 10_000, For: time.Minute}, Event{Since: at, At: at, Ran: 92 * time.Minute},
			"Finished: above 10 W, then below for 1 minute", "Finished at 14:10, after 1 hour 32 minutes."},
		{Rule{Kind: Unreachable, For: 24 * time.Hour}, Event{},
			"Can't be reached for 1 day", "Could not be reached for 1 day."},
	} {
		if got := c.rule.Describe(); got != c.describe {
			t.Errorf("got %q, want %q", got, c.describe)
		}
		if got := c.rule.Text(c.event); got != c.text {
			t.Errorf("got %q, want %q", got, c.text)
		}
	}
}
