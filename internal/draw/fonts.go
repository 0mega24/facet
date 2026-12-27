package draw

import (
	_ "embed" // the fonts
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// The fonts and where they come from: lucide-static 1.96.0, simple-icons-font 16.41.0, geist-font 1.9.2,
// 0xProto 2.502.
var (
	//go:embed fonts/lucide.ttf
	lucideFont []byte
	//go:embed fonts/lucide.txt
	lucideNames string
	//go:embed fonts/SimpleIcons.ttf
	brandFont []byte
	//go:embed fonts/simple.txt
	brandNames string
	//go:embed fonts/Geist-Medium.ttf
	mediumFont []byte
	//go:embed fonts/Geist-SemiBold.ttf
	boldFont []byte
	//go:embed fonts/0xProto-Bold.otf
	clockFont []byte
)

// typeface is one font at the sizes that were asked for.
type typeface struct {
	font  *opentype.Font
	sizes map[float64]font.Face
	other *fallback // nil for one that is itself the other
}

func newTypeface(data []byte, other *fallback) (*typeface, error) {
	f, err := opentype.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse a font: %w", err)
	}
	return &typeface{f, map[float64]font.Face{}, other}, nil
}

func (t *typeface) at(size float64) (font.Face, error) {
	if face := t.sizes[size]; face != nil {
		return face, nil
	}
	face, err := opentype.NewFace(t.font, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, fmt.Errorf("a font of %g pixels: %w", size, err)
	}
	if t.other != nil {
		face = &mixed{face, t, size}
	}
	t.sizes[size] = face
	return face, nil
}

// glyphs maps the names of icons to characters of their font.
func glyphs(table string) map[string]rune {
	all := map[string]rune{}
	for line := range strings.Lines(table) {
		name, code, _ := strings.Cut(strings.TrimSpace(line), " ")
		if r, err := strconv.ParseInt(code, 16, 32); err == nil {
			all[name] = rune(r)
		}
	}
	return all
}
