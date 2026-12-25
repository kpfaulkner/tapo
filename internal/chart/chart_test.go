package chart

import (
	"fmt"
	"image/color"
	"reflect"
	"slices"
	"testing"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/theme"
	"github.com/kpfaulkner/guie/ui"
)

func values(numbers ...float64) []Value {
	out := make([]Value, len(numbers))
	for i, v := range numbers {
		out[i] = Value{Text: fmt.Sprintf("%.0f W", v), Value: v, OK: v >= 0}
	}
	return out
}

// show shows a series for each list of values, named A, B and so on.
func show(c *Chart, lists ...[]Value) *guitest.Harness {
	h := guitest.New(600, 300)
	h.SetContent(c.Widget())
	slots := make([]Slot, len(lists[0]))
	for i := range slots {
		slots[i].Name = fmt.Sprintf("slot %d", i)
	}
	var series []Series
	for i, l := range lists {
		s := Series{Name: string(rune('A' + i)), Values: l}
		if len(lists) > 1 {
			s.Colour = colours[i]
		}
		series = append(series, s)
	}
	total := values(make([]float64, len(slots))...)
	for i := range total {
		total[i].Text = "the total"
	}
	c.Show(slots, series, total, "Nothing here")
	return h
}

var colours = []color.Color{color.RGBA{R: 200, A: 255}, color.RGBA{G: 200, A: 255}, color.RGBA{B: 200, A: 255}}

// countLines returns how many segments the lines of a colour have.
func countLines(rec *guitest.Recording, colour color.Color) int {
	n := 0
	for _, op := range rec.OpsOfKind(guitest.OpDrawPolyline) {
		if op.Colour == colour {
			n += len(op.Points) - 1
		}
	}
	return n
}

func TestGapsBreakTheLine(t *testing.T) {
	rec := show(NewLine(), values(10, 20, -1, 30, 40, 50)).Step()
	if n := countLines(rec, theme.DefaultPalette().Accent); n != 3 { // 10-20, 30-40 and 40-50
		t.Errorf("got %d line segments, want 3", n)
	}
}

// Every shape takes memory to draw, so a line must not be made of many.
func TestLinesAreDrawnWhole(t *testing.T) {
	rec := show(NewLine(), values(10, 50, 20, 40, -1, 30, -1, 10, 20)).Step()
	lines := rec.OpsOfKind(guitest.OpDrawPolyline)
	var lengths []int
	for _, op := range lines {
		lengths = append(lengths, len(op.Points))
	}
	if !slices.Equal(lengths, []int{4, 1, 2}) {
		t.Fatalf("got lines of %v points, want 4, 1 and 2", lengths)
	}
	if lines[0].Width != 2 || lines[1].Width != 4 {
		t.Errorf("got widths %v and %v, want 2 for a line and 4 for a value alone", lines[0].Width, lines[1].Width)
	}
	if n := rec.Count(guitest.OpFillCircle); n != 0 {
		t.Errorf("got %d circles, want none", n)
	}
}

func TestBarsSkipMissingAndZero(t *testing.T) {
	rec := show(NewBars(), values(10, 0, -1, 30)).Step()
	if n := rec.Count(guitest.OpFillRoundRect); n != 2 {
		t.Errorf("got %d bars, want 2", n)
	}
}

func TestLinesOverlap(t *testing.T) {
	c := NewLine()
	h := show(c, values(10, 20, 30), values(300, -1, 100))
	rec := h.Step()
	if a, b := countLines(rec, colours[0]), countLines(rec, colours[1]); a != 2 || b != 0 {
		t.Errorf("got %d and %d segments, want 2 and 0", a, b)
	}
	if !rec.HasText("300") || rec.HasText("400") { // the axis fits the highest, not the sum
		t.Errorf("texts %q", rec.Texts())
	}
	c.Highlight("B")
	if n := countLines(h.Step(), colours[0]); n != 0 {
		t.Errorf("A is not faded: %d segments", n)
	}
	c.Highlight("")
	if n := countLines(h.Step(), colours[0]); n != 2 {
		t.Errorf("A is still faded: %d segments", n)
	}
}

func TestBarsStack(t *testing.T) {
	rec := show(NewBars(), values(100, 100), values(-1, 0), values(200, 300)).Step()
	if !rec.HasText("400") { // the axis fits the sum
		t.Errorf("texts %q", rec.Texts())
	}
	// The top part is above the bottom one, with a gap.
	bottom, top := rec.FillsOfColour(colours[0]), rec.FillsOfColour(colours[2])
	if len(bottom) != 2 || len(top) != 4 || len(rec.FillsOfColour(colours[1])) != 0 { // a rounded part takes two
		t.Fatalf("got %d bottom and %d top fills", len(bottom), len(top))
	}
	end := 0.0
	for _, r := range top[:2] {
		end = max(end, r.Y+r.H)
	}
	if gap := bottom[0].Y - end; gap < 1.9 || gap > 2.1 {
		t.Errorf("gap of %v, want 2", gap)
	}
}

