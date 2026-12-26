// Package draw makes the picture of a key from what the key says.
package draw

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // covers
	_ "image/png"  // covers and icons
	"math"
	"os"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp" // wallpapers
)

// Look is how a key is painted.
type Look int

// The looks. Only a raised one can be pressed.
const (
	Empty   Look = iota
	Button       // raised, neutral
	On           // the accent
	Place        // a tab on top: it opens a page
	Readout      // text on black
	Yellow       // something waits
	Red          // muted, recording or live
	Gray         // what it needs is not there
)

// Edge is a short sign around a key.
type Edge int

// The signs.
const (
	NoEdge Edge = iota
	Failed
	Done
	Lit // the key to press now
)

// Shape is what a key shows other than an icon and text.
type Shape int

// The shapes.
const (
	Plain  Shape = iota
	Across       // a part of a bar
	Up           // a part of a fader
	Graph
)

// Samples is the length of a graph.
const Samples = 32

// Tile is all that a key shows. Two equal tiles are the same picture.
type Tile struct {
	Look    Look
	Icon    string // a Lucide icon, brand/<name> of Simple Icons, or the path of a PNG
	Label   string
	Value   string
	Badge   string
	Picture string // the path of a picture that fills the key
	Big     bool   // the value fills the key
	Hold    float64
	Edge    Edge
	Shape   Shape
	Fill    float64 // of this key's part of the bar or fader
	First   bool
	Last    bool
	Graph   [Samples]uint8
	Behind  Slice
}

// Slice is what an empty key or a readout shows of a picture that runs behind all keys.
type Slice struct {
	Path string
	W, H int // the picture is cut and scaled to this; 0 is no picture
	X, Y int // where the key is on it
}

// Painter draws tiles of one size.
type Painter struct {
	size         int
	u            float64 // one of 72 parts of the size
	lucide       *typeface
	brand        *typeface
	medium, bold *typeface
	clock        *typeface // big values
	lucideAt     map[string]rune
	brandAt      map[string]rune
	pictures     map[string]image.Image
	behind       Slice       // X and Y are 0
	wall         *image.RGBA // of behind; nil when it cannot be read
}

// NewPainter loads the fonts.
func NewPainter(size int) (*Painter, error) {
	p := &Painter{
		size: size, u: float64(size) / 72,
		lucideAt: glyphs(lucideNames), brandAt: glyphs(brandNames), pictures: map[string]image.Image{},
	}
	for data, to := range map[*[]byte]**typeface{
		&lucideFont: &p.lucide, &brandFont: &p.brand, &mediumFont: &p.medium, &boldFont: &p.bold, &clockFont: &p.clock,
	} {
		face, err := newTypeface(*data)
		if err != nil {
			return nil, err
		}
		*to = face
	}
	return p, nil
}

// HasIcon says if there is such an icon.
func HasIcon(name string) bool {
	if isFile(name) {
		_, err := os.Stat(name)
		return err == nil
	}
	table := lucideNames
	brand, ok := strings.CutPrefix(name, "brand/")
	if ok {
		name, table = brand, brandNames
	}
	return strings.HasPrefix(table, name+" ") || strings.Contains(table, "\n"+name+" ")
}

func isFile(name string) bool { return strings.HasPrefix(name, "/") }

