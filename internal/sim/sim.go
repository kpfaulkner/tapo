// Package sim provides simulated plugs, for working on the UI without hardware.
package sim

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
)

var errOffline = errors.New("simulated: plug is offline")

// Plug is a simulated plug. It draws a varying load and adds up the energy used
// between readings. Like plug.Client, it is not safe for concurrent use.
type Plug struct {
	name, mac      string
	watts, jitter  float64
	todayWh, monWh float64
	// The plug is unreachable for the last part of each cycle. Zero is never.
	cycle, offline time.Duration

	started, last time.Time
}

// Targets returns a varied set of plugs: steady, variable, switched off, and one
// that drops off the network for 15 seconds of every 45. The addresses are from
// a range reserved for documentation, so they cannot be real devices.
func Targets() []monitor.Target {
	return []monitor.Target{
		{Addr: "192.0.2.11", Device: &Plug{name: "Fridge", mac: "02-00-00-00-00-11", watts: 95, jitter: 15, todayWh: 840, monWh: 24100}},
		{Addr: "192.0.2.12", Device: &Plug{name: "Office PC", mac: "02-00-00-00-00-12", watts: 210, jitter: 90, todayWh: 1320, monWh: 31800}},
		{Addr: "192.0.2.13", Device: &Plug{name: "Heater", mac: "02-00-00-00-00-13", todayWh: 0, monWh: 5200}},
		{Addr: "192.0.2.14", Device: &Plug{name: "TV", mac: "02-00-00-00-00-14", watts: 120, jitter: 25, todayWh: 260, monWh: 7900,
			cycle: 45 * time.Second, offline: 15 * time.Second}},
	}
}

// Info implements monitor.Device.
func (p *Plug) Info(context.Context) (plug.Info, error) {
	if p.isOffline() {
		return plug.Info{}, errOffline
	}
	return plug.Info{Name: p.name, Model: "P110M", MAC: p.mac, Firmware: "simulated", On: p.watts > 0}, nil
}

// Read implements monitor.Device.
func (p *Plug) Read(context.Context) (plug.Reading, error) {
	if p.isOffline() {
		return plug.Reading{}, errOffline
	}
	now := time.Now()
	watts := p.watts + p.jitter*(2*rand.Float64()-1)
	if !p.last.IsZero() {
		wh := watts * now.Sub(p.last).Hours()
		p.todayWh += wh
		p.monWh += wh
	}
	p.last = now

	volts := 240 + 2*(2*rand.Float64()-1)
	mw := int(watts * 1000)
	return plug.Reading{
		Usage: &plug.Usage{PowerMilliwatts: mw, TodayWh: int(p.todayWh), MonthWh: int(p.monWh)},
		Meter: &plug.Meter{
			PowerMilliwatts:   mw,
			VoltageMillivolts: int(volts * 1000),
			CurrentMilliamps:  int(watts / volts * 1000),
		},
	}, nil
}

// History gives every hour the plug's usual load, as if it had always been on.
func (p *Plug) History(_ context.Context, last time.Time, days int) (plug.History, error) {
	if p.isOffline() {
		return plug.History{}, errOffline
	}
	h := plug.History{Clock: time.Now().In(last.Location())}
	y, m, d := last.Date()
	for i := range days {
		date := time.Date(y, m, d-days+1+i, 0, 0, 0, 0, last.Location())
		hours := 24
		if date.Format(time.DateOnly) == h.Clock.Format(time.DateOnly) {
			hours = h.Clock.Hour() + 1
		}
		day := plug.HistoryDay{Date: date}
		for range hours {
			day.Wh = append(day.Wh, int(p.watts))
		}
		h.Days = append(h.Days, day)
	}
	return h, nil
}

// PowerHistory gives the plug's usual load, like History.
func (p *Plug) PowerHistory(_ context.Context, from, to time.Time) ([]plug.PowerPoint, error) {
	if p.isOffline() {
		return nil, errOffline
	}
	var out []plug.PowerPoint
	for at := from; at.Before(to); at = at.Add(plug.PowerStep) {
		out = append(out, plug.PowerPoint{At: at, Watts: int(p.watts), OK: true})
	}
	return out, nil
}

func (p *Plug) isOffline() bool {
	if p.cycle == 0 {
		return false
	}
	if p.started.IsZero() {
		p.started = time.Now()
	}
	return time.Since(p.started)%p.cycle >= p.cycle-p.offline
}
