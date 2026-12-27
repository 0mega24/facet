package draw

import (
	"fmt"
	"image/color"
	"math"
)

// Palette is every color of the deck.
type Palette struct {
	Background, Raised, Ink, Muted, Accent, OnAccent, Border, Red, Yellow color.RGBA
}

// DefaultPalette is for a desktop that gives no colors.
func DefaultPalette() Palette {
	return Palette{
		Background: color.RGBA{0x13, 0x11, 0x1b, 0xff}, Raised: color.RGBA{0x2a, 0x26, 0x37, 0xff},
		Ink: color.RGBA{0xe9, 0xe8, 0xed, 0xff}, Muted: color.RGBA{0xac, 0xa6, 0xbf, 0xff},
		Accent: color.RGBA{0xfb, 0xb6, 0xb9, 0xff}, OnAccent: color.RGBA{0x26, 0x08, 0x0a, 0xff},
		Border: color.RGBA{0x3a, 0x34, 0x49, 0xff},
		Red:    color.RGBA{0xc9, 0x18, 0x4a, 0xff}, Yellow: color.RGBA{0xec, 0xd3, 0x9a, 0xff},
	}
}

// With gives the palette with the colors of a table, such as {"accent": "#5c89bd"}. A name that the deck does not use
// changes nothing. #aarrggbb is a color over the background.
func (p Palette) With(table map[string]any) (Palette, error) {
	fields := []struct {
		name string
		to   *color.RGBA
	}{
		{"background", &p.Background},
		{"raised", &p.Raised},
		{"foreground", &p.Ink},
		{"muted", &p.Muted},
		{"accent", &p.Accent},
		{"onAccent", &p.OnAccent},
		{"border", &p.Border},
		{"alert", &p.Red},
		{"yellow", &p.Yellow},
	}
	for _, f := range fields {
		text, ok := table[f.name].(string)
		if !ok {
			continue
		}
		c, err := parse(text, p.Background)
		if err != nil {
			return p, fmt.Errorf("color %s: %w", f.name, err)
		}
		*f.to = c
	}
	return p, nil
}

func parse(text string, under color.RGBA) (color.RGBA, error) {
	alpha, c := uint8(0xff), color.RGBA{A: 0xff}
	var err error
	if len(text) == 9 {
		_, err = fmt.Sscanf(text, "#%02x%02x%02x%02x", &alpha, &c.R, &c.G, &c.B)
	} else {
		_, err = fmt.Sscanf(text, "#%02x%02x%02x", &c.R, &c.G, &c.B)
	}
	if err != nil || len(text) != 7 && len(text) != 9 {
		return c, fmt.Errorf("%q is not #rrggbb or #aarrggbb", text)
	}
	return mix(under, c, float64(alpha)/255), nil
}

func (p *Palette) light() bool { return p.Ink.G < 0x80 }

// onBlack is the palette for a key without a background: a light theme has dark words.
func (p *Palette) onBlack() *Palette {
	if !p.light() {
		return p
	}
	usual, dark := DefaultPalette(), *p
	dark.Ink, dark.Muted, dark.Raised, dark.Border = usual.Ink, usual.Muted, usual.Raised, usual.Border
	return &dark
}

// Mix is the palette on its way to another one.
func (p Palette) Mix(to Palette, t float64) Palette {
	return Palette{
		mix(p.Background, to.Background, t), mix(p.Raised, to.Raised, t), mix(p.Ink, to.Ink, t),
		mix(p.Muted, to.Muted, t), mix(p.Accent, to.Accent, t), mix(p.OnAccent, to.OnAccent, t),
		mix(p.Border, to.Border, t), mix(p.Red, to.Red, t), mix(p.Yellow, to.Yellow, t),
	}
}

func mix(from, to color.RGBA, t float64) color.RGBA {
	part := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + t*(float64(b)-float64(a)))) }
	return color.RGBA{part(from.R, to.R), part(from.G, to.G), part(from.B, to.B), 0xff}
}
