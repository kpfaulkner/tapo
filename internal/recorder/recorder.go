// Package recorder polls the plugs in the background, saves their history, and
// passes live values to the app through the database.
package recorder

import (
	"context"
	"errors"
	"log"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kpfaulkner/tapo/internal/history"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
	"github.com/kpfaulkner/tapo/internal/traymenu"
)

const (
	beatInterval = time.Second
	dbTimeout    = 10 * time.Second

	// How often to look for plugs: normally, when one cannot be reached, as its
	// address may have changed, and when there are none.
	findInterval        = 5 * time.Minute
	findIntervalMissing = time.Minute
	findIntervalNone    = 15 * time.Second
)

// Shown when macOS seems to refuse access to the local network. It reports that
// as "no route to host", the same as for a device that is not there.
const blockedMessage = "macOS may be blocking access to your plugs. Allow Tapo Energy Monitor in " +
	"System Settings, Privacy & Security, Local Network."

var goos = runtime.GOOS // replaced in tests

func maybeBlocked(err error) bool { return goos == "darwin" && errors.Is(err, syscall.EHOSTUNREACH) }

// Plug is where a plug was found. Key stays the same when its address changes.
type Plug struct {
	Key, Addr string
}

// Config says what to record.
type Config struct {
	DB       *store.Store
	Interval time.Duration
	Log      *log.Logger

	// Fixed plugs are always polled. If there are any, Find is not used.
	Fixed []monitor.Target
	// Find looks for plugs on the network and Connect returns one of them.
	Find    func(context.Context) ([]Plug, error)
	Connect func(addr string) monitor.Device

	// Backup makes a backup of the database in a folder, which is empty for the
	// usual one. It is nil if there are to be none.
	Backup func(ctx context.Context, folder string) (warning string, err error)
	// Notify shows a notification to the user. It is nil if this system can't.
	Notify func(title, text string) error
	// Show shows the state in the icon beside the clock, if that is to be shown. It
	// is called every second and must not take long. It is nil if there is no icon.
	Show func(m traymenu.Menu, shown bool)
}

type recorder struct {
	Config
	history *history.Recorder
	alerts  *alerts
	polls   map[string]*polling // by key

	mu                       sync.Mutex
	findProblem, saveProblem string
	findBlocked              bool // as in maybeBlocked
}

// polling is the polling of one plug.
type polling struct {
	addr    string
	mac     string // empty until it is known. Only read this after done.
	cancel  context.CancelFunc
	done    chan struct{}
	missing atomic.Bool // the plug cannot be reached
	blocked atomic.Bool // as in maybeBlocked
}

func newRecorder(c Config) *recorder {
	r := &recorder{Config: c, polls: map[string]*polling{}}
	r.alerts = newAlerts(r)
	r.history = history.NewRecorder(r.alerts)
	return r
}

// Run records until ctx is done or the app asks it to stop. Call the database's
// StartRecorder first, before reading any settings such as the login. It clears
// old requests to stop, and one made after a change of those settings must count.
func Run(ctx context.Context, c Config) error {
	r := newRecorder(c)
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		for _, p := range r.polls {
			<-p.done
		}
		if err := r.history.Flush(); err != nil {
			c.Log.Print("save history: ", err)
		}
		if err := r.write(func(ctx context.Context) error { return c.DB.EndRecorder(ctx, "") }); err != nil {
			c.Log.Print("end recorder: ", err)
		}
	}()

	for _, t := range c.Fixed {
		r.start(ctx, t.Addr, t)
	}
	type result struct {
		plugs []Plug
		err   error
	}
	found := make(chan result, 1)
	finding := false
	var lastFind time.Time
	ticker := time.NewTicker(beatInterval)
	defer ticker.Stop()
	b := &backups{recorder: r}
	defer func() {
		cancel()
		b.running.Wait()
	}()
	for {
		if len(c.Fixed) == 0 && !finding && time.Since(lastFind) >= r.findDelay() {
			finding = true
			go func() {
				plugs, err := c.Find(ctx)
				found <- result{plugs, err}
			}()
		}
		select {
		case <-ctx.Done():
			return nil
		case f := <-found:
			finding, lastFind = false, time.Now()
			r.found(ctx, f.plugs, f.err)
		case <-ticker.C:
			var stop bool
			err := r.write(func(ctx context.Context) (err error) {
				stop, err = c.DB.Beat(ctx, r.message())
				return err
			})
			if err != nil {
				c.Log.Print("update recorder state: ", err)
			}
			if stop {
				return nil
			}
			b.check(ctx, time.Now())
			r.alerts.check(ctx, time.Now())
			r.show(ctx)
		}
	}
}

