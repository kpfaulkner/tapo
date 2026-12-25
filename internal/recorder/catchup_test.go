package recorder

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
)

// meter is a plug that knows its true use in every minute.
type meter struct {
	fakePlug
	start time.Time // midnight
	wh    []int     // in each minute
	asked int
	err   error
	off   time.Duration // of its clock
	days  int           // that were asked for

	powers   int // how often power was asked for
	powerErr error
}

func newMeter(start time.Time, days int, use func(minute int) int) *meter {
	m := &meter{fakePlug: fakePlug{mac: "m"}, start: start}
	for i := range days * 25 * 60 {
		m.wh = append(m.wh, use(i))
	}
	return m
}

func (m *meter) today(at time.Time) int {
	sum := 0
	for i, wh := range m.wh {
		t := m.start.Add(time.Duration(i) * time.Minute)
		if !t.After(at) && t.Format(time.DateOnly) == at.Format(time.DateOnly) {
			sum += wh
		}
	}
	return sum
}

func (m *meter) History(_ context.Context, last time.Time, days int) (plug.History, error) {
	m.asked++
	m.days = days
	if m.err != nil {
		return plug.History{}, m.err
	}
	h := plug.History{Clock: last.Add(m.off)}
	y, mo, d := last.Date()
	for i := range days {
		h.Days = append(h.Days, plug.HistoryDay{Date: time.Date(y, mo, d-days+1+i, 0, 0, 0, 0, last.Location()), Wh: make([]int, 24)})
	}
	for i, wh := range m.wh {
		t := m.start.Add(time.Duration(i) * time.Minute)
		for _, day := range h.Days {
			if !t.After(last) && day.Date.Format(time.DateOnly) == t.Format(time.DateOnly) {
				day.Wh[t.Hour()] += wh
			}
		}
	}
	h.Days[days-1].Wh = h.Days[days-1].Wh[:h.Clock.Hour()+1]
	return h, nil
}

// PowerHistory gives 10 W for every hour of the day, but does not know about 3:00.
func (m *meter) PowerHistory(_ context.Context, from, to time.Time) ([]plug.PowerPoint, error) {
	m.powers++
	if m.powerErr != nil {
		return nil, m.powerErr
	}
	if to.Sub(from) > plug.MaxPowerHistory {
		return nil, errors.New("too long")
	}
	var out []plug.PowerPoint
	for at := from.Add(-plug.PowerStep); at.Before(to.Add(plug.PowerStep)); at = at.Add(plug.PowerStep) { // more than asked
		out = append(out, plug.PowerPoint{At: at, Watts: 10 * at.In(m.start.Location()).Hour(),
			OK: at.In(m.start.Location()).Format("15:04") != "03:00"})
	}
	return out, nil
}

// night records a meter from start until the end, but not in the gaps, and returns
// what fills them.
func night(t *testing.T, m *meter, until time.Time, gaps ...[2]time.Time) (*catchUp, *store.Store, *bytes.Buffer) {
	t.Helper()
	db, _ := openDB(t)
next:
	for at := m.start; at.Before(until); at = at.Add(time.Minute) {
		for _, g := range gaps {
			if !at.Before(g[0]) && at.Before(g[1]) {
				continue next
			}
		}
		if err := db.Save(t.Context(), store.Device{MAC: "m", Name: "Meter"}, store.Minute{Start: at, Samples: 1, TodayWh: new(m.today(at))}); err != nil {
			t.Fatal(err)
		}
	}
	var logged bytes.Buffer
	r := newRecorder(Config{DB: db, Log: log.New(&logged, "", 0)})
	return &catchUp{recorder: r, device: m}, db, &logged
}

// polls lets a recorder that has just started poll until the given time.
func polls(t *testing.T, c *catchUp, from, until time.Time) {
	t.Helper()
	for at := from; !at.After(until); at = at.Add(30 * time.Second) {
		c.check(t.Context(), monitor.Status{Addr: "1", Time: at, Info: plug.Info{MAC: "m", Name: "Meter"}})
	}
}

