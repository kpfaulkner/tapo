// Package chart draws line and bar charts on a guie canvas.
package chart

import (
	"cmp"
	"image/color"
	"math"
	"slices"
	"strconv"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/render"
	"github.com/kpfaulkner/guie/ui"
)

const (
	lineWidth   = 2
	maxBarWidth = 24
	barRadius   = 4
	barGap      = 2
	gap         = 8 // between text and what it belongs to
)

// Slot is one position along the horizontal axis.
type Slot struct {
	Tick string // axis label, or empty for none
	Name string // shown when hovering
}

// Value is the value of a series in one slot.
type Value struct {
	Value float64
	Text  string // the value in words, shown when hovering
	OK    bool   // false if there is no data, which leaves a gap
	// Dashed makes the line to and from this value a dashed one.
	Dashed bool
}

// Series is a line, or a part of every bar.
type Series struct {
	Name   string
	Colour color.Color // nil means the theme's accent colour
	Values []Value     // one for each slot
}

// Chart is a chart widget. It must only be used from the UI goroutine.
type Chart struct {
	canvas *ui.CanvasWidget
	bars   bool
	slots  []Slot
	series []Series
	total  []Value
	before *Comparison // the first of the two series, or nil
	empty  string      // shown when there are no values
	strong string      // the name of the series that stands out, if any
	marks  []Mark
	mouse  geom.Point

	area     plot // as last drawn
	drawn    bool // whether there is one
	dragging bool
	dragFrom float64
	dragName func(first, last int) string
	dragDone func(first, last int, ok bool)
	clicked  func(series, slot int, at geom.Point)

	bigFont, font render.FontFace
}

// NewLine returns a line chart. Charts have no title of their own.
func NewLine() *Chart { return newChart(false) }

// NewBars returns a bar chart.
func NewBars() *Chart { return newChart(true) }

func newChart(bars bool) *Chart {
	c := &Chart{bars: bars, bigFont: ui.DefaultFont(14), font: ui.DefaultFont(12)}
	c.canvas = ui.NewCanvasWidget(c.draw, ui.CanvasMinSize(240, 130), ui.CanvasOnEvent(c.event))
	return c
}

// Widget returns the widget to show.
func (c *Chart) Widget() ui.Widget { return c.canvas }

// Show replaces the data. Lines are drawn over each other and bars
// are stacked, the first series at the bottom. total is shown when hovering if
// there are several series, unless it is nil. empty is shown if there are no values.
func (c *Chart) Show(slots []Slot, series []Series, total []Value, empty string) {
	c.slots, c.series, c.total, c.empty = slots, series, total, empty
	c.before, c.marks = nil, nil
	c.canvas.Invalidate()
}

// Highlight makes the series with the given name stand out by fading the others.
// An empty name ends that.
func (c *Chart) Highlight(name string) {
	c.strong = name
	c.canvas.Invalidate()
}

func (c *Chart) colour(s Series) color.Color {
	colour := s.Colour
	if colour == nil {
		colour = c.canvas.ColourOf(ui.RoleAccent)
	}
	if c.strong != "" && c.strong != s.Name {
		return blend(colour, c.canvas.ColourOf(ui.RoleBackground), 0.8)
	}
	return colour
}

// blend returns a colour the given part of the way from a to b.
func blend(a, b color.Color, part float64) color.Color {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	mix := func(x, y uint32) uint8 { return uint8((float64(x)*(1-part) + float64(y)*part) / 257) }
	return color.RGBA{R: mix(r1, r2), G: mix(g1, g2), B: mix(b1, b2), A: 0xff}
}

// highest returns the highest value to fit on the axis. ok is false if there are
// no values.
func (c *Chart) highest() (v float64, ok bool) {
	for i := range c.slots {
		sum := 0.0
		for _, s := range c.series {
			if !s.Values[i].OK {
				continue
			}
			ok = true
			if !c.bars || c.before != nil {
				sum = 0
			}
			sum += s.Values[i].Value
			v = max(v, sum)
		}
	}
	return v, ok
}

// plot is where the data goes, and how it is scaled.
type plot struct {
	geom.Rect
	slotWidth, top float64 // top is the value at the upper edge
}

func (p plot) x(i int) float64     { return p.X + (float64(i)+0.5)*p.slotWidth }
func (p plot) y(v float64) float64 { return p.Y + p.H*(1-v/p.top) }

// slot returns the slot at x, or the nearest one.
func (p plot) slot(x float64, slots int) int {
	return max(0, min(int((x-p.X)/p.slotWidth), slots-1))
}

