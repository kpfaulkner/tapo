package chart

import (
	"fmt"
	"testing"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/theme"
)

func format(v float64) string { return fmt.Sprintf("%.0f W", v) }

func slots(values ...float64) []Slot {
	out := make([]Slot, len(values))
	for i, v := range values {
		out[i] = Slot{Name: fmt.Sprintf("slot %d", i), Value: v, OK: v >= 0}
	}
	return out
}

func show(c *Chart, s []Slot) *guitest.Harness {
	h := guitest.New(600, 300)
	h.SetContent(c.Widget())
	c.SetSlots(s)
	return h
}

func TestGapsBreakTheLine(t *testing.T) {
	rec := show(NewLine("Power", format), slots(10, 20, -1, 30, 40, 50)).Step()
	n := 0
	for _, op := range rec.OpsOfKind(guitest.OpDrawLine) {
		if op.Colour == theme.DefaultPalette().Accent {
			n++
		}
	}
	if n != 3 { // 10-20, 30-40 and 40-50
		t.Errorf("got %d line segments, want 3", n)
	}
}

func TestBarsSkipMissingAndZero(t *testing.T) {
	rec := show(NewBars("Energy", format), slots(10, 0, -1, 30)).Step()
	if n := rec.Count(guitest.OpFillRoundRect); n != 2 {
		t.Errorf("got %d bars, want 2", n)
	}
}

func TestHoverShowsValue(t *testing.T) {
	c := NewLine("Power", format)
	h := show(c, slots(10, -1))
	if rec := h.Step(); rec.HasText("10 W") {
		t.Error("value shown without hovering")
	}
	h.MoveMouse(150, 150)
	if rec := h.Step(); !rec.HasText("10 W") || !rec.HasText("slot 0") {
		t.Errorf("texts %q", rec.Texts())
	}
	h.MoveMouse(500, 150)
	if rec := h.Step(); !rec.HasText("No readings") || !rec.HasText("slot 1") {
		t.Errorf("texts %q", rec.Texts())
	}
}

func TestEmpty(t *testing.T) {
	for _, s := range [][]Slot{nil, slots(-1, -1)} {
		if rec := show(NewBars("Energy", format), s).Step(); !rec.HasText("No readings in this period") {
			t.Errorf("texts %q", rec.Texts())
		}
	}
}

func TestScale(t *testing.T) {
	for _, tt := range []struct {
		highest float64
		count   int
		top     string
	}{{0, 1, "1"}, {0.003, 3, "0.003"}, {0.33, 4, "0.4"}, {4, 4, "4"}, {287, 3, "300"}, {2300, 3, "3000"}} {
		step, count := scale(tt.highest)
		if got := tickText(float64(count)*step, step); count != tt.count || got != tt.top {
			t.Errorf("%v: got %d steps to %s, want %d to %s", tt.highest, count, got, tt.count, tt.top)
		}
	}
}
