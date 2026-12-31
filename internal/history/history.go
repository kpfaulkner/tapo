// Package history combines the polls of each plug into one-minute rows and
// saves them.
package history

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/store"
)

const saveTimeout = 10 * time.Second

// Saver stores a finished minute. *store.Store is one.
type Saver interface {
	Save(ctx context.Context, d store.Device, m store.Minute) error
}

// Recorder collects polls until their minute is over. It is safe for concurrent
// use.
type Recorder struct {
	saver Saver

	mu      sync.Mutex
	pending map[string]*minute // by MAC address
}

// minute adds up the polls of one plug.
type minute struct {
	device           store.Device
	start            time.Time
	samples, metered int
	power, maxPower  float64 // milliwatts
	voltage, current int     // millivolts and milliamps
	todayWh, monthWh *int
}

// NewRecorder returns a recorder that saves to s.
func NewRecorder(s Saver) *Recorder {
	return &Recorder{saver: s, pending: map[string]*minute{}}
}

// Add records a poll, and saves the minutes of any plug that are over by then, or
// are from before the clock was set back. saved is how many were saved. Failed polls are not recorded. A minute that
// cannot be saved is lost, so that a broken database does not use up memory.
func (r *Recorder) Add(s monitor.Status) (saved int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := s.Time.Truncate(time.Minute)
	saved, err = r.save(func(mac string, m *minute) bool {
		if mac == s.Info.MAC {
			return !m.start.Equal(start)
		}
		// Another plug can already be in the next minute, as they are polled at the
		// same time. Further ahead means that the clock was set back.
		return m.start.Before(start) || m.start.After(start.Add(time.Minute))
	})
	if s.Err != nil {
		return saved, err
	}
	if s.Info.MAC == "" {
		return saved, errors.Join(err, fmt.Errorf("%s did not report its MAC address", s.Addr))
	}

	m := r.pending[s.Info.MAC]
	if m == nil {
		m = &minute{start: start}
		r.pending[s.Info.MAC] = m
	}
	m.device = store.Device{MAC: s.Info.MAC, Name: s.Info.Name, Model: s.Info.Model}
	power := s.Reading.PowerWatts() * 1000
	m.samples++
	m.power += power
	m.maxPower = max(m.maxPower, power)
	if e := s.Reading.Meter; e != nil {
		m.metered++
		m.voltage += e.VoltageMillivolts
		m.current += e.CurrentMilliamps
	}
	if u := s.Reading.Usage; u != nil {
		m.todayWh, m.monthWh = new(u.TodayWh), new(u.MonthWh)
	}
	return saved, err
}

// Flush saves the unfinished minutes. Call it before closing the store.
func (r *Recorder) Flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.save(func(string, *minute) bool { return true })
	return err
}

func (r *Recorder) save(due func(mac string, m *minute) bool) (int, error) {
	saved := 0
	var errs []error
	for mac, m := range r.pending {
		if !due(mac, m) {
			continue
		}
		delete(r.pending, mac)
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		err := r.saver.Save(ctx, m.device, m.row())
		cancel()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		saved++
	}
	return saved, errors.Join(errs...)
}

func (m *minute) row() store.Minute {
	row := store.Minute{
		Start:              m.start,
		Samples:            m.samples,
		PowerAvgMilliwatts: int(math.Round(m.power / float64(m.samples))),
		PowerMaxMilliwatts: int(math.Round(m.maxPower)),
		TodayWh:            m.todayWh,
		MonthWh:            m.monthWh,
	}
	if m.metered > 0 {
		row.VoltageAvgMillivolts = new(m.voltage / m.metered)
		row.CurrentAvgMilliamps = new(m.current / m.metered)
	}
	return row
}
