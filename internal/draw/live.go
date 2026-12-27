package draw

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// The parts of a text over some keys, in 72 parts of a key.
const (
	room      = 66
	titleSize = 24
	leastSize = 14.5
	underSize = 14.5
	runSpeed  = 18. // in a second
	runSpace  = 48
)

// RunRest is how many seconds a long text rests at the start of each round. The tests have less.
var RunRest = 3.

// Runs says if a text over some keys is too long for one key, so that it runs through them.
func (p *Painter) Runs(value, label string) bool {
	return p.wide(value, p.bold, leastSize) > room*p.u || p.wide(label, p.medium, underSize*.8) > room*p.u
}

// spread puts a short text on the key in the middle. A long one runs through all of them: no letter is lost between
// two keys.
func (k canvas) spread(t *Tile, ink, quiet color.RGBA) {
	line := func(text string, face *typeface, size, least, y float64, c color.RGBA) {
		if k.wide(text, face, least) <= room*k.u {
			if t.Part == t.Of/2 {
				k.text(text, face, size, 36, y, room, c)
			}
			return
		}
		f, err := face.at(size * k.u)
		if err != nil {
			return
		}
		round := max(k.wide(text, face, size)/k.u+runSpace, float64(t.Of*72)) // never twice at a time from the start
		at := max(math.Mod(t.Run, RunRest+round/runSpeed)-RunRest, 0) * runSpeed
		for _, x := range []float64{4 - at, 4 - at + round} {
			d := font.Drawer{Dst: k.out, Src: image.NewUniform(c), Face: f, Dot: fixed.Point26_6{
				X: fixed.Int26_6((x - float64(t.Part*72)) * k.u * 64), Y: fixed.Int26_6(y * k.u * 64),
			}}
			d.DrawString(text)
		}
	}
	line(t.Value, k.bold, titleSize, leastSize, 36, ink)
	line(t.Label, k.medium, underSize, underSize*.8, 58, quiet)
}

func (p *Painter) wide(s string, face *typeface, size float64) float64 {
	f, err := face.at(size * p.u)
	if err != nil {
		return 0
	}
	return float64(font.MeasureString(f, s)) / 64
}

// progress is a row of dots over some keys, with a light under the part that has played. Where it is now, small bars
// dance while it plays.
func (k canvas) progress(t *Tile, c *Palette) {
	const pitch, middle, low = 8, 65, 67.2
	time := t.Label
	if t.Part > 0 {
		time = t.Value
	}
	if t.Part == 0 || t.Part == t.Of-1 {
		if t.Over.W > 0 {
			k.shadow(func(k canvas, dark color.RGBA) { k.text(time, k.bold, 19, 36, 38, 66, dark) })
		}
		k.text(time, k.bold, 19, 36, 38, 66, c.Ink)
	}
	from, whole := float64(t.Part*72), float64(t.Of*72)
	head := 10 + (whole-20)*min(max(t.Fill, 0), 1) - from
	lit := k.rect(0, 40, max(min(head, 72), 0), 32)
	for y := lit.Min.Y; y < lit.Max.Y; y++ {
		for x := lit.Min.X; x < lit.Max.X; x++ {
			much := (float64(y)/k.u - 40) / 32 * min((head-float64(x)/k.u)/20, 1) * (.2 + .25*t.Dance)
			k.out.SetRGBA(x, y, mix(k.out.RGBAAt(x, y), c.Accent, max(much, 0)))
		}
	}
	for x := pitch / 2.; x < 72; x += pitch {
		dot := c.Accent
		if x > head {
			dot = mix(c.Raised, c.Ink, .3)
		}
		if math.Abs(x-head) > 11 {
			k.box(x-2.2, middle-2.2, 4.4, 4.4, 2.2, dot)
		}
	}
	for i, bar := range t.Bars {
		high := 4.4 + 13*t.Dance*bar
		k.box(head-8.6+float64(i)*4.7, low-high, 3.1, high, 1.5, c.Ink)
	}
}

// tint is the main color of a picture such as a cover, or the accent without one.
func (p *Painter) tint(path string, c *Palette) color.RGBA {
	if path == "" {
		return c.Accent
	}
	found, ok := p.tints[path]
	if !ok {
		img, err := p.load(path)
		if err != nil {
			return c.Accent
		}
		found = mainColor(img)
		if len(p.tints) >= 256 {
			clear(p.tints)
		}
		p.tints[path] = found
	}
	if found == (color.RGBA{}) { // a black and white cover
		return c.Ink
	}
	return lively(found, c, .06)
}

// mainColor is the average of the colors near the hue that a picture has most of, or nothing without a hue.
func mainColor(from image.Image) color.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	xdraw.ApproxBiLinear.Scale(img, img.Bounds(), from, from.Bounds(), draw.Src, nil)
	type hue struct{ r, g, b, all float64 }
	var hues [12]hue
	most := 0
	for i := range 48 * 48 {
		p := img.RGBAAt(i%48, i/48)
		r, g, b := float64(p.R), float64(p.G), float64(p.B)
		top := max(r, g, b)
		chroma := top - min(r, g, b)
		if chroma < 24 {
			continue
		}
		at := 0.
		switch top {
		case r:
			at = math.Mod((g-b)/chroma+6, 6)
		case g:
			at = (b-r)/chroma + 2
		default:
			at = (r-g)/chroma + 4
		}
		n := int(at*2) % 12
		weight := chroma * chroma
		h := &hues[n]
		h.r, h.g, h.b, h.all = h.r+weight*r, h.g+weight*g, h.b+weight*b, h.all+weight
		if h.all > hues[most].all {
			most = n
		}
	}
	h := hues[most]
	if h.all < 48*48*60 {
		return color.RGBA{}
	}
	return color.RGBA{uint8(h.r / h.all), uint8(h.g / h.all), uint8(h.b / h.all), 0xff}
}

// lively is a color that is light enough for the dark theme, or dark enough for the light one, and a bit toward the ink.
func lively(found color.RGBA, c *Palette, toward float64) color.RGBA {
	top := float64(max(found.R, found.G, found.B, 1))
	bright := 240.0
	if c.light() {
		bright, toward = 150, toward*.7
	}
	full := func(v uint8) uint8 { return uint8(float64(v) * bright / top) }
	return mix(color.RGBA{full(found.R), full(found.G), full(found.B), 0xff}, c.Ink, toward)
}
