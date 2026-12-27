package chart

import (
	"image/color"
	"math"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/render"
	"github.com/kpfaulkner/guie/ui"
)

// minDrag is how far the mouse has to move for it to be a drag, not a click.
const minDrag = 5

// OnDrag makes it possible to choose slots by dragging across them. name says
// what the slots from first to last are, and is shown meanwhile. done is called
// at the end of every drag or click, with ok false if nothing was chosen.
//
// The data must not be replaced during a drag. See Dragging.
func (c *Chart) OnDrag(name func(first, last int) string, done func(first, last int, ok bool)) {
	c.dragName, c.dragDone = name, done
}

// Dragging reports whether the mouse button is held down on the chart.
func (c *Chart) Dragging() bool { return c.dragging }

func (c *Chart) event(ev *ui.Event) bool {
	switch ev.Type {
	case ui.EventPointerEnter, ui.EventPointerMove:
		c.mouse = ev.Pos
	case ui.EventPointerDown:
		if ev.Button == render.MouseLeft && c.dragDone != nil && c.drawn && c.area.Contains(ev.Pos) {
			c.dragging, c.dragFrom, c.mouse = true, ev.Pos.X, ev.Pos
			return true
		}
	case ui.EventPointerUp:
		if ev.Button == render.MouseLeft && c.dragging {
			c.mouse = ev.Pos
			first, last, ok := c.dragged()
			c.dragging = false
			c.dragDone(first, last, ok)
			if !ok && c.clicked != nil && c.drawn && c.area.Contains(ev.Pos) {
				series, slot := c.target(c.area, ev.Pos)
				c.clicked(series, slot, ev.Pos)
			}
			return true
		}
	}
	return false
}

// dragged returns the slots that were dragged over so far.
func (c *Chart) dragged() (first, last int, ok bool) {
	if !c.dragging || math.Abs(c.mouse.X-c.dragFrom) < minDrag {
		return 0, 0, false
	}
	first, last = c.area.slot(c.dragFrom, len(c.slots)), c.area.slot(c.mouse.X, len(c.slots))
	return min(first, last), max(first, last), true
}

func (c *Chart) drawDragged(cv render.Canvas, p plot, first, last int) {
	r, g, b, _ := c.canvas.ColourOf(ui.RoleAccent).RGBA()
	area := geom.Rect{X: p.X + float64(first)*p.slotWidth, Y: p.Y, W: float64(last-first+1) * p.slotWidth, H: p.H}
	cv.FillRect(area, color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 0x40})
}

func (c *Chart) drawDragName(cv render.Canvas, p plot, first, last int) {
	text := c.dragName(first, last)
	size := cv.MeasureText(text, c.bigFont)
	box := c.drawBox(cv, p, p.slot(c.mouse.X, len(c.slots)), size.W, size.H)
	cv.DrawText(text, box.Min(), c.bigFont, c.canvas.ColourOf(ui.RoleText))
}
