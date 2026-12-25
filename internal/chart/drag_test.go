package chart

import (
	"fmt"
	"testing"

	"github.com/kpfaulkner/guie/render"
)

func TestDrag(t *testing.T) {
	c := NewBars()
	var got []string
	c.OnDrag(func(first, last int) string { return fmt.Sprintf("%d to %d", first, last) },
		func(first, last int, ok bool) { got = append(got, fmt.Sprint(first, last, ok)) })
	h := show(c, values(10, 20, 30, 40))
	h.Step()
	x := func(slot float64) float64 { return c.area.X + slot*c.area.slotWidth }
	y := c.area.Y + c.area.H/2
	drag := func(from, to float64, button render.MouseButton) {
		h.MoveMouse(from, y).PressMouse(button).Step()
		h.MoveMouse(to, y).Step()
		h.ReleaseMouse(button).Step()
	}
	for _, tt := range []struct {
		name     string
		from, to float64
		want     string
	}{
		{"right", x(1.2), x(2.8), "1 2 true"},
		{"left", x(2.8), x(1.2), "1 2 true"},
		{"within one", x(1.2), x(1.8), "1 1 true"},
		{"past the edge", x(2.5), x(9), "2 3 true"},
		{"past the other edge", x(1.5), -50, "0 1 true"},
		{"a click", x(1.5), x(1.5) + 2, "0 0 false"},
	} {
		got = nil
		drag(tt.from, tt.to, render.MouseLeft)
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
	got = nil
	drag(x(1), x(3), render.MouseRight)
	drag(c.area.X-10, x(3), render.MouseLeft) // starts beside the bars
	if got != nil {
		t.Errorf("got %q, want nothing", got)
	}

	h.MoveMouse(x(0.5), y).PressMouse(render.MouseLeft).Step()
	if rec := h.MoveMouse(x(2.5), y).Step(); !c.Dragging() || !rec.HasText("0 to 2") || rec.HasText("slot 2") {
		t.Errorf("dragging %t, texts %q", c.Dragging(), rec.Texts())
	}
	if h.ReleaseMouse(render.MouseLeft).Step(); c.Dragging() {
		t.Error("still dragging")
	}
}