func TestFillsGapsWithTheTruth(t *testing.T) {
	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	half := time.FixedZone("ACST", 9*3600+1800)
	for _, tt := range []struct {
		name     string
		start    time.Time
		from, to time.Duration // of the gap
		again    time.Duration // the start of a second one of half an hour, or 0
	}{
		{"a night", time.Date(2026, 12, 25, 0, 0, 0, 0, sydney), 22*time.Hour + 46*time.Minute, 31 * time.Hour, 0},
		{"within a day", time.Date(2026, 12, 25, 0, 0, 0, 0, half), 9*time.Hour + 10*time.Minute, 14*time.Hour + 50*time.Minute, 0},
		{"within an hour", time.Date(2026, 12, 25, 0, 0, 0, 0, half), 9*time.Hour + 10*time.Minute, 9*time.Hour + 35*time.Minute, 0},
		{"two in an hour", time.Date(2026, 12, 25, 0, 0, 0, 0, half), 7 * time.Hour, 9*time.Hour + 15*time.Minute, 9*time.Hour + 25*time.Minute},
		{"three days", time.Date(2026, 12, 25, 0, 0, 0, 0, sydney), 5*time.Hour + 20*time.Minute, 80 * time.Hour, 0},
		{"clocks forward", time.Date(2026, 10, 3, 0, 0, 0, 0, sydney), 20 * time.Hour, 33 * time.Hour, 0},
		{"clocks back", time.Date(2026, 4, 4, 0, 0, 0, 0, sydney), 20 * time.Hour, 33 * time.Hour, 0},
	} {
		// Different in every hour, and the same within one.
		m := newMeter(tt.start, 5, func(i int) int { return 1 + (i/60*7)%11 })
		from, to := tt.start.Add(tt.from), tt.start.Add(tt.to)
		gaps := [][2]time.Time{{from, to}}
		until := to.Add(3 * time.Hour)
		if tt.again > 0 {
			gaps = append(gaps, [2]time.Time{tt.start.Add(tt.again), tt.start.Add(tt.again + 30*time.Minute)})
		}
		c, db, logged := night(t, m, until, gaps...)
		polls(t, c, until.Add(-5*time.Minute), until)
		if m.asked != 1 || !strings.Contains(logged.String(), "filled gaps") {
			t.Errorf("%s: asked %d times. Log: %s", tt.name, m.asked, logged)
		}
		uses, err := graph.LoadUse(t.Context(), db, true, tt.start, until)
		if err != nil {
			t.Fatal(err)
		}
		truth := make([]float64, len(uses[0].Energy))
		for i, wh := range m.wh {
			at := tt.start.Add(time.Duration(i) * time.Minute)
			for n := len(truth) - 1; n >= 0 && at.Before(until); n-- {
				if !uses[0].Energy[n].Start.After(at) {
					truth[n] += float64(wh) / 1000
					break
				}
			}
		}
		var caught, estimated float64
		for i, p := range uses[0].Energy {
			// The hours that the plug can't tell apart are only right together.
			limit := 1e-6
			if tt.name == "clocks back" && p.Start.Format("2 15") == "5 02" {
				limit = 0.3
			}
			if math.Abs(p.Value-truth[i]) > limit {
				t.Errorf("%s: %v: %.4f kWh, want %.4f", tt.name, p.Start, p.Value, truth[i])
			}
			caught += uses[0].CaughtUp[i].Value
			estimated += uses[0].Estimated[i].Value
		}
		if caught == 0 || estimated > 0.02 { // the very first minute is always an estimate
			t.Errorf("%s: %.3f caught up, %.3f estimated", tt.name, caught, estimated)
		}
	}
}

func TestAsksForAnHourWhenItIsOver(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.FixedZone("ACST", 9*3600+1800))
	m := newMeter(start, 3, func(int) int { return 2 })
	back := start.Add(30*time.Hour + 20*time.Minute)
	c, db, _ := night(t, m, back.Add(2*time.Minute), [2]time.Time{start.Add(22 * time.Hour), back})
	hours := func(want int) {
		t.Helper()
		if got, err := db.Hours(t.Context(), "m", start); err != nil || len(got) != want {
			t.Errorf("%d hours, error %v; want %d", len(got), err, want)
		}
	}
	polls(t, c, back, back.Add(30*time.Second))
	hours(0) // the gap doesn't show yet
	polls(t, c, back.Add(time.Minute), back.Add(35*time.Minute))
	hours(8)
	polls(t, c, back.Add(36*time.Minute), back.Add(42*time.Minute)) // until 7:02
	hours(9)
	if m.asked != 2 || m.days != 1 {
		t.Errorf("asked %d times, the last for %d days", m.asked, m.days)
	}
	polls(t, c, back.Add(43*time.Minute), back.Add(5*time.Hour))
	if m.asked != 2 {
		t.Error("asked again without a reason")
	}
}

func TestProblemsWithThePlugsHistory(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	back := start.Add(30 * time.Hour)
	for _, tt := range []struct {
		name  string
		err   error
		off   time.Duration
		asked int // in the 5 hours after
	}{
		{"unreachable", errors.New("timeout"), 0, catchUpTries},
		{"wrong clock", nil, 2 * time.Hour, catchUpTries},
		{"refused", fmt.Errorf("wrapped: %w", plug.ErrRefused), 0, 1},
	} {
		m := newMeter(start, 3, func(int) int { return 2 })
		m.err, m.off = tt.err, tt.off
		c, db, logged := night(t, m, back.Add(2*time.Minute), [2]time.Time{start.Add(22 * time.Hour), back})
		polls(t, c, back, back.Add(5*time.Hour))
		if n := strings.Count(logged.String(), "\n"); m.asked != tt.asked || n != 1 {
			t.Errorf("%s: asked %d times, %d lines in the log: %s", tt.name, m.asked, n, logged)
		}
		if got, err := db.Hours(t.Context(), "m", start); err != nil || len(got) != 0 {
			t.Errorf("%s: saved %v, error %v", tt.name, got, err)
		}
	}
}

