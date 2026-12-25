// Package export writes readings and costs to CSV files for a spreadsheet.
package export

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

// Source is where the readings come from. *store.Store is one.
type Source interface {
	graph.Source
	Minutes(ctx context.Context, mac string, from, to time.Time) ([]store.Minute, error)
}

// Kind is what to export.
type Kind int

// The kinds.
const (
	Daily Kind = iota
	Hourly
	Readings
)

// KindNames returns the name of each kind, indexed by Kind.
func KindNames() []string {
	return []string{"Daily use and costs", "Hourly use and costs", "All readings"}
}

// PeriodNames returns the name of each period that can be exported.
func PeriodNames() []string { return append(graph.PeriodNames(), "Everything") }

// MaxRows is how many rows Excel can open, including the one with the headings.
const MaxRows = 1_048_576

const timeLayout = "2006-01-02 15:04"

// ToFile writes a file, replacing one that is there once it is complete. period
// is the index of one of the PeriodNames. It returns the number of rows, not
// counting the headings.
func ToFile(ctx context.Context, path string, src Source, kind Kind, period int, now time.Time) (rows int, err error) {
	temp := path + ".tmp"
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	b := bufio.NewWriter(f)
	rows, err = write(ctx, b, src, kind, period, now)
	err = errors.Join(err, b.Flush(), f.Close())
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		return 0, errors.Join(err, os.Remove(temp))
	}
	return rows, nil
}

func write(ctx context.Context, w io.Writer, src Source, kind Kind, period int, now time.Time) (rows int, err error) {
	var from, to time.Time
	if period < len(graph.PeriodNames()) {
		from, to = graph.Period(period).Span(now)
	} else {
		first, err := src.First(ctx)
		if err != nil {
			return 0, err
		}
		if first.IsZero() {
			first = now
		}
		y, m, d := first.In(now.Location()).Date()
		from, to = time.Date(y, m, d, 0, 0, 0, 0, now.Location()), now
	}

	// This makes Excel read names with accents correctly.
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return 0, err
	}
	c := csv.NewWriter(w)
	c.UseCRLF = true
	if kind == Readings {
		rows, err = writeReadings(ctx, c, src, from, to)
	} else {
		rows, err = writeUse(ctx, c, src, kind == Hourly, from, to)
	}
	c.Flush()
	return rows, errors.Join(err, c.Error())
}

func writeUse(ctx context.Context, c *csv.Writer, src Source, hourly bool, from, to time.Time) (rows int, err error) {
	heading, layout := "Date", time.DateOnly
	if hourly {
		heading, layout = "Start", timeLayout
	}
	if err := c.Write([]string{heading, "Plug", "MAC address", "Energy (kWh)", "Cost ($)",
		"Of which from plug's history (kWh)", "Of which estimated (kWh)"}); err != nil {
		return 0, err
	}
	uses, err := graph.LoadUse(ctx, src, hourly, from, to)
	if err != nil {
		return 0, err
	}
	for _, u := range uses {
		for i, e := range u.Energy {
			if !e.OK {
				continue
			}
			cost := ""
			if u.Cost[i].OK {
				cost = number(u.Cost[i].Value)
			}
			if err := c.Write([]string{e.Start.Format(layout), text(u.Device.Name), text(u.Device.MAC), number(e.Value), cost,
				number(u.CaughtUp[i].Value), number(u.Estimated[i].Value)}); err != nil {
				return 0, err
			}
			rows++
		}
	}
	return rows, nil
}

// chunk is how much is read into memory at a time.
const chunk = 30 * 24 * time.Hour

func writeReadings(ctx context.Context, c *csv.Writer, src Source, from, to time.Time) (rows int, err error) {
	if err := c.Write([]string{"Start", "Start (UTC)", "Plug", "MAC address", "Average power (W)", "Highest power (W)",
		"Voltage (V)", "Current (A)", "Plug's count today (kWh)", "Plug's count this month (kWh)"}); err != nil {
		return 0, err
	}
	devices, err := src.Devices(ctx)
	if err != nil {
		return 0, err
	}
	for _, d := range devices {
		for start := from; start.Before(to); start = start.Add(chunk) {
			end := start.Add(chunk)
			if to.Before(end) {
				end = to
			}
			minutes, err := src.Minutes(ctx, d.MAC, start, end)
			if err != nil {
				return 0, err
			}
			for _, m := range minutes {
				if err := c.Write([]string{m.Start.In(from.Location()).Format(timeLayout), m.Start.UTC().Format(timeLayout),
					text(d.Name), text(d.MAC), thousandth(&m.PowerAvgMilliwatts), thousandth(&m.PowerMaxMilliwatts),
					thousandth(m.VoltageAvgMillivolts), thousandth(m.CurrentAvgMilliamps),
					thousandth(m.TodayWh), thousandth(m.MonthWh)}); err != nil {
					return 0, err
				}
				rows++
			}
		}
	}
	return rows, nil
}

// number has enough decimals that rounding doesn't show in a total.
func number(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// thousandth turns milliwatts into watts and so on. It is empty if v is nil.
func thousandth(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(float64(*v)/1000, 'f', -1, 64)
}

// text keeps a spreadsheet from running a name as a formula.
func text(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