// Tile draws one key.
func (p *Painter) Tile(t *Tile, c *Palette) *image.RGBA {
	k := canvas{p, image.NewRGBA(image.Rect(0, 0, p.size, p.size))}
	if t.Behind.W > 0 {
		k.slice(t.Behind, c)
		if t.Look == Empty {
			return k.out
		}
	} else {
		draw.Draw(k.out, k.out.Bounds(), image.Black, image.Point{}, draw.Src)
	}
	ink, quiet := c.Ink, c.Muted
	if t.Behind.W > 0 { // readable on any picture, in the light theme too
		ink = color.RGBA{0xff, 0xff, 0xff, 0xff}
		quiet = ink
	}
	look := t.Look
	if t.Shape != Plain {
		look = Readout
	}
	switch look {
	case Button:
		k.box(0, 0, 72, 72, 11, c.Raised)
		quiet = c.Ink
	case On:
		k.box(0, 0, 72, 72, 11, c.Accent)
		ink, quiet = c.OnAccent, c.OnAccent
	case Place:
		k.box(0, 0, 34, 24, 7, c.Accent)
		k.box(0, 6, 72, 66, 11, mix(c.Background, c.Chosen, .75))
		quiet = c.Ink
	case Yellow:
		k.box(0, 0, 72, 72, 11, c.Yellow)
		ink = color.RGBA{0x1a, 0x14, 0x05, 0xff}
		quiet = ink
	case Red:
		k.box(0, 0, 72, 72, 11, c.Red)
		ink = color.RGBA{0xff, 0xff, 0xff, 0xff}
		quiet = ink
	case Gray:
		k.box(0, 0, 72, 72, 11, c.Border)
		k.box(1.5, 1.5, 69, 69, 9.5, color.RGBA{A: 0xff})
		ink = mix(color.RGBA{A: 0xff}, c.Muted, .55)
		quiet = ink
	}
	if t.Big && t.Value == ":" { // of a clock
		ink = c.Accent
	}
	switch t.Shape {
	case Across:
		k.across(t, c)
	case Up:
		k.up(t, c)
	case Graph:
		k.graph(t, c)
	default:
		k.words(t, ink, quiet)
	}
	if t.Badge != "" {
		fill, on := c.Accent, c.OnAccent
		if t.Look == On || t.Look == Yellow || t.Look == Red {
			fill, on = ink, map[Look]color.RGBA{On: c.Accent, Yellow: c.Yellow, Red: c.Red}[t.Look]
		}
		k.box(48, 3, 21, 21, 10.5, fill)
		k.text(t.Badge, p.bold, 13, 58.5, 18.2, 18, on)
	}
	if t.Hold > 0 {
		k.box(8, 66, 56, 4, 2, mix(c.Background, ink, .3))
		k.box(8, 66, 56*min(t.Hold, 1), 4, 2, ink)
	}
	switch t.Edge {
	case Failed:
		k.ring(4, c.Red)
	case Lit:
		k.ring(5, c.Ink)
	case Done:
		k.box(48, 3, 21, 21, 10.5, c.Ink)
		k.icon("check", 15, 58.5, 13.5, c.Background)
	}
	return k.out
}

type canvas struct {
	*Painter
	out *image.RGBA
}

// words puts the icon, the value and the label.
func (k canvas) words(t *Tile, ink, quiet color.RGBA) {
	if t.Picture != "" && k.cover(t.Picture) {
		return
	}
	down := 0.0
	if t.Look == Place {
		down = 3
	}
	switch {
	case t.Big:
		size, base := 46.0, 52.0
		if len(t.Value) == 1 {
			size, base = 84, 66
		}
		if t.Value == ":" {
			base = 59 // in the middle of its key
		}
		if t.Behind.W > 0 {
			k.shadow(func(k canvas, dark color.RGBA) { k.text(t.Value, k.clock, size, 36, base+2, 68, dark) })
		}
		k.text(t.Value, k.clock, size, 36, base, 68, ink)
	case t.Icon != "" && t.Label == "" && t.Value == "":
		k.icon(t.Icon, 38, 36, 36+down, ink)
	case t.Icon != "":
		k.icon(t.Icon, 32, 36, 27+down, ink)
		k.text(t.Label, k.medium, 13, 36, 61, 66, quiet)
	case t.Label == "":
		k.text(t.Value, k.bold, 22, 36, 44, 68, ink)
	default:
		k.text(t.Value, k.bold, 22, 36, 37, 68, ink)
		k.text(t.Label, k.medium, 12.5, 36, 56, 68, quiet)
	}
}

