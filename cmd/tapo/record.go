package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/sim"
)

// How long to wait for plugs to answer discovery.
const discoveryWait = 3 * time.Second

// runRecorder records until it is asked to stop. It does nothing if another
// recorder is already running.
func runRecorder(ctx context.Context, s settings) error {
	db, err := s.open()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	lock, err := recorder.Lock(s.db)
	if errors.Is(err, recorder.ErrLocked) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	logFile, err := recorder.OpenLog(filepath.Join(filepath.Dir(s.db), "recorder.log"))
	if err != nil {
		return err
	}
	// Without a console, writing to stderr fails, so the file comes first.
	logger := log.New(io.MultiWriter(logFile, os.Stderr), "", log.LstdFlags)
	logger.Print("recorder started")

	c := recorder.Config{DB: db, Interval: s.interval, Log: logger}
	if s.simulate {
		c.Fixed = sim.Targets()
	} else {
		account, err := creds.Load()
		if err != nil {
			logger.Print(err)
			return errors.Join(err, db.EndRecorder(ctx, "The recorder could not start: "+err.Error()))
		}
		c.Find = findPlugs
		c.Connect = func(addr string) monitor.Device { return plug.NewClient(addr, account) }
		slices.Sort(s.hosts)
		for _, h := range slices.Compact(s.hosts) {
			c.Fixed = append(c.Fixed, monitor.Target{Addr: h, Device: c.Connect(h)})
		}
	}
	if err := recorder.Run(ctx, c); err != nil {
		logger.Print(err)
		return err
	}
	logger.Print("recorder stopped")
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
	return out, nil
}
