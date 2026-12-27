package chart

import (
	"fmt"
	"slices"
	"testing"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/render"
)

func TestMarksAndClicks(t *testing.T) {
	c := NewLine()
	var got []string
	c.OnDrag(func(int, int) string { return "" }, func(int, int, bool) {})
	c.OnClick(func(series, slot int, _ geom.Point) { got = append(got, fmt.Sprint(series, slot)) })
	h := show(c, values(10, 10, -1, 10), values(100, 100, -1, 100))
	c.SetMarks([]Mark{{Series: 0, Slot: 1, Text: "kettle on"}, {Series: -1, Slot: 3, Text: "power cut"}})
	rec := h.Step()
	if rec.HasText("kettle on") {
		t.Error("a note shows without pointing at it")
	}
	p := c.area
	for _, tt := range []struct {
		name string
		x, y float64
		want string
	}{
		{"near the lower line", p.x(0), p.y(30), "0 0"},
		{"near the upper line", p.x(0), p.y(80), "1 0"},
		{"beside a mark", p.x(1) + 6, p.y(10) - 4, "0 1"},
		{"mark for the whole graph", p.x(3) - 5, p.Y + 4, "-1 3"},
		{"no values", p.x(2), p.y(80), "0 2"},
		{"on the axis", p.X - 10, p.y(10), ""},
	} {
		got = nil
		h.Click(tt.x, tt.y)
		if want := tt.want; want == "" && got != nil || want != "" && !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %q, want %q", tt.name, got, want)
		}
	}
	got = nil
	h.Drag(p.x(0), p.y(50), p.x(3), p.y(50))
	h.MoveMouse(p.x(0), p.y(50)).PressMouse(render.MouseRight).Step()
	h.ReleaseMouse(render.MouseRight).Step()
	if got != nil {
		t.Errorf("a drag or the other button counts as a click: %q", got)
	}

	if rec := h.MoveMouse(p.x(1), p.y(50)).Step(); !rec.HasText("kettle on") || rec.HasText("power cut") {
		t.Errorf("texts %q", rec.Texts())
	}
	c.Show(c.slots, c.series[:1], nil, "")
	if rec := h.Step(); rec.HasText("kettle on") {
		t.Error("other data keeps the marks")
	}
	c.SetMarks([]Mark{{Series: 0, Slot: 1, Text: "alone"}})
	if !h.Step().HasText("alone") {
		t.Error("not shown for a single line")
	}
}

func TestWrap(t *testing.T) {
	width := func(s string) float64 { return float64(len(s)) }
	for text, want := range map[string][]string{
		"":                     {""},
		"one two":              {"one two"},
		"one two three":        {"one two", "three"},
		"a abcdefghijklm b":    {"a", "abcdefgh", "ijklm b"},
		"abcdefgh  ijklmnop q": {"abcdefgh", "ijklmnop", "q"},
	} {
		if got := Wrap(text, 8, width); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
