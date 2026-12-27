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
	Place        // a line under the word: it opens a page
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
	Plain    Shape = iota
	Across         // a part of a bar
	Up             // a part of a fader
	Progress       // a part of a thin line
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
	Tint    string // the path of one that gives the accent and the color of the icon
	Part    int    // of words or progress over some keys
	Of      int
	Big     bool // the value fills the key
	Hold    float64
	Edge    Edge
	Shape   Shape
	Fill    float64    // of this key's part of the bar or fader, or of the whole progress
	Run     float64    // seconds since a long text began to run
	Bars    [4]float64 // of the place where a progress is
	Dance   float64    // how much they show
	First   bool
	Last    bool
	Graph   [Samples]uint8
	Behind  Slice // sharp, instead of the background
	Over    Slice // fades out at its edges on top of the background; a button on it is only an icon
	Under   Slice // its soft colors are the background of everything else
}

// Slice is the part of a picture behind all keys where one key is.
type Slice struct {
	Path string
	From string  // the picture before, while this one fades in
	Fade float64 // how far it is
	W, H int     // the picture is cut and scaled to this; 0 is no picture
	X, Y int     // where the key is on it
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
	walls        map[wall]*image.RGBA // nil for one that cannot be read
	tints        map[string]color.RGBA
}

// NewPainter loads the fonts.
func NewPainter(size int) (*Painter, error) {
	p := &Painter{
		size: size, u: float64(size) / 72,
		lucideAt: glyphs(lucideNames), brandAt: glyphs(brandNames), pictures: map[string]image.Image{}, walls: map[wall]*image.RGBA{},
		tints: map[string]color.RGBA{},
	}
	other := newFallback()
	for data, to := range map[*[]byte]**typeface{
		&lucideFont: &p.lucide, &brandFont: &p.brand, &mediumFont: &p.medium, &boldFont: &p.bold, &clockFont: &p.clock,
	} {
		face, err := newTypeface(*data, other)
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
	name = strings.TrimPrefix(name, "filled/")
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
	k := canvas{p, image.NewRGBA(image.Rect(0, 0, p.size, p.size)), nil}
	switch k.soft = k.softly(t.Under); {
	case t.Behind.W > 0:
		k.slice(t.Behind, c)
	case k.soft != nil:
		k.wash(k.out.Bounds(), c.Background, .45)
	default:
		draw.Draw(k.out, k.out.Bounds(), image.Black, image.Point{}, draw.Src)
	}
	onArt := k.art(t.Over)
	if t.Look == Empty {
		return k.out
	}
	if t.Tint != "" {
		own := *c
		if own.Accent = k.tint(t.Tint, c); own.Accent != c.Accent {
			own.OnAccent = c.Background
		}
		c = &own
	}
	look := t.Look
	if t.Shape != Plain {
		look = Readout
	}
	if k.soft == nil && t.Shape != Up && (look == Readout || look == Gray) {
		c = c.onBlack()
	}
	ink, quiet := c.Ink, c.Muted
	if k.soft != nil {
		quiet = mix(c.Muted, c.Ink, .5)
	}
	if t.Behind.W > 0 || onArt { // readable on any picture, in the light theme too
		ink = color.RGBA{0xff, 0xff, 0xff, 0xff}
		quiet = ink
	}
	if onArt {
		bright := *c
		bright.Ink = ink
		c = &bright
		if look == Button || look == On {
			k.shadow(func(k canvas, dark color.RGBA) { k.icon(t.Icon, 27, 36, 36, dark) })
			k.icon(t.Icon, 27, 36, 36, color.RGBA{0xd8, 0xd8, 0xd8, 0xd8})
			bare := *t
			bare.Icon, bare.Label, bare.Value, look, t = "", "", "", Readout, &bare
		} else if look == Readout && t.Shape == Plain {
			k.shadow(func(k canvas, dark color.RGBA) { k.words(t, dark, dark) })
		}
	}
	switch look {
	case Button:
		ink, quiet = k.raised(t.Under, c), c.Ink
		if t.Tint != "" {
			ink = c.Accent
		}
	case Place:
		ink = k.raised(t.Under, c)
		k.box(26, 61, 20, 3, 1.5, c.Accent)
		quiet = c.Ink
	case On:
		ink = k.lit(c.Accent, c.OnAccent, c)
		quiet = ink
	case Yellow:
		ink = k.lit(c.Yellow, color.RGBA{0x1a, 0x14, 0x05, 0xff}, c)
		quiet = ink
	case Red:
		ink = k.lit(c.Red, color.RGBA{0xff, 0xff, 0xff, 0xff}, c)
		quiet = ink
	case Gray:
		under := color.RGBA{A: 0xff}
		if k.soft == nil {
			k.box(0, 0, 72, 72, 11, c.Border)
			k.box(1.5, 1.5, 69, 69, 9.5, under)
		} else {
			under = c.Background
		}
		ink = mix(under, c.Muted, .55)
		quiet = ink
	}
	switch t.Shape {
	case Across:
		k.across(t, c)
	case Up:
		k.up(t, c)
	case Progress:
		k.progress(t, c)
	case Graph:
		k.graph(t, c)
	default:
		k.words(t, ink, quiet)
	}
	if t.Badge != "" {
		fill, on := c.Accent, c.OnAccent
		if own, ok := map[Look]color.RGBA{On: c.Accent, Yellow: c.Yellow, Red: c.Red}[t.Look]; ok {
			fill, on = ink, own
			if k.soft != nil {
				fill, on = own, color.RGBA{A: 0xff}
			}
		}
		k.box(45, 5, 21, 21, 10.5, fill)
		k.text(t.Badge, p.bold, 13, 55.5, 20.2, 17, on)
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
	out  *image.RGBA
	soft *image.RGBA // the pale colors of its place, or nil
}

// lit is the background of a key in a color that says something. It gives the color of the words.
func (k canvas) lit(c, on color.RGBA, all *Palette) color.RGBA {
	if k.soft == nil {
		k.box(0, 0, 72, 72, 11, c)
		return on
	}
	k.glass(0, 72, c, .5)
	k.ring(3, c)
	return all.Ink
}

// glass fills the round key between two heights with the soft colors under another one.
func (k canvas) glass(top, bottom float64, c color.RGBA, much float64) {
	sheet := canvas{k.Painter, image.NewRGBA(k.out.Bounds()), k.soft}
	sheet.wash(sheet.out.Bounds(), c, much)
	mask := canvas{k.Painter, image.NewRGBA(k.out.Bounds()), nil}
	mask.box(0, 0, 72, 72, 11, color.RGBA{0xff, 0xff, 0xff, 0xff})
	part := k.rect(0, top, 72, bottom-top)
	draw.DrawMask(k.out, part, sheet.out, part.Min, mask.out, part.Min, draw.Over)
}

// wash fills an area with the soft colors under another one, or with only that one.
func (k canvas) wash(area image.Rectangle, c color.RGBA, much float64) {
	if k.soft == nil {
		draw.Draw(k.out, area, image.NewUniform(c), image.Point{}, draw.Src)
		return
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			k.out.SetRGBA(x, y, mix(k.soft.RGBAAt(x, y), c, much))
		}
	}
}

// words puts the icon, the value and the label.
func (k canvas) words(t *Tile, ink, quiet color.RGBA) {
	if t.Picture != "" && k.cover(t.Picture) {
		return
	}
	switch {
	case t.Of > 1:
		k.spread(t, ink, quiet)
	case t.Big:
		if t.Behind.W > 0 {
			k.shadow(func(k canvas, dark color.RGBA) { k.text(t.Value, k.clock, 55, 36, 57, 68, dark) })
		}
		k.text(t.Value, k.clock, 55, 36, 55, 68, ink)
	case t.Icon != "" && t.Label == "" && t.Value == "":
		k.icon(t.Icon, 38, 36, 36, ink)
	case t.Icon != "":
		k.icon(t.Icon, 31, 36, 25, ink)
		k.text(t.Label, k.medium, 13, 36, 57, 62, quiet)
	case t.Label == "":
		k.text(t.Value, k.bold, 22, 36, 44, 68, ink)
	default:
		k.text(t.Value, k.bold, 22, 36, 37, 68, ink)
		k.text(t.Label, k.medium, 12.5, 36, 56, 68, quiet)
	}
}

// filled puts an icon with all that its lines enclose.
func (k canvas) filled(name string, size, x, y float64, c color.RGBA) {
	mask := image.NewRGBA(k.out.Bounds())
	canvas{k.Painter, mask, nil}.icon(name, size, x, y, color.RGBA{0xff, 0xff, 0xff, 0xff})
	outside := make([]bool, k.size*k.size)
	for next := []image.Point{{}}; len(next) > 0; {
		p := next[len(next)-1]
		next = next[:len(next)-1]
		if !p.In(mask.Rect) || outside[p.Y*k.size+p.X] || mask.RGBAAt(p.X, p.Y).A > 0x80 {
			continue
		}
		outside[p.Y*k.size+p.X] = true
		next = append(next, p.Add(image.Pt(1, 0)), p.Add(image.Pt(-1, 0)), p.Add(image.Pt(0, 1)), p.Add(image.Pt(0, -1)))
	}
	for i, out := range outside {
		edge := i < k.size || i >= len(outside)-k.size || outside[i-1] || outside[i+1] || outside[i-k.size] || outside[i+k.size]
		if !out && !edge { // the edge stays smooth
			mask.SetRGBA(i%k.size, i/k.size, color.RGBA{0xff, 0xff, 0xff, 0xff})
		}
	}
	draw.DrawMask(k.out, k.out.Bounds(), image.NewUniform(c), image.Point{}, mask, image.Point{}, draw.Over)
}

// shadow puts a soft one under what show draws: small and large again is a blur.
func (k canvas) shadow(show func(canvas, color.RGBA)) {
	sharp, small := image.NewRGBA(k.out.Bounds()), image.NewRGBA(image.Rect(0, 0, 14, 14))
	show(canvas{k.Painter, sharp, nil}, color.RGBA{A: 0xa0})
	xdraw.BiLinear.Scale(small, small.Bounds(), sharp, sharp.Bounds(), draw.Src, nil)
	xdraw.CatmullRom.Scale(k.out, k.out.Bounds(), small, small.Bounds(), draw.Over, nil)
}

func (k canvas) across(t *Tile, c *Palette) {
	left, right := 0.0, 72.0
	track := c.Raised
	if k.soft != nil {
		track = mix(c.Raised, c.Ink, .15)
	}
	if t.First {
		left = 4
		k.text(t.Label, k.medium, 13, 38, 25, 64, c.Ink)
	}
	if t.Last {
		right = 68
		k.text(t.Value, k.bold, 19, 36, 27, 64, c.Ink)
	}
	if !t.First && !t.Last {
		k.icon(t.Icon, 22, 36, 20, c.Muted)
	}
	end := left + (right-left)*t.Fill
	k.bar(left, right, t.First, t.Last, track)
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
	ink := k.raised(t.Under, c)
	fill := c.Accent
	if k.soft == nil {
		fill = mix(c.Raised, c.Accent, .45)
	}
	k.glass(72*(1-t.Fill), 72, fill, .5)
	if t.First {
		k.icon(t.Icon, 30, 36, 28, ink)
		k.text(t.Label, k.medium, 13, 36, 61, 66, c.Ink)
	} else {
		k.text(t.Value, k.bold, 20, 36, 43, 66, c.Ink)
	}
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
	fill(func(int) float32 { return float32(70 * k.u) }, mix(c.Background, c.Accent, .35))
	fill(func(i int) float32 { _, y := at(i); return y + float32(2.5*k.u) }, c.Accent)
}

// art puts a part of a picture that fades out toward the edges of the whole.
func (k canvas) art(s Slice) bool {
	img := k.cut(s, false)
	if img == nil {
		return false
	}
	half := float64(s.W) / 2
	round := .15 * float64(s.W)
	fade := func(x, y int) float64 { // by the way to the edge of a round square
		dx, dy := math.Abs(float64(x)-half)-half+round, math.Abs(float64(y)-half)-half+round
		inside := round - math.Hypot(max(dx, 0), max(dy, 0)) - min(max(dx, dy), 0)
		t := min(max(inside/(.17*float64(s.W)), 0), 1)
		return t * t * (3 - 2*t)
	}
	for y := range k.size {
		off := min(max((math.Abs(2*float64(s.Y+y)/float64(s.H)-1)-.3)/.3, 0), 1)
		dark := .15 + .35*off // more behind the words at the top and the bottom
		for x := range k.size {
			c := mix(img.RGBAAt(x, y), color.RGBA{A: 0xff}, dark)
			k.out.SetRGBA(x, y, mix(k.out.RGBAAt(x, y), c, fade(s.X+x, s.Y+y)))
		}
	}
	return true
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
	mask := canvas{k.Painter, image.NewRGBA(k.out.Bounds()), nil}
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

// wall is a picture at the size of the whole deck.
type wall struct {
	path string
	w, h int
	soft bool
}

// Load reads a picture that keys will show, because a large one takes longer than a frame of a fade.
func (p *Painter) Load(s Slice) { p.wall(wall{s.Path, s.W, s.H, true}) }

// wall cuts and scales a picture once. It is large, so only the small ones stay.
func (p *Painter) wall(name wall) *image.RGBA {
	if img, ok := p.walls[name]; ok {
		return img
	}
	if len(p.walls) >= 8 {
		clear(p.walls)
	}
	p.walls[name] = nil
	img := image.NewRGBA(image.Rect(0, 0, name.w, name.h))
	if name.soft { // small and large again is a blur
		sharp := p.wall(wall{name.path, name.w, name.h, false})
		if sharp == nil {
			return nil
		}
		few := image.NewRGBA(image.Rect(0, 0, 14, max(14*name.h/name.w, 1)))
		xdraw.CatmullRom.Scale(few, few.Bounds(), sharp, sharp.Bounds(), draw.Src, nil)
		xdraw.CatmullRom.Scale(img, img.Bounds(), few, few.Bounds(), draw.Src, nil)
		p.walls[name] = img
		return img
	}
	from, err := decode(name.path)
	if err != nil {
		return nil
	}
	b := from.Bounds()
	scale := min(float64(b.Dx())/float64(name.w), float64(b.Dy())/float64(name.h))
	w, h := int(float64(name.w)*scale), int(float64(name.h)*scale)
	cut := image.Rect(0, 0, w, h).Add(b.Min).Add(image.Pt((b.Dx()-w)/2, (b.Dy()-h)/2))
	draw.Draw(img, img.Bounds(), image.Black, image.Point{}, draw.Src)
	xdraw.CatmullRom.Scale(img, img.Bounds(), from, cut, draw.Over, nil)
	p.walls[name] = img
	return img
}

// cut is what one key shows of a picture, on its way from the picture before. It is nil when there is none to read,
// such as a video.
func (p *Painter) cut(s Slice, soft bool) *image.RGBA {
	if s.W == 0 {
		return nil
	}
	to := p.wall(wall{s.Path, s.W, s.H, soft})
	if to == nil {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, p.size, p.size))
	draw.Draw(out, out.Bounds(), to, image.Pt(s.X, s.Y), draw.Src)
	if s.From == "" {
		return out
	}
	if from := p.wall(wall{s.From, s.W, s.H, soft}); from != nil {
		for y := range p.size {
			for x := range p.size {
				out.SetRGBA(x, y, mix(from.RGBAAt(s.X+x, s.Y+y), out.RGBAAt(x, y), s.Fade))
			}
		}
	}
	return out
}

// softly is the blurred picture where a key is, a bit pale.
func (p *Painter) softly(s Slice) *image.RGBA {
	img := p.cut(s, true)
	if img == nil {
		return nil
	}
	for y := range p.size {
		for x := range p.size {
			c := img.RGBAAt(x, y)
			gray := uint8((299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000)
			img.SetRGBA(x, y, mix(c, color.RGBA{gray, gray, gray, 0xff}, .35))
		}
	}
	return img
}

// slice fills the key with its part of the picture, or with the accent when there is none to read.
func (k canvas) slice(s Slice, c *Palette) {
	img := k.cut(s, false)
	if img == nil {
		draw.Draw(k.out, k.out.Bounds(), image.NewUniform(c.Accent), image.Point{}, draw.Src)
		return
	}
	draw.Draw(k.out, k.out.Bounds(), img, image.Point{}, draw.Src)
}

// raised is the background of a button, near that of the theme. It gives the color of the icon.
func (k canvas) raised(s Slice, c *Palette) color.RGBA {
	if k.soft == nil {
		k.box(0, 0, 72, 72, 11, c.Raised)
		return c.Ink
	}
	lift := .12
	if c.light() {
		lift = .8
	}
	k.glass(0, 72, mix(c.Raised, color.RGBA{0xff, 0xff, 0xff, 0xff}, lift), .6)
	return k.strongest(s, c)
}

// strongest is the main color of a place, light enough for the dark theme and dark enough for the light one. A place
// without a color has the accent.
func (k canvas) strongest(s Slice, c *Palette) color.RGBA {
	img := k.cut(s, false)
	var sum [3]float64
	var all float64
	for y := 0; y < k.size; y += 3 {
		for x := 0; x < k.size; x += 3 {
			p := img.RGBAAt(x, y)
			chroma := float64(max(p.R, p.G, p.B) - min(p.R, p.G, p.B))
			weight := chroma * chroma
			all += weight
			for i, v := range []uint8{p.R, p.G, p.B} {
				sum[i] += weight * float64(v)
			}
		}
	}
	found := c.Accent
	if n := float64((k.size + 2) / 3); all/(n*n) > 30*30 {
		found = color.RGBA{uint8(sum[0] / all), uint8(sum[1] / all), uint8(sum[2] / all), 0xff}
	}
	return lively(found, c, .22)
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
	if name, ok := strings.CutPrefix(name, "filled/"); ok {
		k.filled(name, size, x, y, c)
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
	mask := canvas{k.Painter, image.NewRGBA(k.out.Bounds()), nil}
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
	k := canvas{p, out, nil}
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src)
	c = c.onBlack()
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
