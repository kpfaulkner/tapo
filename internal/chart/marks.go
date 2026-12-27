package chart

import (
	"image/color"
	"math"
	"strings"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/render"
	"github.com/kpfaulkner/guie/ui"
)

const (
	markRadius    = 6
	markReach     = 9   // how near the mouse has to be
	markTextWidth = 320 // after which a text goes on in the next line
)

// Mark is a dot on a line with a text, which is shown when hovering.
type Mark struct {
	Series int // index of the line it is on, or -1 for one at the top of the chart
	Slot   int
	Text   string
}

// SetMarks replaces the marks. Showing other data removes them. Only line charts
// draw them.
func (c *Chart) SetMarks(marks []Mark) {
	c.marks = marks
	c.canvas.Invalidate()
}

// OnClick calls fn for clicks, but not for drags. It gets the series and slot of the
// mark at the mouse or, if there is none, the slot there and the series whose
// value is nearest. at is where the mouse is. It needs OnDrag too.
func (c *Chart) OnClick(fn func(series, slot int, at geom.Point)) { c.clicked = fn }

// target returns what a click at pos is about.
func (c *Chart) target(p plot, pos geom.Point) (series, slot int) {
	nearest := float64(markReach)
	found := false
	for _, m := range c.marks {
		at := c.markAt(p, m)
		if d := math.Hypot(at.X-pos.X, at.Y-pos.Y); d <= nearest {
			nearest, found = d, true
			series, slot = m.Series, m.Slot
		}
	}
	if found {
		return series, slot
	}
	slot = p.slot(pos.X, len(c.slots))
	nearest = math.Inf(1)
	for i, s := range c.series {
		if v := s.Values[slot]; v.OK {
			if d := math.Abs(p.y(v.Value) - pos.Y); d < nearest {
				nearest, series = d, i
			}
		}
	}
	return series, slot
}

// markAt returns where a mark is drawn. Without a value there, that is at the
// bottom.
func (c *Chart) markAt(p plot, m Mark) geom.Point {
	at := geom.Point{X: p.x(m.Slot), Y: p.Y}
	if m.Series >= 0 {
		at.Y = p.Y + p.H
		if v := c.series[m.Series].Values[m.Slot]; v.OK {
			at.Y = p.y(v.Value)
		}
	}
	return at
}

func (c *Chart) markColour(m Mark) color.Color {
	if m.Series < 0 {
		return c.canvas.ColourOf(ui.RoleTextMuted)
	}
	return c.colour(c.series[m.Series])
}

func (c *Chart) drawMarks(cv render.Canvas, p plot) {
	for _, m := range c.marks {
		at := c.markAt(p, m)
		cv.FillCircle(at, markRadius+2, c.canvas.ColourOf(ui.RoleBackground))
		cv.FillCircle(at, markRadius, c.canvas.ColourOf(ui.RoleText))
		cv.FillCircle(at, markRadius-2, c.markColour(m))
	}
}

// markRows returns the texts of the marks in a slot, for the box shown when
// hovering.
func (c *Chart) markRows(cv render.Canvas, slot int) []row {
	var out []row
	width := func(s string) float64 { return cv.MeasureText(s, c.font).W }
	for _, m := range c.marks {
		if m.Slot != slot {
			continue
		}
		for i, l := range Wrap(m.Text, markTextWidth, width) {
			r := row{name: l, note: true}
			if i == 0 {
				r.mark = c.markColour(m)
			}
			out = append(out, r)
		}
	}
	return out
}

// Wrap divides text into lines that are at most max wide, between words if
// possible.
func Wrap(text string, max float64, width func(string) float64) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" {
			if width(line+" "+word) <= max {
				line += " " + word
				continue
			}
			out, line = append(out, line), ""
		}
		for _, r := range word {
			if line != "" && width(line+string(r)) > max {
				out, line = append(out, line), ""
			}
			line += string(r)
		}
	}
	return append(out, line)
}