// shadow puts a soft one under what show draws: small and large again is a blur.
func (k canvas) shadow(show func(canvas, color.RGBA)) {
	sharp, small := image.NewRGBA(k.out.Bounds()), image.NewRGBA(image.Rect(0, 0, 14, 14))
	show(canvas{k.Painter, sharp}, color.RGBA{A: 0xa0})
	xdraw.BiLinear.Scale(small, small.Bounds(), sharp, sharp.Bounds(), draw.Src, nil)
	xdraw.CatmullRom.Scale(k.out, k.out.Bounds(), small, small.Bounds(), draw.Over, nil)
}

func (k canvas) across(t *Tile, c *Palette) {
	left, right := 0.0, 72.0
	if t.First {
		left = 4
		k.text(t.Label, k.medium, 13, 38, 25, 64, c.Ink)
	}
	if t.Last {
		right = 68
		k.text(t.Value, k.bold, 19, 36, 27, 64, c.Ink)
	}
	end := left + (right-left)*t.Fill
	k.bar(left, right, t.First, t.Last, c.Raised)
	if t.Fill > 0 {
		fill := c.Accent
		if t.Look == Gray {
			fill = mix(c.Raised, c.Muted, .4)
		}
		k.bar(left, end, t.First, t.Last || t.Fill < 1, fill)
	}
}

// bar is a piece of a bar, round only at its ends: elsewhere it goes on past the edge of the key.
func (k canvas) bar(left, right float64, first, last bool, c color.RGBA) {
	const top, height = 38, 18
	if !first {
		left -= height
	}
	if !last {
		right += height
	}
	k.box(left, top, right-left, height, height/2, c)
}

func (k canvas) up(t *Tile, c *Palette) {
	k.box(0, 0, 72, 72, 11, c.Raised)
	k.clipped(0, 72*(1-t.Fill), 72, 72*t.Fill, mix(c.Raised, c.Accent, .45))
	if t.First {
		k.icon(t.Icon, 30, 36, 28, c.Ink)
		k.text(t.Label, k.medium, 13, 36, 61, 66, c.Ink)
	} else {
		k.text(t.Value, k.bold, 20, 36, 43, 66, c.Ink)
	}
}

// clipped fills a part of the round key.
func (k canvas) clipped(x, y, w, h float64, c color.RGBA) {
	mask := canvas{k.Painter, image.NewRGBA(k.out.Bounds())}
	mask.box(0, 0, 72, 72, 11, color.RGBA{0xff, 0xff, 0xff, 0xff})
	part := k.rect(x, y, w, h)
	draw.DrawMask(k.out, part, image.NewUniform(c), image.Point{}, mask.out, part.Min, draw.Over)
}

func (k canvas) graph(t *Tile, c *Palette) {
	r := vector.NewRasterizer(k.size, k.size)
	at := func(i int) (x, y float32) {
		return float32(float64(i) / (Samples - 1) * 72 * k.u), float32((68 - float64(t.Graph[i])*.62) * k.u)
	}
	fill := func(low func(i int) float32, c color.RGBA) {
		x, y := at(0)
		r.Reset(k.size, k.size)
		r.MoveTo(x, y)
		for i := 1; i < Samples; i++ {
			r.LineTo(at(i))
		}
		for i := Samples - 1; i >= 0; i-- {
			x, _ := at(i)
			r.LineTo(x, low(i))
		}
		r.ClosePath()
		r.Draw(k.out, k.out.Bounds(), image.NewUniform(c), image.Point{})
	}
	fill(func(int) float32 { return float32(70 * k.u) }, mix(color.RGBA{A: 0xff}, c.Accent, .35))
	fill(func(i int) float32 { _, y := at(i); return y + float32(2.5*k.u) }, c.Accent)
}