// show passes on the state to the icon beside the clock. That is read from the
// database, so that the icon and the app show the same.
func (r *recorder) show(ctx context.Context) {
	if r.Show == nil {
		return
	}
	var plugs []monitor.Status
	live, err := r.DB.Live(ctx)
	for _, l := range live {
		plugs = append(plugs, statusOf(l))
	}
	alerts, alertsErr := r.DB.AlertState(ctx)
	icon, iconErr := r.DB.Icon(ctx)
	if iconErr != nil {
		icon.Shown = true // to show the problem
	}
	if ctx.Err() != nil {
		return
	}
	problem := r.message()
	if err := errors.Join(err, alertsErr, iconErr); err != nil && problem == "" {
		problem = "Could not read the database: " + err.Error()
	}
	r.Show(traymenu.Make(plugs, problem, alerts.Unseen), icon.Shown)
}

// write runs a database write that must finish even while stopping.
func (r *recorder) write(fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	return fn(ctx)
}

func (r *recorder) findDelay() time.Duration {
	if len(r.polls) == 0 {
		return findIntervalNone
	}
	for _, p := range r.polls {
		if p.missing.Load() {
			return findIntervalMissing
		}
	}
	return findInterval
}

// found starts polling new plugs, and those that have moved at their new address.
// Plugs that did not answer stay as they are.
func (r *recorder) found(ctx context.Context, plugs []Plug, err error) {
	problem := ""
	switch {
	case err != nil:
		problem = "Could not look for plugs: " + err.Error()
	case len(plugs) == 0 && len(r.polls) == 0:
		problem = "No plugs found yet, still looking."
	}
	r.mu.Lock()
	changed := problem != r.findProblem
	r.findProblem, r.findBlocked = problem, maybeBlocked(err)
	r.mu.Unlock()
	if changed && problem != "" {
		r.Log.Print(problem)
	}

	for _, f := range plugs {
		if p := r.polls[f.Key]; p != nil && p.addr == f.Addr {
			continue
		}
		// Stop polling this plug's old address, and whichever plug had its new one.
		for _, key := range slices.Collect(maps.Keys(r.polls)) {
			if key == f.Key || r.polls[key].addr == f.Addr {
				r.stop(key)
			}
		}
		r.Log.Printf("polling plug %s at %s", f.Key, f.Addr)
		r.start(ctx, f.Key, monitor.Target{Addr: f.Addr, Device: r.Connect(f.Addr)})
	}
}

func (r *recorder) start(ctx context.Context, key string, t monitor.Target) {
	addr := t.Addr
	ctx, cancel := context.WithCancel(ctx)
	p := &polling{addr: addr, cancel: cancel, done: make(chan struct{})}
	if len(r.Fixed) == 0 {
		p.mac = key
	}
	r.polls[key] = p
	lastProblem := ""
	c := &catchUp{recorder: r, device: t.Device}
	go func() {
		defer close(p.done)
		monitor.Run(ctx, []monitor.Target{t}, r.Interval, func(s monitor.Status) {
			problem := ""
			if s.Err != nil {
				problem = s.Err.Error()
			}
			// Log changes only, not every poll.
			if (problem == "") != (lastProblem == "") {
				if problem == "" {
					r.Log.Printf("%s: working again", addr)
				} else {
					r.Log.Printf("%s: %s", addr, problem)
				}
			}
			lastProblem = problem
			p.missing.Store(s.Err != nil && !errors.Is(s.Err, plug.ErrAuthRejected))
			p.blocked.Store(maybeBlocked(s.Err))
			if s.Info.MAC != "" {
				p.mac = s.Info.MAC
			}
			r.alerts.answered(p.mac, !p.missing.Load())
			r.save(s)
			c.check(ctx, s)
		})
	}()
}