func (c *Chart) draw(cv render.Canvas, b geom.Rect) {
	c.drawn = false
	muted := c.canvas.ColourOf(ui.RoleTextMuted)

	highest, ok := c.highest()
	if !ok {
		size, mid := cv.MeasureText(c.empty, c.font), b.Center()
		cv.DrawText(c.empty, geom.Point{X: mid.X - size.W/2, Y: mid.Y - size.H/2}, c.font, muted)
		return
	}

	step, count := scale(highest)
	labels := make([]string, count+1)
	labelWidth := 0.0
	for i := range labels {
		labels[i] = tickText(float64(i)*step, step)
		labelWidth = max(labelWidth, cv.MeasureText(labels[i], c.font).W)
	}
	lineHeight := cv.MeasureText("0", c.font).H
	p := plot{top: float64(count) * step}
	p.X, p.Y = b.X+labelWidth+gap, b.Y+lineHeight/2
	p.W, p.H = b.Max().X-p.X, b.Max().Y-lineHeight-gap/2-p.Y
	if p.W <= 0 || p.H <= 0 {
		return
	}
	p.slotWidth = p.W / float64(len(c.slots))
	c.area, c.drawn = p, true

	grid := c.canvas.ColourOf(ui.RoleBorder)
	for i, l := range labels {
		y := p.y(float64(i) * step)
		cv.DrawLine(geom.Point{X: p.X, Y: y}, geom.Point{X: p.X + p.W, Y: y}, grid, 1)
		size := cv.MeasureText(l, c.font)
		cv.DrawText(l, geom.Point{X: p.X - gap - size.W, Y: y - size.H/2}, c.font, muted)
	}
	c.drawTicks(cv, p, muted)

	first, last, dragged := c.dragged()
	if dragged {
		c.drawDragged(cv, p, first, last)
	}
	hover, near := -1, -1
	if c.canvas.Hovered() && p.Contains(c.mouse) && !dragged {
		near, hover = c.target(p, c.mouse)
	}
	if c.bars {
		c.drawBars(cv, p, hover)
	} else {
		c.drawLines(cv, p, hover, near)
		c.drawMarks(cv, p)
	}
	if hover >= 0 {
		c.drawTooltip(cv, p, hover)
	}
	if dragged {
		c.drawDragName(cv, p, first, last)
	}
}

// drawTicks labels the horizontal axis, skipping labels at a regular interval if
// there is no room for them all.
func (c *Chart) drawTicks(cv render.Canvas, p plot, colour color.Color) {
	var at []int
	widest := 0.0
	for i, s := range c.slots {
		if s.Tick != "" {
			at = append(at, i)
			widest = max(widest, cv.MeasureText(s.Tick, c.font).W)
		}
	}
	if len(at) == 0 {
		return
	}
	every := 1
	if len(at) > 1 {
		// The first spacing can be short, so use the average.
		spacing := float64(at[len(at)-1]-at[0]) / float64(len(at)-1) * p.slotWidth
		every = max(1, int(math.Ceil((widest+2*gap)/spacing)))
	}
	for i := 0; i < len(at); i += every {
		s := c.slots[at[i]]
		w := cv.MeasureText(s.Tick, c.font).W
		x := min(max(p.x(at[i])-w/2, p.X), p.X+p.W-w)
		cv.DrawText(s.Tick, geom.Point{X: x, Y: p.Y + p.H + gap/2}, c.font, colour)
	}
}

// drawLines draws the lines, with dots in the slot at the mouse. The one of the
// series that a click is about is bigger.
func (c *Chart) drawLines(cv render.Canvas, p plot, hover, near int) {
	if hover >= 0 {
		x := p.x(hover)
		cv.DrawLine(geom.Point{X: x, Y: p.Y}, geom.Point{X: x, Y: p.Y + p.H}, c.canvas.ColourOf(ui.RoleTextMuted), 1)
	}
	// The one that stands out goes on top.
	order := slices.Clone(c.series)
	slices.SortStableFunc(order, func(a, b Series) int {
		switch c.strong {
		case a.Name:
			return 1
		case b.Name:
			return -1
		}
		return 0
	})
	for _, s := range order {
		c.drawLine(cv, p, s)
	}
	if hover < 0 {
		return
	}
	for _, s := range order {
		if v := s.Values[hover]; v.OK {
			at := geom.Point{X: p.x(hover), Y: p.y(v.Value)}
			radius := 4.0
			if c.clicked != nil && len(order) > 1 && near >= 0 && c.series[near].Name == s.Name {
				radius = 6
			}
			cv.FillCircle(at, radius+2, c.canvas.ColourOf(ui.RoleBackground))
			cv.FillCircle(at, radius, c.colour(s))
		}
	}
}

