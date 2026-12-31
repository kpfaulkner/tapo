package traymenu

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/kpfaulkner/tapo/internal/appicon"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
)

func status(name string, milliwatts, todayWh int) monitor.Status {
	return monitor.Status{Addr: "addr of " + name, Info: plug.Info{Name: name},
		Reading: plug.Reading{Usage: &plug.Usage{PowerMilliwatts: milliwatts, TodayWh: todayWh}}}
}

func offline(s monitor.Status) monitor.Status {
	s.Err = errors.New("unreachable")
	return s
}

func TestMake(t *testing.T) {
	lamp, heater := status("Lamp", 7400, 120), status("Heater", 405_000, 3100)
	for name, c := range map[string]struct {
		plugs   []monitor.Status
		problem string
		unseen  int
		tip     string
		mark    appicon.Mark
	}{
		"recording":     {plugs: []monitor.Status{lamp, heater}, tip: "412 W now, 3.2 kWh today. 2 of 2 plugs online."},
		"little power":  {plugs: []monitor.Status{lamp}, tip: "7.4 W now, 0.1 kWh today. 1 of 1 plugs online."},
		"one is off":    {plugs: []monitor.Status{lamp, offline(heater)}, tip: "7.4 W now, 3.2 kWh today. 1 of 2 plugs online."},
		"none answer":   {plugs: []monitor.Status{offline(lamp), offline(heater)}, tip: "No plug can be reached.", mark: appicon.Problem},
		"no plugs":      {problem: "No plugs found yet, still looking.", tip: "No plugs found yet, still looking.", mark: appicon.Problem},
		"just started":  {},
		"saving fails":  {plugs: []monitor.Status{lamp}, problem: "Recording problem: disk full", tip: "7.4 W now, 0.1 kWh today. 1 of 1 plugs online.\nRecording problem: disk full", mark: appicon.Problem},
		"alert":         {plugs: []monitor.Status{lamp}, unseen: 1, tip: "7.4 W now, 0.1 kWh today. 1 of 1 plugs online.\n1 new alert.", mark: appicon.Alert},
		"alert and all": {plugs: []monitor.Status{offline(lamp)}, unseen: 2, tip: "2 new alerts.\nNo plug can be reached.", mark: appicon.Alert},
	} {
		if got := Make(c.plugs, c.problem, c.unseen); got.Tip != c.tip || got.Mark != c.mark {
			t.Errorf("%s: got %q with mark %d, want %q with %d", name, got.Tip, got.Mark, c.tip, c.mark)
		}
	}
}

func TestPlugsWithTheSameName(t *testing.T) {
	with := func(mac string, s monitor.Status) monitor.Status {
		s.Info.MAC = mac
		return s
	}
	nameless := with("d", status("", 1000, 0))
	nameless.Addr = "192.0.2.1"
	got := Make([]monitor.Status{
		with("a", status("Heater", 900_000, 0)), offline(with("b", status("Heater", 0, 0))),
		with("c", status("Lamp", 7400, 0)), nameless,
		status("Heater", 2000, 0), // its MAC address is not known yet
	}, "", 0).Plugs
	want := []Plug{{"Heater (a)", "900 W"}, {"Lamp", "7.4 W"}, {"Heater", "2.0 W"}, {"192.0.2.1", "1.0 W"}, {"Heater (b)", "not online"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPlugs(t *testing.T) {
	nameless := status("", 50_000, 0)
	nameless.Addr = "192.0.2.1"
	got := Make([]monitor.Status{status("Lamp", 7400, 0), offline(status("Heater", 900_000, 0)), nameless, status("Kettle", 2_000_000, 0)}, "", 0).Plugs
	want := []Plug{{"Kettle", "2000 W"}, {"192.0.2.1", "50.0 W"}, {"Lamp", "7.4 W"}, {"Heater", "not online"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	var many []monitor.Status
	for i := range 15 {
		many = append(many, status(fmt.Sprint("plug ", i), i*1000, 0))
	}
	if got := Make(many, "", 0).Plugs; len(got) != 10 || got[0].Name != "plug 14" {
		t.Errorf("of 15 plugs: %v", got)
	}
}