func (r *recorder) stop(key string) {
	p := r.polls[key]
	p.cancel()
	<-p.done
	r.alerts.answered(p.mac, false)
	delete(r.polls, key)
	if err := r.write(func(ctx context.Context) error { return r.DB.RemoveLive(ctx, p.addr) }); err != nil {
		r.Log.Print("remove live values: ", err)
	}
}

// save is called by all of the pollers, each on its own goroutine.
func (r *recorder) save(s monitor.Status) {
	liveErr := r.write(func(ctx context.Context) error { return r.DB.SaveLive(ctx, liveOf(s)) })
	saved, err := r.history.Add(s)
	err = errors.Join(liveErr, err)
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case err != nil:
		problem := "Recording problem: " + err.Error()
		if problem != r.saveProblem {
			r.Log.Print(problem)
		}
		r.saveProblem = problem
	case saved > 0:
		r.saveProblem = ""
	}
}

func (r *recorder) message() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	problem := r.findProblem
	if r.findBlocked || r.allBlocked() {
		problem = blockedMessage
	}
	return strings.TrimSpace(problem + " " + r.saveProblem)
}

// allBlocked reports whether every plug may be blocked. A single one is more
// likely to be switched off.
func (r *recorder) allBlocked() bool {
	for _, p := range r.polls {
		if !p.blocked.Load() {
			return false
		}
	}
	return len(r.polls) > 0
}

// The problems that the app tells apart.
const (
	problemRejected    = "rejected"
	problemUnreachable = "unreachable"
)

var errUnreachable = errors.New("plug cannot be reached")

func liveOf(s monitor.Status) store.Live {
	l := store.Live{
		Address:         s.Addr,
		Device:          store.Device{MAC: s.Info.MAC, Name: s.Info.Name, Model: s.Info.Model},
		PolledAt:        s.Time,
		On:              s.Info.On,
		PowerMilliwatts: int(s.Reading.PowerWatts() * 1000),
	}
	switch {
	case errors.Is(s.Err, plug.ErrAuthRejected):
		l.Problem = problemRejected
	case s.Err != nil:
		l.Problem = problemUnreachable
	}
	if m := s.Reading.Meter; m != nil {
		l.VoltageMillivolts, l.CurrentMilliamps = new(m.VoltageMillivolts), new(m.CurrentMilliamps)
	}
	if u := s.Reading.Usage; u != nil {
		l.TodayWh, l.MonthWh = new(u.TodayWh), new(u.MonthWh)
	}
	return l
}

func statusOf(l store.Live) monitor.Status {
	s := monitor.Status{
		Addr: l.Address,
		Time: l.PolledAt,
		Info: plug.Info{MAC: l.Device.MAC, Name: l.Device.Name, Model: l.Device.Model, On: l.On},
	}
	switch l.Problem {
	case "":
	case problemRejected:
		s.Err = plug.ErrAuthRejected
	default:
		s.Err = errUnreachable
	}
	if l.VoltageMillivolts != nil && l.CurrentMilliamps != nil {
		s.Reading.Meter = &plug.Meter{PowerMilliwatts: l.PowerMilliwatts,
			VoltageMillivolts: *l.VoltageMillivolts, CurrentMilliamps: *l.CurrentMilliamps}
	}
	if l.TodayWh != nil && l.MonthWh != nil {
		s.Reading.Usage = &plug.Usage{PowerMilliwatts: l.PowerMilliwatts, TodayWh: *l.TodayWh, MonthWh: *l.MonthWh}
	}
	return s
}
