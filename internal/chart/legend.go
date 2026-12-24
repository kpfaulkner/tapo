package chart

import (
	"image/color"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/render"
	"github.com/kpfaulkner/guie/ui"
)

const legendMark = 12

// Item is an entry of a legend.
type Item struct {
	Key    string
	Name   string
	Colour color.Color
	Hidden bool
}

// Legend is a widget that names series by their colour. It wraps onto more lines
// if it needs to. It must only be used from the UI goroutine.
type Legend struct {
	ui.BaseWidget
	app      *ui.App
	font     render.FontFace
	items    []Item
	lines    int // that there is room for
	over     int // the item under the pointer, or -1
	onClick  func(key string)
	onChange func(name string)
}

// NewLegend returns an empty legend. click is called with the key of an item that
// is clicked, and point with the name of the visible item that the pointer moves
// to, or an empty name.
func NewLegend(app *ui.App, click, point func(string)) *Legend {
	return &Legend{BaseWidget: ui.NewBase(), app: app, font: ui.DefaultFont(14), lines: 1, over: -1,
		onClick: click, onChange: point}
}

// SetItems replaces the items.
func (l *Legend) SetItems(items []Item) {
	l.items = items
	l.setOver(-1)
	l.Invalidate()
}

// places returns where each item goes, and how many lines they take.
func (l *Legend) places() ([]geom.Rect, int) {
	b, height := l.Bounds(), l.font.Measure("0").H
	out := make([]geom.Rect, len(l.items))
	x, line := 0.0, 0
	for i, item := range l.items {
		w := legendMark + gap + l.font.Measure(item.Name).W
		if x > 0 && x+w > b.W {
			x, line = 0, line+1
		}
		out[i] = geom.Rect{X: b.X + x, Y: b.Y + float64(line)*(height+gap), W: w, H: height}
		x += w + 3*gap
	}
	return out, line + 1
}

// MinSize implements ui.Widget.
func (l *Legend) MinSize() geom.Size {
	if !l.Visible() { // the layout does not check this
		return geom.Size{}
	}
	height := l.font.Measure("0").H
	return geom.Size{H: float64(l.lines)*(height+gap) - gap}
}

// Draw implements ui.Widget.
func (l *Legend) Draw(c render.Canvas) {
	places, lines := l.places()
	if lines != l.lines {
		// The width is only known now, so ask for another layout and frame.
		l.lines = lines
		l.Invalidate()
		l.app.Invalidate()
	}
	for i, p := range places {
		item := l.items[i]
		mark, text := item.Colour, l.ColourOf(ui.RoleText)
		if item.Hidden {
			mark, text = l.ColourOf(ui.RoleDisabled), l.ColourOf(ui.RoleTextMuted)
		}
		c.FillRoundRect(geom.Rect{X: p.X, Y: p.Y + (p.H-legendMark)/2, W: legendMark, H: legendMark}, 3, mark)
		at := geom.Point{X: p.X + legendMark + gap, Y: p.Y}
		c.DrawText(item.Name, at, l.font, text)
		if item.Hidden {
			y := p.Y + p.H/2
			c.DrawLine(geom.Point{X: at.X, Y: y}, geom.Point{X: p.X + p.W, Y: y}, text, 1)
		}
	}
}

// HandleEvent implements ui.Widget.
func (l *Legend) HandleEvent(ev *ui.Event) bool {
	switch ev.Type {
	case ui.EventPointerEnter, ui.EventPointerMove:
		l.setOver(l.at(ev.Pos))
	case ui.EventPointerLeave:
		l.setOver(-1)
	case ui.EventClick:
		if i := l.at(ev.Pos); i >= 0 {
			l.onClick(l.items[i].Key)
			return true
		}
	}
	return false
}

func (l *Legend) at(pos geom.Point) int {
	places, _ := l.places()
	for i, p := range places {
		// Slightly bigger than what is drawn, so that it is easy to hit.
		if p.Inset(geom.UniformInsets(-gap / 2)).Contains(pos) {
			return i
		}
	}
	return -1
}

func (l *Legend) setOver(i int) {
	if i == l.over {
		return
	}
	l.over = i
	name := ""
	if i >= 0 && !l.items[i].Hidden {
		name = l.items[i].Name
	}
	l.onChange(name)
}
