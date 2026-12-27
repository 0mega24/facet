package draw

import (
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// fallback has the characters that the fonts of the deck do not have, such as Japanese, Chinese and Korean ones. They
// come from the font in FACET_FONT, and else from the fonts of the desktop.
type fallback struct {
	faces []*typeface
	tried map[string]bool
	has   map[rune]*typeface // nil for one that no font has
	buf   sfnt.Buffer
}

func newFallback() *fallback {
	return &fallback{tried: map[string]bool{}, has: map[rune]*typeface{}}
}

func (f *fallback) find(r rune) *typeface {
	if t, ok := f.has[r]; ok {
		return t
	}
	f.has[r] = nil
	look := func(from int) bool {
		for _, t := range f.faces[from:] {
			if n, err := t.font.GlyphIndex(&f.buf, r); err == nil && n != 0 {
				if _, err := t.font.LoadGlyph(&f.buf, n, fixed.I(16), nil); err == nil {
					f.has[r] = t
					return true
				}
			}
		}
		return false
	}
	if look(0) {
		return f.has[r]
	}
	for _, list := range []func() []string{
		func() []string { return []string{os.Getenv("FACET_FONT")} },
		func() []string { return fontsWith(r) },
	} {
		for _, path := range list() {
			from := len(f.faces)
			f.open(path)
			if look(from) {
				return f.has[r]
			}
		}
	}
	return nil
}

// open reads a font once. The file stays open: a font with all these characters is large.
func (f *fallback) open(path string) {
	if path == "" || f.tried[path] {
		return
	}
	f.tried[path] = true
	file, err := os.Open(path)
	if err != nil {
		return
	}
	all, err := opentype.ParseCollectionReaderAt(file)
	if err == nil {
		if one, err := all.Font(0); err == nil {
			f.faces = append(f.faces, &typeface{font: one, sizes: map[float64]font.Face{}})
			return
		}
	}
	_ = file.Close()
}

// fontsWith asks fontconfig. A font of pixels comes last.
func fontsWith(r rune) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "fc-list", fmt.Sprintf(":charset=%x", r), "-f", "%{file}\n").Output()
	if err != nil {
		return nil
	}
	all := strings.Fields(string(out))
	slices.SortStableFunc(all, func(a, b string) int {
		last := func(s string) int { return strings.Count(strings.ToLower(s), "unifont") }
		return last(a) - last(b)
	})
	return all
}

// mixed is a face that takes the characters it does not have from the fallback. One that no font has is left out.
type mixed struct {
	font.Face
	own  *typeface
	size float64
}

func (m *mixed) pick(r rune) font.Face {
	if n, err := m.own.font.GlyphIndex(&m.own.other.buf, r); err == nil && n != 0 {
		return m.Face
	}
	if t := m.own.other.find(r); t != nil {
		if face, err := t.at(m.size); err == nil {
			return face
		}
	}
	return nil
}

// Glyph is part of font.Face.
func (m *mixed) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	if face := m.pick(r); face != nil {
		return face.Glyph(dot, r)
	}
	return image.Rectangle{}, nil, image.Point{}, 0, false
}

// GlyphBounds is part of font.Face.
func (m *mixed) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	if face := m.pick(r); face != nil {
		return face.GlyphBounds(r)
	}
	return fixed.Rectangle26_6{}, 0, false
}

// GlyphAdvance is part of font.Face.
func (m *mixed) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	if face := m.pick(r); face != nil {
		return face.GlyphAdvance(r)
	}
	return 0, false
}