// drawLine draws a line through the values, broken where there are none and dashed
// where they say so.
func (c *Chart) drawLine(cv render.Canvas, p plot, s Series) {
	colour := c.colour(s)
	var points []geom.Point
	dashed := false
	draw := func() {
		width := float64(lineWidth)
		if dashed && len(points) > 1 {
			for _, d := range dashes(points) {
				cv.DrawPolyline(d, colour, width)
			}
			points = points[:0]
			return
		}
		if len(points) == 1 { // a value alone is a dot, which has to stand out more
			width *= 2
		}
		cv.DrawPolyline(points, colour, width)
		points = points[:0]
	}
	for i, v := range s.Values {
		if v.OK {
			at := geom.Point{X: p.x(i), Y: p.y(v.Value)}
			if len(points) > 0 {
				if part := v.Dashed || s.Values[i-1].Dashed; part != dashed {
					if len(points) > 1 {
						from := points[len(points)-1]
						draw()
						points = append(points, from)
					}
					dashed = part
				}
			}
			points = append(points, at)
		} else if len(points) > 0 {
			draw()
		}
	}
	if len(points) > 0 {
		draw()
	}
}

// dashes divides the line through points into dashes.
func dashes(points []geom.Point) [][]geom.Point {
	const dash, space = 5, 6 // the round ends make a dash longer by the width of the line
	var out [][]geom.Point
	on, left := true, float64(dash)
	part := []geom.Point{points[0]}
	for i, to := range points[1:] {
		from := points[i]
		length := math.Hypot(to.X-from.X, to.Y-from.Y)
		for at := 0.0; at < length; {
			step := min(left, length-at)
			at += step
			left -= step
			p := geom.Point{X: from.X + (to.X-from.X)*at/length, Y: from.Y + (to.Y-from.Y)*at/length}
			if on {
				part = append(part, p)
			}
			if left > 0 {
				continue
			}
			if on {
				out = append(out, part)
				left = space
			} else {
				part, left = []geom.Point{p}, dash
			}
			on = !on
		}
	}
	if on && len(part) > 1 {
		out = append(out, part)
	}
	return out
}

func (c *Chart) drawBars(cv render.Canvas, p plot, hover int) {
	// Whole pixels keep the edges sharp.
	width := max(1, math.Floor(min(maxBarWidth, p.slotWidth-barGap)))
	if hover >= 0 && len(c.series) > 1 {
		cv.FillRect(geom.Rect{X: p.x(hover) - p.slotWidth/2, Y: p.Y, W: p.slotWidth, H: p.H}, c.canvas.ColourOf(ui.RoleSurface))
	}
	if c.before != nil {
		width = max(1, math.Floor(min(maxBarWidth, (p.slotWidth-barGap)/2-1)))
	}
	for i := range c.slots {
		last := -1 // the part at the end of the bar
		for n, s := range c.series {
			if s.Values[i].OK && s.Values[i].Value > 0 {
				last = n
			}
		}
		sum := 0.0
		for n, s := range c.series {
			v := s.Values[i]
			if !v.OK || v.Value <= 0 {
				continue
			}
			x := p.x(i) - width/2
			if c.before != nil { // side by side
				sum, last = 0, n
				x = p.x(i) - width - 0.5 + float64(n)*(width+1)
			}
			bottom := p.y(sum)
			if sum > 0 {
				// A gap between parts, unless that would hide a small one.
				bottom -= min(barGap, (p.y(sum)-p.y(sum+v.Value))/2)
			}
			sum += v.Value
			colour := c.colour(s)
			if i == hover && len(c.series) == 1 {
				colour = c.canvas.ColourOf(ui.RoleText)
			}
			top := p.y(sum)
			r := geom.Rect{X: math.Round(x), Y: top, W: width, H: bottom - top}
			if n != last || r.H <= barRadius || width <= 2*barRadius {
				cv.FillRect(r, colour)
				continue
			}
			cv.FillRoundRect(r, barRadius, colour)
			r.Y, r.H = r.Y+r.H-barRadius, barRadius // only the end is rounded
			cv.FillRect(r, colour)
		}
	}
}

// row is a line of the box shown when hovering.
type row struct {
	mark        color.Color // nil for none
	name, value string
	heading     bool // spans both columns
	note        bool // the same, but beside the mark
}

func valueText(v Value) string {
	if !v.OK {
		return "No readings"
	}
	return v.Text
}

