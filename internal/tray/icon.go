package tray

import (
	"math"
	"sync"
)

// pixmap is one icon size: ARGB32 in network byte order, not premultiplied.
type pixmap struct {
	Width, Height int32
	Data          []byte
}

var iconSizes = []int{16, 22, 24, 32, 48, 64}

var iconCache sync.Map // Level → []pixmap

func icons(l Level) []pixmap {
	if v, ok := iconCache.Load(l); ok {
		return v.([]pixmap)
	}
	var out []pixmap
	for _, size := range iconSizes {
		out = append(out, drawIcon(l, size))
	}
	iconCache.Store(l, out)
	return out
}

type rgba struct{ r, g, b, a float64 }

var (
	none  = rgba{}
	grey  = rgba{214, 217, 222, 1}
	dim   = rgba{140, 144, 151, 1} // mid grey, visible on dark and light panels
	halo  = rgba{0, 0, 0, 0.45}    // keeps the grey heart visible on light panels
	amber = rgba{255, 176, 32, 1}
	red   = rgba{237, 51, 59, 1}
	dark  = rgba{40, 28, 0, 1}
	white = rgba{255, 255, 255, 1}
)

// colorAt is the colour at a point of the unit square. Every level has its
// own shape, so the icon doesn't rely on colour alone.
func colorAt(l Level, x, y float64) rgba {
	switch l {
	case Warning: // triangle with an exclamation mark
		if inMark(x, y, 0.36, 0.80) {
			return dark
		}
		if inTriangle(x, y) {
			return amber
		}
	case Critical: // octagon with an exclamation mark
		if inMark(x, y, 0.22, 0.78) {
			return white
		}
		dx, dy := math.Abs(x-0.5), math.Abs(y-0.5)
		if max(dx, dy) < 0.46 && dx+dy < 0.65 {
			return red
		}
	case Snoozed: // heart outline with a "z"
		if inZ(x, y) {
			return dim
		}
		if x > 0.52 && y > 0.46 { // room around the z
			return none
		}
		if inHeart(x, y, 1) && !inHeart(x, y, 0.72) {
			return dim
		}
	default: // heart with a pulse line cut out
		if inHeart(x, y, 0.95) {
			if nearPulse(x, y) {
				return none
			}
			return grey
		}
		if inHeart(x, y, 1.06) {
			return halo
		}
	}
	return none
}

func inHeart(x, y, scale float64) bool {
	hx, hy := (x-0.5)/(0.41*scale), (0.55-y)/(0.41*scale)
	k := hx*hx + hy*hy - 1
	return k*k*k-hx*hx*hy*hy*hy <= 0
}

// inTriangle is a triangle with rounded corners.
func inTriangle(x, y float64) bool {
	const r = 0.07
	a, b, c := [2]float64{0.5, 0.13}, [2]float64{0.90, 0.85}, [2]float64{0.10, 0.85}
	if segment(x, y, a, b) < r || segment(x, y, b, c) < r || segment(x, y, c, a) < r {
		return true
	}
	return y < b[1] && y > a[1] && math.Abs(x-0.5) < (y-a[1])*(b[0]-a[0])/(b[1]-a[1])
}

// inMark is an exclamation mark between two heights.
func inMark(x, y, top, bottom float64) bool {
	const r = 0.065
	return segment(x, y, [2]float64{0.5, top + r}, [2]float64{0.5, bottom - 0.23}) < r ||
		math.Hypot(x-0.5, y-(bottom-r)) < r*1.1
}

func inZ(x, y float64) bool {
	const r = 0.05
	p := [][2]float64{{0.62, 0.56}, {0.92, 0.56}, {0.62, 0.92}, {0.92, 0.92}}
	return nearLine(x, y, p, r)
}

func nearPulse(x, y float64) bool {
	p := [][2]float64{{0.05, 0.52}, {0.33, 0.52}, {0.43, 0.32}, {0.56, 0.68}, {0.65, 0.52}, {0.95, 0.52}}
	return nearLine(x, y, p, 0.04)
}

func nearLine(x, y float64, p [][2]float64, r float64) bool {
	for i := 1; i < len(p); i++ {
		if segment(x, y, p[i-1], p[i]) < r {
			return true
		}
	}
	return false
}

// segment is the distance from a point to the line segment a–b.
func segment(x, y float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := ((x-a[0])*dx + (y-a[1])*dy) / (dx*dx + dy*dy)
	t = min(1, max(0, t))
	return math.Hypot(x-a[0]-t*dx, y-a[1]-t*dy)
}

// drawIcon renders a level, averaging several samples per pixel for smooth edges.
func drawIcon(l Level, size int) pixmap {
	const n = 6
	data := make([]byte, 0, size*size*4)
	for py := range size {
		for px := range size {
			var sum rgba
			for i := range n * n {
				x := (float64(px) + (float64(i%n)+0.5)/n) / float64(size)
				y := (float64(py) + (float64(i/n)+0.5)/n) / float64(size)
				c := colorAt(l, x, y)
				sum.r += c.r * c.a
				sum.g += c.g * c.a
				sum.b += c.b * c.a
				sum.a += c.a
			}
			if sum.a == 0 {
				data = append(data, 0, 0, 0, 0)
				continue
			}
			data = append(data, byte(math.Round(255*sum.a/(n*n))),
				byte(math.Round(sum.r/sum.a)), byte(math.Round(sum.g/sum.a)), byte(math.Round(sum.b/sum.a)))
		}
	}
	return pixmap{int32(size), int32(size), data}
}
