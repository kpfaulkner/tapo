// Package monitor polls a set of plugs and reports what it learns about them.
package monitor

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
)

const pollTimeout = 25 * time.Second

// Device is a plug that can be polled: a *plug.Client, or a simulated one.
type Device interface {
	Info(ctx context.Context) (plug.Info, error)
	Read(ctx context.Context) (plug.Reading, error)
}

// Target is a device and the address that identifies it.
type Target struct {
	Addr   string
	Device Device
}

// Status is the latest knowledge about one plug. When Err is set, Info and
// Reading hold the last good values, or are zero if there never were any.
type Status struct {
	Addr    string
	Time    time.Time // when the poll finished
	Info    plug.Info
	Reading plug.Reading
	Err     error
}

// Run polls every target at the given interval until ctx is done, calling report
// after each poll. Targets are polled independently, so a slow one does not hold
// up the rest, and report must be safe to call from several goroutines. A target
// that rejects the credentials is not polled again, to avoid locking the plug.
func Run(ctx context.Context, targets []Target, interval time.Duration, report func(Status)) {
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Go(func() { poll(ctx, t, interval, report) })
	}
	wg.Wait()
}

func poll(ctx context.Context, t Target, interval time.Duration, report func(Status)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	s := Status{Addr: t.Addr}
	for {
		info, reading, err := sample(ctx, t.Device)
		if ctx.Err() != nil {
			return
		}
		s.Time, s.Err = time.Now(), err
		if err == nil {
			s.Info, s.Reading = info, reading
		}
		report(s)
		if errors.Is(err, plug.ErrAuthRejected) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sample(ctx context.Context, d Device) (plug.Info, plug.Reading, error) {
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	info, err := d.Info(ctx)
	if err != nil {
		return plug.Info{}, plug.Reading{}, err
	}
	reading, err := d.Read(ctx)
	return info, reading, err
}