func (c *Chart) drawTooltip(cv render.Canvas, p plot, i int) {
	text, muted := c.canvas.ColourOf(ui.RoleText), c.canvas.ColourOf(ui.RoleTextMuted)
	if len(c.series) == 1 {
		value, name := valueText(c.series[0].Values[i]), c.slots[i].Name
		v, n := cv.MeasureText(value, c.bigFont), cv.MeasureText(name, c.font)
		w, h := max(v.W, n.W), v.H+n.H
		notes := c.markRows(cv, i)
		for _, r := range notes {
			w = max(w, cv.MeasureText(r.name, c.font).W)
			h += n.H
		}
		box := c.drawBox(cv, p, i, w, h)
		cv.DrawText(value, box.Min(), c.bigFont, text)
		cv.DrawText(name, geom.Point{X: box.X, Y: box.Y + v.H}, c.font, muted)
		for l, r := range notes {
			cv.DrawText(r.name, geom.Point{X: box.X, Y: box.Y + v.H + float64(l+1)*n.H}, c.font, text)
		}
		return
	}

	if c.before != nil {
		now, before := c.series[1], c.series[0]
		rows := []row{
			{mark: c.colour(now), name: c.slots[i].Name, value: valueText(now.Values[i])},
			{mark: c.colour(before), name: c.before.Slots[i], value: valueText(before.Values[i])},
		}
		if change := c.before.Changes[i]; change != "" {
			rows = append(rows, row{name: "Change", value: change})
		}
		c.drawRows(cv, p, i, append(rows, c.markRows(cv, i)...))
		return
	}

	// Highest first, and those without readings last.
	order := slices.Clone(c.series)
	key := func(s Series) float64 {
		if !s.Values[i].OK {
			return -1
		}
		return s.Values[i].Value
	}
	slices.SortStableFunc(order, func(a, b Series) int { return cmp.Compare(key(b), key(a)) })
	rows := []row{{name: c.slots[i].Name, heading: true}}
	for _, s := range order {
		rows = append(rows, row{mark: c.colour(s), name: s.Name, value: valueText(s.Values[i])})
	}
	if c.total != nil {
		rows = append(rows, row{name: "Total", value: valueText(c.total[i])})
	}
	c.drawRows(cv, p, i, append(rows, c.markRows(cv, i)...))
}

// drawRows draws the box shown when hovering over slot i, with these rows.
func (c *Chart) drawRows(cv render.Canvas, p plot, i int, rows []row) {
	text, muted := c.canvas.ColourOf(ui.RoleText), c.canvas.ColourOf(ui.RoleTextMuted)
	const mark = 12
	var names, values, heading float64
	for _, r := range rows {
		w := cv.MeasureText(r.name, c.font).W
		if r.heading {
			heading = max(heading, w)
			continue
		}
		if r.note {
			heading = max(heading, mark+gap+w)
			continue
		}
		names = max(names, w)
		values = max(values, cv.MeasureText(r.value, c.font).W)
	}
	line := cv.MeasureText("0", c.font).H + 2
	width := max(mark+gap+names+2*gap+values, heading)
	box := c.drawBox(cv, p, i, width, line*float64(len(rows)))
	for n, r := range rows {
		y := box.Y + float64(n)*line
		x := box.X
		if !r.heading {
			x += mark + gap
		}
		if r.mark != nil {
			cv.DrawLine(geom.Point{X: box.X, Y: y + line/2}, geom.Point{X: box.X + mark, Y: y + line/2}, r.mark, 3)
		}
		if r.note {
			cv.DrawText(r.name, geom.Point{X: x, Y: y}, c.font, text)
			continue
		}
		cv.DrawText(r.name, geom.Point{X: x, Y: y}, c.font, muted)
		w := cv.MeasureText(r.value, c.font).W
		cv.DrawText(r.value, geom.Point{X: box.X + box.W - w, Y: y}, c.font, text)
	}
}

// drawBox draws the box shown when hovering over slot i, beside it, and returns
// the space inside.
func (c *Chart) drawBox(cv render.Canvas, p plot, i int, w, h float64) geom.Rect {
	box := geom.Rect{X: p.x(i) + 2*gap, Y: p.Y, W: w + 2*gap, H: h + 2*gap}
	if box.X+box.W > p.X+p.W {
		box.X = p.x(i) - 2*gap - box.W
	}
	// A long list may need the space above and below the plot.
	b := c.canvas.Bounds()
	box.Y = max(b.Y, min(box.Y, b.Max().Y-box.H))
	cv.FillRoundRect(box, barRadius, c.canvas.ColourOf(ui.RoleSurface))
	cv.StrokeRoundRect(box, barRadius, c.canvas.ColourOf(ui.RoleBorder), 1)
	return box.Inset(geom.UniformInsets(gap))
}

// scale returns a round step for the vertical axis and how many steps are needed
// to reach highest: at most 4, starting from zero.
func scale(highest float64) (step float64, count int) {
	if highest <= 0 {
		return 1, 1
	}
	unit := math.Pow(10, math.Floor(math.Log10(highest/4)))
	for _, m := range []float64{1, 2, 5, 10} {
		step = m * unit
		if highest/step <= 4 {
			break
		}
	}
	return step, int(math.Ceil(highest / step))
}

// tickText formats v with just enough decimals for multiples of step.
func tickText(v, step float64) string {
	decimals := max(0, -int(math.Floor(math.Log10(step)+1e-9)))
	return strconv.FormatFloat(v, 'f', decimals, 64)
}