// cover fills the key with a picture, cut to a square.
func (k canvas) cover(path string) bool {
	from, err := k.load(path)
	if err != nil {
		return false
	}
	b := from.Bounds()
	side := min(b.Dx(), b.Dy())
	cut := image.Rect(0, 0, side, side).Add(b.Min).Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	small := image.NewRGBA(k.out.Bounds())
	xdraw.CatmullRom.Scale(small, small.Bounds(), from, cut, draw.Src, nil)
	mask := canvas{k.Painter, image.NewRGBA(k.out.Bounds())}
	mask.box(0, 0, 72, 72, 11, color.RGBA{0xff, 0xff, 0xff, 0xff})
	draw.DrawMask(k.out, k.out.Bounds(), small, image.Point{}, mask.out, image.Point{}, draw.Over)
	return true
}

// load reads a picture once. Only a few are kept: each song has its own.
func (p *Painter) load(path string) (image.Image, error) {
	if img := p.pictures[path]; img != nil {
		return img, nil
	}
	img, err := decode(path)
	if err != nil {
		return nil, err
	}
	if len(p.pictures) >= 64 {
		clear(p.pictures)
	}
	p.pictures[path] = img
	return img, nil
}

func decode(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return img, nil
}

// slice fills the key with its part of the picture, or with the accent when there is none to read, such as a video.
func (k canvas) slice(s Slice, c *Palette) {
	at := image.Pt(s.X, s.Y)
	s.X, s.Y = 0, 0
	if s != k.behind {
		k.behind, k.wall = s, nil
		if from, err := decode(s.Path); err == nil { // a wallpaper is large: only the small one stays
			b := from.Bounds()
			scale := min(float64(b.Dx())/float64(s.W), float64(b.Dy())/float64(s.H))
			w, h := int(float64(s.W)*scale), int(float64(s.H)*scale)
			cut := image.Rect(0, 0, w, h).Add(b.Min).Add(image.Pt((b.Dx()-w)/2, (b.Dy()-h)/2))
			k.wall = image.NewRGBA(image.Rect(0, 0, s.W, s.H))
			draw.Draw(k.wall, k.wall.Bounds(), image.Black, image.Point{}, draw.Src)
			xdraw.CatmullRom.Scale(k.wall, k.wall.Bounds(), from, cut, draw.Over, nil)
		}
	}
	if k.wall == nil {
		draw.Draw(k.out, k.out.Bounds(), image.NewUniform(c.Accent), image.Point{}, draw.Src)
		return
	}
	draw.Draw(k.out, k.out.Bounds(), k.wall, at, draw.Src)
}

// icon draws an icon around a center.
func (k canvas) icon(name string, size, x, y float64, c color.RGBA) {
	if isFile(name) {
		if img, err := k.load(name); err == nil {
			to := k.rect(x-size/2, y-size/2, size, size)
			xdraw.CatmullRom.Scale(k.out, to, img, img.Bounds(), draw.Over, nil)
		}
		return
	}
	face, glyph := k.lucide, k.lucideAt[name]
	if brand, ok := strings.CutPrefix(name, "brand/"); ok {
		face, glyph = k.brand, k.brandAt[brand]
	}
	if glyph == 0 {
		return
	}
	f, err := face.at(size * k.u)
	if err != nil {
		return
	}
	m := f.Metrics()
	d := font.Drawer{Dst: k.out, Src: image.NewUniform(c), Face: f}
	width := d.MeasureString(string(glyph))
	d.Dot = fixed.Point26_6{
		X: fixed.Int26_6(x*k.u*64) - width/2,
		Y: fixed.Int26_6(y*k.u*64) + (m.Ascent-m.Descent)/2,
	}
	d.DrawString(string(glyph))
}

