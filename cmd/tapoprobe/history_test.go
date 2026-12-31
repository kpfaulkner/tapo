package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
)

type fakePlug struct{ asked []string }

func (*fakePlug) Info(context.Context) (plug.Info, error) {
	return plug.Info{Name: "Fridge", Model: "P110M", Firmware: "1.4.1"}, nil
}

func (*fakePlug) Protocol() string { return "KLAP" }

func (*fakePlug) Read(context.Context) (plug.Reading, error) {
	return plug.Reading{Usage: &plug.Usage{TodayWh: 30, MonthWh: 900}}, nil
}

func (f *fakePlug) History(_ context.Context, last time.Time, days int) (plug.History, error) {
	f.asked = append(f.asked, last.AddDate(0, 0, 1-days).Format("2 Jan")+" to "+last.Format("2 Jan"))
	return plug.History{Clock: last, Days: []plug.HistoryDay{{Date: last, Wh: []int{10, 20}}}}, nil
}

// PowerHistory gives 60 W, and nothing for the first of each request.
func (f *fakePlug) PowerHistory(_ context.Context, from, to time.Time) ([]plug.PowerPoint, error) {
	f.asked = append(f.asked, from.Format("2 15:04")+" to "+to.Format("2 15:04"))
	if to.Sub(from) > plug.MaxPowerHistory {
		return nil, errors.New("too long")
	}
	var out []plug.PowerPoint
	for t := from; t.Before(to.Truncate(plug.PowerStep)); t = t.Add(plug.PowerStep) {
		out = append(out, plug.PowerPoint{At: t, Watts: 60, OK: t != from})
	}
	return out, nil
}

func TestAbout(t *testing.T) {
	got, err := about(context.Background(), &fakePlug{}, "10.0.0.9")
	if err != nil || !strings.Contains(got, `10.0.0.9  "Fridge" P110M`) || !strings.Contains(got, "30 Wh today") {
		t.Errorf("got %q, error %v", got, err)
	}
}

func TestReadPower(t *testing.T) {
	f := &fakePlug{}
	got, err := readPower(context.Background(), f, 24, time.Date(2026, 12, 26, 8, 12, 0, 0, time.FixedZone("ACST", 9*3600+1800)))
	if err != nil {
		t.Fatal(err)
	}
	if asked := strings.Join(f.asked, ", "); asked != "25 21:00 to 26 08:12, 25 09:00 to 25 21:00" {
		t.Errorf("asked for %s", asked)
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 25 || strings.Join(strings.Fields(lines[24]), " ") != "Sat 26 08h 60 60 60.0" ||
		!strings.HasPrefix(strings.Join(strings.Fields(lines[13]), " "), "Fri 25 21h ? 60 60") {
		t.Errorf("got %d lines:\n%s", len(lines), got)
	}
}

func TestReadHistory(t *testing.T) {
	f := &fakePlug{}
	got, err := readHistory(context.Background(), f, 10, time.Date(2026, 12, 26, 1, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if asked := strings.Join(f.asked, ", "); asked != "19 Dec to 26 Dec, 17 Dec to 18 Dec" {
		t.Errorf("asked for %s", asked)
	}
	for _, want := range []string{"Wh      Sat 26\n", "01:00       20\n", "02:00        -\n", "Total       30\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}
