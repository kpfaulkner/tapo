// Package appicon draws the icon of the app.
package appicon

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

//go:embed icon.png
var file []byte

// Mark is a sign in the corner of the icon. Marks differ in shape as well as in
// colour, as not everyone sees the difference between yellow and red.
type Mark int

const (
	None    Mark = iota
	Problem      // a yellow triangle
	Alert        // a red dot
)

var source = sync.OnceValue(func() image.Image {
	img, err := png.Decode(bytes.NewReader(file))
	if err != nil { // it is part of the program, so this is a bug
		panic("appicon: " + err.Error())
	}
	return img
})

// Draw returns the icon with a mark, at a width and height in pixels of up to 256.
func Draw(size int, mark Mark) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	src := source()
	step := float64(src.Bounds().Dx()) / float64(size)
	for y := range size {
		for x := range size {
			c := average(src, float64(x)*step, float64(y)*step, step)
			out.SetNRGBA(x, y, color.NRGBAModel.Convert(c).(color.NRGBA))
		}
	}
	if mark != None {
		drawMark(out, mark)
	}
	return out
}

// average returns the average colour of a square of the image.
func average(src image.Image, x, y, side float64) color.RGBA64 {
	var r, g, b, a, sum float64
	for py := int(y); float64(py) < y+side; py++ {
		h := min(y+side, float64(py+1)) - max(y, float64(py))
		for px := int(x); float64(px) < x+side; px++ {
			part := h * (min(x+side, float64(px+1)) - max(x, float64(px)))
			pr, pg, pb, pa := src.At(px, py).RGBA()
			r += part * float64(pr)
			g += part * float64(pg)
			b += part * float64(pb)
			a += part * float64(pa)
			sum += part
		}
	}
	level := func(v float64) uint16 { return uint16(min(math.Round(v/sum), 0xffff)) }
	return color.RGBA64{R: level(r), G: level(g), B: level(b), A: level(a)}
}

// drawMark draws a mark in the bottom right corner, over half of the width, with
// a clear edge around it so that it stands out from the icon.
func drawMark(img *image.NRGBA, mark Mark) {
	size := float64(img.Bounds().Dx())
	radius := 0.28 * size
	middle := size - radius
	edge := max(1, size/16)
	c := color.NRGBA{R: 0xe8, G: 0x11, B: 0x23, A: 0xff}
	if mark == Problem {
		c = color.NRGBA{R: 0xff, G: 0xc8, B: 0x00, A: 0xff}
	}
	// distance is how far a point is outside the mark, in pixels.
	distance := func(x, y float64) float64 { return math.Hypot(x-middle, y-middle) - radius }
	if mark == Problem {
		// A triangle with its point up, as the farthest of its three sides.
		distance = func(x, y float64) float64 {
			const slopeX, slopeY = 0.894, 0.447 // at right angles to the sloping sides
			dx, dy := math.Abs(x-middle), y-(middle-radius)
			return max(dx*slopeX-dy*slopeY, y-size)
		}
	}
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			d := distance(float64(x)+0.5, float64(y)+0.5)
			at := img.NRGBAAt(x, y)
			at.A = uint8(float64(at.A) * clamp(d-edge+0.5))
			if cover := clamp(0.5 - d); cover > 0 { // the edge is at least a pixel, so the icon is clear here
				at = c
				at.A = uint8(255 * cover)
			}
			img.SetNRGBA(x, y, at)
		}
	}
}

func clamp(v float64) float64 { return min(max(v, 0), 1) }

// PNG returns what Draw does as a PNG file.
func PNG(size int, mark Mark) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, Draw(size, mark)); err != nil {
		panic("appicon: " + err.Error()) // writing to memory does not fail
	}
	return b.Bytes()
}