func TestHoverListsHighestFirst(t *testing.T) {
	h := show(NewLine(), values(10, 10), values(-1, 10), values(30, 10))
	h.MoveMouse(150, 150)
	rec := h.Step()
	var got []string
	for _, s := range rec.Texts() {
		switch s {
		case "A", "B", "C", "10 W", "30 W", "No readings", "Total", "the total", "slot 0":
			got = append(got, s)
		}
	}
	want := []string{"slot 0", "C", "30 W", "A", "10 W", "B", "No readings", "Total", "the total"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLegend(t *testing.T) {
	h := guitest.New(200, 300)
	var clicked, pointed []string
	l := NewLegend(h.App, func(k string) { clicked = append(clicked, k) }, func(n string) { pointed = append(pointed, n) })
	box := ui.NewContainer()
	box.SetLayout(ui.VBox(0))
	box.Add(l)
	h.SetContent(box)
	l.SetItems([]Item{{Key: "1", Name: "Living room", Colour: colours[0]}, {Key: "2", Name: "Garage", Colour: colours[1], Hidden: true},
		{Key: "3", Name: "Office", Colour: colours[2]}})
	h.Step()
	if h.Step(); l.lines < 2 || l.Bounds().H < l.MinSize().H {
		t.Errorf("%d lines in a height of %v, want it to wrap", l.lines, l.Bounds().H)
	}
	places, _ := l.places()
	for _, p := range places {
		h.Click(p.Center().X, p.Center().Y)
	}
	h.MoveMouse(100, 290).Step()
	if !slices.Equal(clicked, []string{"1", "2", "3"}) {
		t.Errorf("clicked %q", clicked)
	}
	if want := []string{"Living room", "", "Office", ""}; !slices.Equal(pointed, want) {
		t.Errorf("pointed at %q, want %q", pointed, want)
	}
	l.SetVisible(false)
	if h.Step(); l.Bounds().H != 0 {
		t.Errorf("takes up %v while hidden", l.Bounds().H)
	}
}

func TestHoverShowsValue(t *testing.T) {
	c := NewLine()
	h := show(c, values(10, -1))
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
	for _, v := range [][]Value{nil, values(-1, -1)} {
		if rec := show(NewBars(), v).Step(); !rec.HasText("Nothing here") {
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

func TestCompared(t *testing.T) {
	for _, c := range []*Chart{NewBars(), NewLine()} {
		h := show(c, values(10, 20, -1))
		grey := color.RGBA{R: 9, G: 9, B: 9, A: 255}
		slots := []Slot{{Name: "now 0"}, {Name: "now 1"}, {Name: "now 2"}}
		c.ShowCompared(slots, Series{Name: "now", Values: values(10, 20, -1), Colour: colours[0]},
			Comparison{Series: Series{Name: "before", Values: values(20, 10, 5), Colour: grey},
				Slots: []string{"then 0", "then 1", "then 2"}, Changes: []string{"less", "more", ""}}, "")
		rec := h.Step()
		if !rec.HasText("20") || rec.HasText("30") {
			t.Errorf("the axis is not for the highest value: %q", rec.Texts())
		}
		if n := rec.Count(guitest.OpFillRoundRect); c.bars && n != 5 {
			t.Errorf("%d bars, want 5", n)
		}
		b := c.Widget().Bounds()
		h.MoveMouse(b.Center().X, b.Center().Y)
		rec = h.Step()
		for _, text := range []string{"now 1", "20 W", "then 1", "10 W", "Change", "more"} {
			if !rec.HasText(text) {
				t.Errorf("no %q in %q", text, rec.Texts())
			}
		}
		h.MoveMouse(b.Max().X-5, b.Center().Y)
		if rec = h.Step(); rec.HasText("Change") || !rec.HasText("No readings") {
			t.Errorf("without readings: %q", rec.Texts())
		}
	}
}

func TestDashes(t *testing.T) {
	// 22 long, around a corner: a dash of 5, a space of 6, twice.
	got := dashes([]geom.Point{{X: 0, Y: 0}, {X: 13, Y: 0}, {X: 13, Y: 9}})
	want := [][]geom.Point{{{X: 0, Y: 0}, {X: 5, Y: 0}}, {{X: 11, Y: 0}, {X: 13, Y: 0}, {X: 13, Y: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPartOfLineIsDashed(t *testing.T) {
	c := NewLine()
	v := values(1, 1, 1, 1, 1, 1)
	v[2].Dashed, v[3].Dashed = true, true
	h := show(c, v)
	var whole, dashed int
	var length float64
	for _, op := range h.Step().OpsOfKind(guitest.OpDrawPolyline) {
		if l := op.Points[len(op.Points)-1].X - op.Points[0].X; l > 10 {
			whole++
			length = l
		} else {
			dashed++
		}
	}
	// From the 1st to the 2nd and the 5th to the 6th value. The 3 steps between are dashed.
	if want := int(3 * length / 11); whole != 2 || dashed < want || dashed > want+1 {
		t.Errorf("%d whole lines and %d dashes, want 2 and %d", whole, dashed, want)
	}
}
