package ui

import (
	"image/color"
	"math"
	"testing"

	"github.com/kpfaulkner/guie/theme"
)

// oklab converts a colour to OKLab, where distances match how different colours
// look, and also returns its relative luminance.
func oklab(c color.Color) (lab [3]float64, luminance float64) {
	linear := func(v uint32) float64 {
		x := float64(v) / 0xffff
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	r16, g16, b16, _ := c.RGBA()
	r, g, b := linear(r16), linear(g16), linear(b16)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return [3]float64{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}, 0.2126*r + 0.7152*g + 0.0722*b
}

// TestColoursAreDistinct checks every pair of colours, as any two plugs can be
// next to each other on the graphs.
func TestColoursAreDistinct(t *testing.T) {
	_, background := oklab(theme.DefaultPalette().Background)
	all := append([]color.Color{otherColour}, plugColours...)
	for i, a := range all {
		first, luminance := oklab(a)
		if contrast := (luminance + 0.05) / (background + 0.05); contrast < 3 {
			t.Errorf("%v has a contrast of only %.1f on the background", a, contrast)
		}
		for _, b := range all[:i] {
			second, _ := oklab(b)
			d := 100 * math.Hypot(math.Hypot(first[0]-second[0], first[1]-second[1]), first[2]-second[2])
			if d < 15 {
				t.Errorf("%v and %v are too similar: %.1f", a, b, d)
			}
		}
	}
}
