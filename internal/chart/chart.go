// Package chart draws line and bar charts of a single series on a guie canvas.
package chart

import (
	"image/color"
	"math"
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
	Tick  string // axis label, or empty for none
	Name  string // shown when hovering
	Value float64
	OK    bool // false if there is no data, which leaves a gap
}

// Chart is a chart widget. It must only be used from the UI goroutine.
type Chart struct {
	canvas *ui.CanvasWidget
	title  string
	bars   bool
	format func(float64) string
	slots  []Slot
	mouse  geom.Point

	titleFont, font render.FontFace
}

// NewLine returns a line chart. format is used for the value when hovering.
func NewLine(title string, format func(float64) string) *Chart { return newChart(title, false, format) }

// NewBars returns a bar chart. format is used for the value when hovering.
func NewBars(title string, format func(float64) string) *Chart { return newChart(title, true, format) }

func newChart(title string, bars bool, format func(float64) string) *Chart {
	c := &Chart{title: title, bars: bars, format: format, titleFont: ui.DefaultFont(14), font: ui.DefaultFont(12)}
	c.canvas = ui.NewCanvasWidget(c.draw, ui.CanvasMinSize(240, 130), ui.CanvasOnEvent(func(ev *ui.Event) bool {
		if ev.Type == ui.EventPointerEnter || ev.Type == ui.EventPointerMove {
			c.mouse = ev.Pos
		}
		return false
	}))
	return c
}

// Widget returns the widget to show.
func (c *Chart) Widget() ui.Widget { return c.canvas }

// SetSlots replaces the data.
func (c *Chart) SetSlots(slots []Slot) {
	c.slots = slots
	c.canvas.Invalidate()
}

// plot is where the data goes, and how it is scaled.
type plot struct {
	geom.Rect
	slotWidth, top float64 // top is the value at the upper edge
}

func (p plot) x(i int) float64     { return p.X + (float64(i)+0.5)*p.slotWidth }
func (p plot) y(v float64) float64 { return p.Y + p.H*(1-v/p.top) }

func (c *Chart) draw(cv render.Canvas, b geom.Rect) {
	text, muted := c.canvas.ColourOf(ui.RoleText), c.canvas.ColourOf(ui.RoleTextMuted)
	cv.DrawText(c.title, b.Min(), c.titleFont, text)

	highest, any := 0.0, false
	for _, s := range c.slots {
		if s.OK {
			highest, any = max(highest, s.Value), true
		}
	}
	if !any {
		const msg = "No readings in this period"
		size, mid := cv.MeasureText(msg, c.font), b.Center()
		cv.DrawText(msg, geom.Point{X: mid.X - size.W/2, Y: mid.Y - size.H/2}, c.font, muted)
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
	titleHeight := cv.MeasureText(c.title, c.titleFont).H
	p := plot{top: float64(count) * step}
	p.X, p.Y = b.X+labelWidth+gap, b.Y+titleHeight+gap+lineHeight/2
	p.W, p.H = b.Max().X-p.X, b.Max().Y-lineHeight-gap/2-p.Y
	if p.W <= 0 || p.H <= 0 {
		return
	}
	p.slotWidth = p.W / float64(len(c.slots))

	grid := c.canvas.ColourOf(ui.RoleBorder)
	for i, l := range labels {
		y := p.y(float64(i) * step)
		cv.DrawLine(geom.Point{X: p.X, Y: y}, geom.Point{X: p.X + p.W, Y: y}, grid, 1)
		size := cv.MeasureText(l, c.font)
		cv.DrawText(l, geom.Point{X: p.X - gap - size.W, Y: y - size.H/2}, c.font, muted)
	}
	c.drawTicks(cv, p, muted)

	hover := -1
	if c.canvas.Hovered() && p.Contains(c.mouse) {
		hover = min(int((c.mouse.X-p.X)/p.slotWidth), len(c.slots)-1)
	}
	if c.bars {
		c.drawBars(cv, p, hover)
	} else {
		c.drawLine(cv, p, hover)
	}
	if hover >= 0 {
		c.drawTooltip(cv, p, hover)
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

func (c *Chart) drawLine(cv render.Canvas, p plot, hover int) {
	colour := c.canvas.ColourOf(ui.RoleAccent)
	at := func(i int) geom.Point { return geom.Point{X: p.x(i), Y: p.y(c.slots[i].Value)} }
	if hover >= 0 {
		x := p.x(hover)
		cv.DrawLine(geom.Point{X: x, Y: p.Y}, geom.Point{X: x, Y: p.Y + p.H}, c.canvas.ColourOf(ui.RoleTextMuted), 1)
	}
	for i, s := range c.slots {
		if !s.OK {
			continue
		}
		before := i > 0 && c.slots[i-1].OK
		after := i+1 < len(c.slots) && c.slots[i+1].OK
		switch {
		case before:
			cv.DrawLine(at(i-1), at(i), colour, lineWidth)
			cv.FillCircle(at(i), lineWidth/2.0, colour) // rounds the join
		case !after:
			cv.FillCircle(at(i), lineWidth, colour) // alone, so there is no line
		}
	}
	if hover >= 0 && c.slots[hover].OK {
		cv.FillCircle(at(hover), 6, c.canvas.ColourOf(ui.RoleBackground))
		cv.FillCircle(at(hover), 4, colour)
	}
}

func (c *Chart) drawBars(cv render.Canvas, p plot, hover int) {
	// Whole pixels keep the edges sharp.
	width := max(1, math.Floor(min(maxBarWidth, p.slotWidth-barGap)))
	for i, s := range c.slots {
		if !s.OK || s.Value <= 0 {
			continue
		}
		colour := c.canvas.ColourOf(ui.RoleAccent)
		if i == hover {
			colour = c.canvas.ColourOf(ui.RoleText)
		}
		top := p.y(s.Value)
		r := geom.Rect{X: math.Round(p.x(i) - width/2), Y: top, W: width, H: p.Y + p.H - top}
		if r.H <= barRadius || width <= 2*barRadius {
			cv.FillRect(r, colour)
			continue
		}
		cv.FillRoundRect(r, barRadius, colour)
		r.Y, r.H = r.Y+r.H-barRadius, barRadius // square at the axis
		cv.FillRect(r, colour)
	}
}

func (c *Chart) drawTooltip(cv render.Canvas, p plot, i int) {
	s := c.slots[i]
	value := "No readings"
	if s.OK {
		value = c.format(s.Value)
	}
	v, n := cv.MeasureText(value, c.titleFont), cv.MeasureText(s.Name, c.font)
	box := geom.Rect{X: p.x(i) + 2*gap, Y: p.Y, W: max(v.W, n.W) + 2*gap, H: v.H + n.H + 2*gap}
	if box.X+box.W > p.X+p.W {
		box.X = p.x(i) - 2*gap - box.W
	}
	cv.FillRoundRect(box, barRadius, c.canvas.ColourOf(ui.RoleSurface))
	cv.StrokeRoundRect(box, barRadius, c.canvas.ColourOf(ui.RoleBorder), 1)
	cv.DrawText(value, geom.Point{X: box.X + gap, Y: box.Y + gap}, c.titleFont, c.canvas.ColourOf(ui.RoleText))
	cv.DrawText(s.Name, geom.Point{X: box.X + gap, Y: box.Y + gap + v.H}, c.font, c.canvas.ColourOf(ui.RoleTextMuted))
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