// text draws a line around x, on the baseline y. It gets smaller, and then shorter, until it fits.
func (k canvas) text(s string, face *typeface, size, x, y, room float64, c color.RGBA) {
	if s == "" {
		return
	}
	d := font.Drawer{Dst: k.out, Src: image.NewUniform(c)}
	full := []rune(s)
	least := max(size*.62, 10.5)
	for {
		f, err := face.at(math.Round(size*k.u*2) / 2)
		if err != nil {
			return
		}
		d.Face = f
		wide := d.MeasureString(s)
		if float64(wide)/64 <= room*k.u || len(full) == 0 {
			d.Dot = fixed.Point26_6{X: fixed.Int26_6(x*k.u*64) - wide/2, Y: fixed.Int26_6(y * k.u * 64)}
			d.DrawString(s)
			return
		}
		if size > least {
			size = max(size-.5, least)
			continue
		}
		full = full[:len(full)-1]
		s = strings.TrimRight(string(full), " .,-") + "…"
	}
}

func (k canvas) ring(width float64, c color.RGBA) {
	inner := image.NewRGBA(k.out.Bounds())
	draw.Draw(inner, inner.Bounds(), k.out, image.Point{}, draw.Src)
	k.box(0, 0, 72, 72, 11, c)
	mask := canvas{k.Painter, image.NewRGBA(k.out.Bounds())}
	mask.box(width, width, 72-2*width, 72-2*width, 11-width/2, color.RGBA{0xff, 0xff, 0xff, 0xff})
	draw.DrawMask(k.out, k.out.Bounds(), inner, image.Point{}, mask.out, image.Point{}, draw.Over)
}

func (k canvas) rect(x, y, w, h float64) image.Rectangle {
	at := func(v float64) int { return int(math.Round(v * k.u)) }
	return image.Rect(at(x), at(y), at(x+w), at(y+h))
}

// box is a rectangle with round corners.
func (k canvas) box(x, y, w, h, round float64, c color.RGBA) {
	box(k.out, x*k.u, y*k.u, w*k.u, h*k.u, round*k.u, c)
}

func box(out *image.RGBA, x, y, w, h, round float64, c color.RGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	round = min(round, w/2, h/2)
	b := out.Bounds()
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	const curve = .5523
	l, t, rt, bt := float32(x), float32(y), float32(x+w), float32(y+h)
	q, o := float32(round), float32(round*(1-curve))
	r.MoveTo(l+q, t)
	r.LineTo(rt-q, t)
	r.CubeTo(rt-o, t, rt, t+o, rt, t+q)
	r.LineTo(rt, bt-q)
	r.CubeTo(rt, bt-o, rt-o, bt, rt-q, bt)
	r.LineTo(l+q, bt)
	r.CubeTo(l+o, bt, l, bt-o, l, bt-q)
	r.LineTo(l, t+q)
	r.CubeTo(l, t+o, l+o, t, l+q, t)
	r.ClosePath()
	r.Draw(out, b, image.NewUniform(c), image.Point{})
}

// Zone is a quarter of the strip above the dials.
type Zone struct {
	Title, Note string
	Level       float64
	HasLevel    bool
	Yellow      bool
}

// Zone draws a quarter of the strip.
func (p *Painter) Zone(z *Zone, w, h int, c *Palette) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	k := canvas{p, out}
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src)
	ink, quiet := c.Ink, c.Muted
	fw, fh := float64(w), float64(h)
	if z.Yellow {
		box(out, 4, 4, fw-8, fh-8, 14, c.Yellow)
		ink = color.RGBA{0x1a, 0x14, 0x05, 0xff}
		quiet = ink
	}
	middle := fw / 2 / p.u
	k.text(z.Title, p.bold, 15, middle, 27, (fw-20)/p.u, ink)
	if z.HasLevel {
		box(out, 16, fh*.62, fw-32, 14, 7, c.Raised)
		box(out, 16, fh*.62, (fw-32)*z.Level, 14, 7, c.Accent)
	} else {
		k.text(z.Note, p.medium, 10.5, middle, 45, (fw-16)/p.u, quiet)
	}
	return out
}
