package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
)

// source is a plug. *plug.Client is one.
type source interface {
	Info(ctx context.Context) (plug.Info, error)
	Read(ctx context.Context) (plug.Reading, error)
	History(ctx context.Context, last time.Time, days int) (plug.History, error)
	Protocol() string
	PowerHistory(ctx context.Context, from, to time.Time) ([]plug.PowerPoint, error)
}

// remembered prints something that a plug remembers. read returns that, also if it
// fails halfway.
func (p probe) remembered(ctx context.Context, host string, account plug.Credentials,
	read func(ctx context.Context, c source, now time.Time) (string, error)) error {
	c := p.connect(host, account)
	out, err := about(ctx, c, host)
	if err == nil {
		var more string
		more, err = read(ctx, c, time.Now())
		out += more
	}
	if err != nil {
		out += fmt.Sprintf("%-15s  ERROR %s\n", host, strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	fmt.Fprint(p.out, out) // at once, as other plugs print too
	return err
}

// about returns which plug it is, and its own totals.
func about(ctx context.Context, c source, host string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	info, err := c.Info(ctx)
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("\n%s  %q %s, firmware %s\n", host, info.Name, info.Model, info.Firmware)
	r, err := c.Read(ctx)
	if err != nil {
		return out, err
	}
	if r.Usage != nil {
		out += fmt.Sprintf("The plug's own totals: %d Wh today, %d Wh this month\n", r.Usage.TodayWh, r.Usage.MonthWh)
	}
	return out, nil
}

// readHistory returns the use in each hour of a number of days until today.
func readHistory(ctx context.Context, c source, days int, now time.Time) (string, error) {
	var b strings.Builder
	for done := 0; done < days; done += plug.MaxHistoryDays {
		n := min(days-done, plug.MaxHistoryDays)
		part, cancel := context.WithTimeout(ctx, readTimeout)
		h, err := c.History(part, now.AddDate(0, 0, -done), n)
		cancel()
		if err != nil {
			return b.String(), err
		}
		if done == 0 {
			fmt.Fprintf(&b, "The plug's clock: %s, this computer's: %s\n",
				h.Clock.Format(time.DateTime), now.Format(time.DateTime))
		}
		b.WriteString(historyTable(h.Days))
	}
	return b.String(), nil
}

// historyTable has a row for each hour and a column for each day, in Wh.
func historyTable(days []plug.HistoryDay) string {
	if len(days) == 0 {
		return "\nThe plug gave no hours.\n"
	}
	var b strings.Builder
	row := func(name string, cell func(plug.HistoryDay) string) {
		fmt.Fprintf(&b, "%-6s", name)
		for _, d := range days {
			fmt.Fprintf(&b, "%8s", cell(d))
		}
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	row("Wh", func(d plug.HistoryDay) string { return d.Date.Format("Mon 2") })
	for hour := range 24 {
		row(fmt.Sprintf("%02d:00", hour), func(d plug.HistoryDay) string {
			if hour >= len(d.Wh) {
				return "-"
			}
			return fmt.Sprint(d.Wh[hour])
		})
	}
	row("Total", func(d plug.HistoryDay) string {
		sum := 0
		for _, wh := range d.Wh {
			sum += wh
		}
		return fmt.Sprint(sum)
	})
	return b.String()
}

// readPower returns the power every 5 minutes in a number of hours until now.
func readPower(ctx context.Context, c source, hours int, now time.Time) (string, error) {
	var points []plug.PowerPoint
	var err error
	first := now.Truncate(time.Minute).Add(-time.Duration(now.Minute())*time.Minute - time.Duration(hours-1)*time.Hour)
	// Newest first, as it is not known how far back a plug goes.
	for to := now; err == nil && to.After(first); {
		from := to.Truncate(time.Minute).Add(-time.Duration(to.Minute())*time.Minute - 11*time.Hour)
		if to.Minute() == 0 {
			from = to.Add(-plug.MaxPowerHistory)
		}
		if from.Before(first) {
			from = first
		}
		part, cancel := context.WithTimeout(ctx, readTimeout)
		var more []plug.PowerPoint
		more, err = c.PowerHistory(part, from, to)
		cancel()
		points = append(more, points...)
		to = from
	}
	return powerTable(points), err
}

// powerTable has a row for each hour, with a column for each step and the average.
func powerTable(points []plug.PowerPoint) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n%-13s", "Watts")
	for m := range 12 {
		fmt.Fprintf(&b, "%6s", fmt.Sprintf(":%02d", 5*m))
	}
	fmt.Fprintf(&b, "%9s\n", "Average")
	byHour := map[string]*[12]string{}
	sums, counts := map[string]int{}, map[string]int{}
	var order []string
	for _, p := range points {
		hour := p.At.Format("Mon 2 15h")
		if byHour[hour] == nil {
			byHour[hour] = &[12]string{}
			order = append(order, hour)
		}
		text := "?"
		if p.OK {
			text = fmt.Sprint(p.Watts)
			sums[hour] += p.Watts
			counts[hour]++
		}
		byHour[hour][p.At.Minute()/5] = text
	}
	for _, hour := range order {
		fmt.Fprintf(&b, "%-13s", hour)
		for _, text := range byHour[hour] {
			fmt.Fprintf(&b, "%6s", text)
		}
		average := "?"
		if counts[hour] > 0 {
			average = fmt.Sprintf("%.1f", float64(sums[hour])/float64(counts[hour]))
		}
		fmt.Fprintf(&b, "%9s\n", average)
	}
	return b.String()
}
