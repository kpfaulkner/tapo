// Package traymenu says what the icon beside the clock shows, from what the
// recorder knows. It has nothing that depends on the system.
package traymenu

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/kpfaulkner/tapo/internal/appicon"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/store"
)

const maxPlugs = 10

// Menu is what to show.
type Menu struct {
	Tip   string // shown when pointing at the icon
	Mark  appicon.Mark
	Plugs []Plug // highest power first
}

// Plug is a line of the menu.
type Plug struct {
	Name, Power string
}

// Make returns what to show for the latest status of every plug. problem is what
// is wrong, or empty, and unseen the number of alerts that have not been seen.
func Make(plugs []monitor.Status, problem string, unseen int) Menu {
	var m Menu
	var watts float64
	var todayWh, online int
	var counted bool
	for _, s := range plugs {
		if s.Err == nil {
			online++
			watts += s.Reading.PowerWatts()
		}
		// Energy already used still counts when a plug is unreachable.
		if u := s.Reading.Usage; u != nil {
			counted = true
			todayWh += u.TodayWh
		}
	}
	if len(plugs) > 0 && online == 0 {
		if problem == "" {
			problem = "No plug can be reached."
		}
	} else if len(plugs) > 0 {
		m.Tip = formatWatts(watts) + " now"
		if counted {
			m.Tip += fmt.Sprintf(", %.1f kWh today", float64(todayWh)/1000)
		}
		m.Tip += fmt.Sprintf(". %d of %d plugs online.", online, len(plugs))
	}
	if unseen > 0 {
		m.Mark = appicon.Alert
		m.addLine(formatUnseen(unseen))
	}
	if problem != "" {
		if m.Mark == appicon.None {
			m.Mark = appicon.Problem
		}
		m.addLine(problem) // last, as it can be too long to fit
	}

	devices := make([]store.Device, len(plugs))
	for i, s := range plugs {
		devices[i] = store.Device{MAC: s.Info.MAC, Name: s.Info.Name}
	}
	// name tells plugs with the same name apart, once their MAC address is known.
	name := func(s monitor.Status) string {
		if s.Info.Name == "" || s.Info.MAC == "" {
			return cmp.Or(s.Info.Name, s.Addr)
		}
		return store.PlugName(devices, s.Info.MAC)
	}
	sorted := slices.Clone(plugs)
	power := func(s monitor.Status) float64 {
		if s.Err != nil {
			return -1
		}
		return s.Reading.PowerWatts()
	}
	slices.SortStableFunc(sorted, func(a, b monitor.Status) int {
		return cmp.Or(cmp.Compare(power(b), power(a)), cmp.Compare(name(a), name(b)))
	})
	for _, s := range sorted[:min(len(sorted), maxPlugs)] {
		p := Plug{Name: name(s), Power: "not online"}
		if s.Err == nil {
			p.Power = formatWatts(s.Reading.PowerWatts())
		}
		m.Plugs = append(m.Plugs, p)
	}
	return m
}

func (m *Menu) addLine(s string) {
	if m.Tip != "" {
		m.Tip += "\n"
	}
	m.Tip += s
}

// formatWatts leaves out the decimal where it only distracts.
func formatWatts(w float64) string {
	if w >= 99.95 {
		return fmt.Sprintf("%.0f W", w)
	}
	return fmt.Sprintf("%.1f W", w)
}

func formatUnseen(n int) string {
	if n == 1 {
		return "1 new alert."
	}
	return fmt.Sprintf("%d new alerts.", n)
}