// The recorder must ask by itself, between polls.
func TestRecorderCatchesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // which has its own clock, so a minute passes at once
		db, _ := openDB(t)
		r := newRecorder(Config{DB: db, Interval: 5 * time.Second, Log: log.New(io.Discard, "", 0)})
		now := time.Now()
		y, mo, d := now.Date()
		m := newMeter(time.Date(y, mo, d-1, 0, 0, 0, 0, now.Location()), 3, func(int) int { return 1 })
		at := now.Add(-4 * time.Hour)
		if err := db.Save(t.Context(), store.Device{MAC: "m"}, store.Minute{Start: at, Samples: 1, TodayWh: new(m.today(at))}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		r.start(ctx, "m", monitor.Target{Addr: "1", Device: m})
		time.Sleep(2 * time.Minute)
		cancel()
		<-r.polls["m"].done
		if hours, err := db.Hours(t.Context(), "m", now.Add(-6*time.Hour)); err != nil || len(hours) != 4 {
			t.Errorf("got %+v, error %v", hours, err)
		}
	})
}

func TestFillsPower(t *testing.T) {
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.FixedZone("ACST", 9*3600+1800))
	from, back := start.Add(22*time.Hour+46*time.Minute), start.Add(55*time.Hour+7*time.Minute)
	m := newMeter(start, 4, func(int) int { return 1 })
	c, db, logged := night(t, m, back.Add(30*time.Minute), [2]time.Time{from, back})
	polls(t, c, back, back.Add(2*time.Minute))
	if m.powers != 3 { // for 32 hours, with polls in between
		t.Errorf("asked %d times", m.powers)
	}
	// The plug may not have stored the last minutes yet.
	if got, err := db.GapPower(t.Context(), "m", back.Add(-10*time.Minute), back); err != nil || len(got) != 0 {
		t.Errorf("already have %v, error %v", got, err)
	}
	polls(t, c, back.Add(150*time.Second), back.Add(25*time.Minute))
	got, err := db.GapPower(t.Context(), "m", start, back.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	first, last := start.Add(22*time.Hour+50*time.Minute), start.Add(55*time.Hour+5*time.Minute)
	if want := int(last.Sub(first)/plug.PowerStep) + 1; len(got) != want || !got[0].At.Equal(first) || !got[want-1].At.Equal(last) {
		t.Fatalf("%d times from %v to %v, want %d", len(got), got[0].At, got[len(got)-1].At, want)
	}
	for _, p := range got {
		at := p.At.In(start.Location())
		if known := at.Hour() != 3 || at.Minute() != 0; p.OK != known || known && p.Watts != 10*at.Hour() {
			t.Errorf("%v: %+v", at, p)
		}
	}
	if !strings.Contains(logged.String(), "filled the power at") {
		t.Errorf("log: %s", logged)
	}
	if m.powers != 5 { // the last two become ready one by one
		t.Errorf("asked %d times in all", m.powers)
	}
	n := m.powers
	polls(t, c, back.Add(25*time.Minute), back.Add(3*time.Hour))
	if m.powers != n {
		t.Error("asked again for what is there")
	}
}

// Power is an extra: hours must be filled without it.
func TestProblemsWithThePlugsPower(t *testing.T) {
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	back := start.Add(30 * time.Hour)
	for _, tt := range []struct {
		name   string
		err    error
		off    time.Duration
		powers int
		hours  int
	}{
		{"refused", fmt.Errorf("wrapped: %w", plug.ErrRefused), 0, 1, 9},
		{"unreachable", errors.New("timeout"), 0, 2 * catchUpTries, 9}, // again with the last hour
		{"wrong clock", nil, time.Hour, 0, 0},
	} {
		m := newMeter(start, 3, func(int) int { return 2 })
		m.powerErr, m.off = tt.err, tt.off
		c, db, logged := night(t, m, back.Add(2*time.Minute), [2]time.Time{start.Add(22 * time.Hour), back})
		polls(t, c, back, back.Add(5*time.Hour))
		hours, err := db.Hours(t.Context(), "m", start)
		if err != nil || len(hours) != tt.hours || m.powers != tt.powers {
			t.Errorf("%s: %d hours, asked for power %d times, error %v. Log: %s", tt.name, len(hours), m.powers, err, logged)
		}
		if got, err := db.GapPower(t.Context(), "m", start, back); err != nil || len(got) != 0 {
			t.Errorf("%s: saved %v, error %v", tt.name, got, err)
		}
	}

	// With the hours there already, the clock still has to be right.
	m := newMeter(start, 3, func(int) int { return 2 })
	m.powerErr = errors.New("timeout")
	c, db, _ := night(t, m, back.Add(2*time.Minute), [2]time.Time{start.Add(22 * time.Hour), back})
	polls(t, c, back, back.Add(2*time.Minute))
	m.powerErr, m.off = nil, time.Hour
	again := &catchUp{recorder: c.recorder, device: m}
	polls(t, again, back, back.Add(5*time.Minute))
	if got, err := db.GapPower(t.Context(), "m", start, back); err != nil || len(got) != 0 {
		t.Errorf("wrong clock later: saved %v, error %v", got, err)
	}
}
