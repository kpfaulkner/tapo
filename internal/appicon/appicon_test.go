package appicon

import (
	"image/color"
	"testing"
)

func TestMarks(t *testing.T) {
	for _, size := range []int{16, 20, 24, 32, 40, 48, 64, 256} {
		plain, problem, alert := Draw(size, None), Draw(size, Problem), Draw(size, Alert)
		if plain.Bounds().Dx() != size || plain.Bounds().Dy() != size {
			t.Fatalf("size %d: got %v", size, plain.Bounds())
		}
		near := func(got, want color.NRGBA) bool {
			d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
			return d(got.R, want.R)+d(got.G, want.G)+d(got.B, want.B)+d(got.A, want.A) < 30
		}
		at := size - size/4 - 1
		if c := plain.NRGBAAt(at, at); c.A != 255 {
			t.Errorf("size %d: the icon is not solid there: %v", size, c)
		}
		if c := problem.NRGBAAt(at, at); !near(c, color.NRGBA{R: 255, G: 200, A: 255}) {
			t.Errorf("size %d: a problem is %v, want yellow", size, c)
		}
		if c := alert.NRGBAAt(at, at); !near(c, color.NRGBA{R: 232, G: 17, B: 35, A: 255}) {
			t.Errorf("size %d: an alert is %v, want red", size, c)
		}
		// The rest of the icon stays.
		if a, b := plain.NRGBAAt(size/4, size/4), alert.NRGBAAt(size/4, size/4); a != b {
			t.Errorf("size %d: the mark changes the other corner from %v to %v", size, a, b)
		}
	}
}
