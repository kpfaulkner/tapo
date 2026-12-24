package ui

import (
	"errors"
	"testing"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
)

func status(addr, name string, milliwatts, todayWh int) monitor.Status {
	return monitor.Status{
		Addr: addr,
		Info: plug.Info{Name: name, On: true},
		Reading: plug.Reading{
			Usage: &plug.Usage{PowerMilliwatts: milliwatts, TodayWh: todayWh, MonthWh: 9000},
			Meter: &plug.Meter{PowerMilliwatts: milliwatts, VoltageMillivolts: 240100, CurrentMilliamps: 420},
		},
	}
}

func wantTexts(t *testing.T, h *guitest.Harness, texts ...string) {
	t.Helper()
	rec := h.Step()
	for _, s := range texts {
		if !rec.HasText(s) {
			t.Errorf("%q not drawn; texts = %q", s, rec.Texts())
		}
	}
}

func TestShowsReadingsAndTotals(t *testing.T) {
	h := guitest.New(1200, 400)
	v := NewView([]string{"a", "b"}, "Simulated")
	h.SetContent(v.Widget())
	wantTexts(t, h, "Simulated", "Connecting", "0.0 W", "0 of 2 plugs online")

	v.Update(status("a", "Lamp", 7400, 120))
	v.Update(status("b", "Fridge", 100000, 500))
	wantTexts(t, h, "Lamp", "7.4 W", "240.1 V", "0.42 A", "0.12 kWh", "9.00 kWh", "On",
		"107.4 W", "Today: 0.62 kWh", "2 of 2 plugs online")

	v.SetNote("Not recording")
	wantTexts(t, h, "Not recording")
}

func TestUnreachablePlug(t *testing.T) {
	v := NewView([]string{"a", "b"}, "")
	v.Update(status("a", "Lamp", 7400, 120))
	failed := status("b", "Fridge", 100000, 500)
	failed.Err = errors.New("timeout")
	v.Update(failed)

	row := v.table.Row(1)
	if row[2] != noValue || row[3] != noValue || row[5] != "0.50 kWh" || row[7] != "Unreachable" {
		t.Errorf("unexpected row %q", row)
	}
	if v.power.Text() != "7.4 W" || v.energy.Text() != "Today: 0.62 kWh" || v.online.Text() != "1 of 2 plugs online" {
		t.Errorf("unexpected totals: %q %q %q", v.power.Text(), v.energy.Text(), v.online.Text())
	}

	failed.Err = plug.ErrAuthRejected
	v.Update(failed)
	if got := v.table.Row(1)[7]; got != "Login rejected" {
		t.Errorf("status %q", got)
	}
}

func TestUpdateFindsRowAfterSorting(t *testing.T) {
	v := NewView([]string{"a", "b"}, "")
	v.Update(status("a", "Lamp", 100000, 0))
	v.Update(status("b", "Fridge", 20000, 0))
	v.table.SortBy(2, true) // by power, as numbers: 20 before 100
	if got := v.table.Row(0)[0]; got != "Fridge" {
		t.Fatalf("first row is %q, want Fridge", got)
	}
	v.Update(status("a", "Lamp", 55000, 0))
	if a, b := v.table.Row(1), v.table.Row(0); a[2] != "55.0 W" || b[2] != "20.0 W" {
		t.Errorf("wrong row updated: %q, %q", a, b)
	}
}
