package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/kpfaulkner/tapo/internal/backup"
	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/sim"
	"github.com/kpfaulkner/tapo/internal/store"
	"github.com/kpfaulkner/tapo/internal/tray"
	"github.com/kpfaulkner/tapo/internal/version"
)

// How long to wait for plugs to answer discovery.
const discoveryWait = 3 * time.Second

// runRecorder records until it is asked to stop. It does nothing if another
// recorder is already running.
func runRecorder(ctx context.Context, s settings) error {
	s.build = version.Build()
	db, err := s.open()
	if err != nil {
		logFailure(s, err)
		return err
	}
	defer func() { _ = db.Close() }()
	lock, err := recorder.Lock(s.db)
	if errors.Is(err, recorder.ErrLocked) {
		return nil
	}
	if err != nil {
		err = fmt.Errorf("lock the database: %w", err)
		logFailure(s, err)
		return err
	}
	defer func() { _ = lock.Close() }()

	logFile, err := recorder.OpenLog(filepath.Join(filepath.Dir(s.db), "recorder.log"))
	if err != nil {
		return err
	}
	// Without a console, writing to stderr fails, so the file comes first.
	logger := log.New(io.MultiWriter(logFile, os.Stderr), "", log.LstdFlags)
	logger.Print("recorder started, version ", version.String())

	c := recorder.Config{DB: db, Interval: s.interval, Log: logger}
	if tray.Supported {
		setting, err := db.Icon(ctx)
		if err != nil {
			err = fmt.Errorf("read the icon setting: %w", err)
			logFailure(s, err)
			return err
		}
		icon := tray.New(s.title(), setting.Shown, iconActions(ctx, s, db, logger))
		defer icon.Close()
		c.Notify, c.Show = icon.Notify, icon.Show
	}
	if err := record(ctx, s, c, creds.Load); err != nil {
		logger.Print(err)
		return err
	}
	logger.Print("recorder stopped")
	return nil
}

// logFailure logs why the recorder can't start. When it was started at login,
// nobody sees it otherwise.
func logFailure(s settings, problem error) {
	if s.db == "" {
		return
	}
	f, err := recorder.OpenLog(filepath.Join(filepath.Dir(s.db), "recorder.log"))
	if err != nil {
		return
	}
	log.New(f, "", log.LstdFlags).Printf("recorder version %s could not start: %v", version.String(), problem)
}

// fixedTargets returns the plugs at the given addresses. live is what the last
// recorder knew, which tells which plug it is if one doesn't answer.
func fixedTargets(hosts []string, live []store.Live, connect func(addr string) monitor.Device) []monitor.Target {
	var out []monitor.Target
	for _, h := range slices.Compact(slices.Sorted(slices.Values(hosts))) {
		t := monitor.Target{Addr: h, Device: connect(h)}
		for _, l := range live {
			if l.Address == h {
				t.Info = plug.Info{MAC: l.Device.MAC, Name: l.Device.Name, Model: l.Device.Model}
			}
		}
		out = append(out, t)
	}
	return out
}

// record sets up the plugs in c and records until it is asked to stop. load
// returns the login.
func record(ctx context.Context, s settings, c recorder.Config, load func() (plug.Credentials, error)) error {
	// StartRecorder clears this.
	live, err := c.DB.Live(ctx)
	if err != nil {
		return fmt.Errorf("start recorder: %w", err)
	}
	if err := c.DB.StartRecorder(ctx, s.build); err != nil {
		return fmt.Errorf("start recorder: %w", err)
	}
	if s.simulate {
		c.Fixed = sim.Targets()
	} else {
		c.Backup = func(ctx context.Context, folder string) (string, error) {
			return backup.Make(ctx, c.DB, s.db, folder, time.Now())
		}
		account, err := load()
		if err != nil {
			return errors.Join(err, c.DB.EndRecorder(ctx, "The recorder could not start: "+err.Error()))
		}
		c.Find = findPlugs
		c.Connect = func(addr string) monitor.Device { return plug.NewClient(addr, account) }
		c.Fixed = fixedTargets(s.hosts, live, c.Connect)
	}
	return recorder.Run(ctx, c)
}

// iconActions returns what the icon beside the clock does.
func iconActions(ctx context.Context, s settings, db *store.Store, logger *log.Logger) tray.Actions {
	window := &opener{
		show: func() bool { return tray.ShowWindow(s.title()) },
		start: func() (wait func() error, err error) {
			program, err := os.Executable()
			if err != nil {
				return nil, err
			}
			command := exec.Command(program, s.args()...)
			return command.Wait, command.Start()
		},
	}
	return tray.Actions{
		Open: func() {
			go func() {
				if err := window.open(); err != nil {
					logger.Print("open the app: ", err)
				}
			}()
		},
		Stop: func() {
			logger.Print("stopped from the icon beside the clock")
			if err := db.Pause(ctx); err != nil {
				logger.Print("stop recording: ", err)
			}
		},
		StopNote: func() string {
			a := &application{settings: s, entry: autostartName()}
			if a.keeps() {
				return "Nothing is recorded until you open the app again, or sign in to Windows again."
			}
			return "Nothing is recorded until you open the app again."
		},
		Problem: func(err error) { logger.Print(err) },
	}
}

// openTimeout is how long the window can take to appear before a click on the
// icon tries again.
const openTimeout = 15 * time.Second

// opener shows the window of the app, and starts the app if there is none.
type opener struct {
	show  func() bool // brings the window to the front, if there is one
	start func() (wait func() error, err error)

	mu      sync.Mutex
	started time.Time // of an app that is still running, or zero
}

// open returns when the window is in front, or the app that it started is
// starting. That takes a moment, in which a double click must not start another.
func (o *opener) open() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.show() || time.Since(o.started) < openTimeout {
		return nil
	}
	wait, err := o.start()
	if err != nil {
		return err
	}
	at := time.Now()
	o.started = at
	go func() {
		_ = wait() // it reports its own problems
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.started.Equal(at) {
			o.started = time.Time{}
		}
	}()
	return nil
}

// findPlugs returns the energy plugs that answer discovery.
func findPlugs(ctx context.Context) ([]recorder.Plug, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryWait)
	defer cancel()
	found, err := plug.Discover(ctx)
	if err != nil {
		return nil, fmt.Errorf("discover plugs: %w", err)
	}
	return energyPlugs(found), nil
}

// energyPlugs returns those that measure energy.
func energyPlugs(found []plug.Found) []recorder.Plug {
	var out []recorder.Plug
	for _, f := range found {
		if !f.HasEnergyMonitoring() {
			continue
		}
		p := recorder.Plug{Key: f.MAC, Addr: f.Addr.String()}
		if p.Key == "" {
			p.Key = p.Addr
		}
		out = append(out, p)
	}
	return out
}
