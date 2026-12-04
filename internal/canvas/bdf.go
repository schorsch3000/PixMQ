package canvas

import (
	"bufio"
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
)

// The X11 misc-fixed fonts in fonts/ (public domain), cut down to Latin-1
// and a few symbols.
//
//go:embed fonts/*.bdf
var bdfFiles embed.FS

// glyph is one character of a bitmap font.
type glyph struct {
	advance int      // DWIDTH: the cell width of the fixed font
	x, y    int      // offset of the bitmap from the origin (y up)
	w, h    int      // bitmap size
	rows    []uint32 // bit 31 is the left pixel
	inkL    int      // first and last column with a pixel, -1 if none
	inkR    int
}

// bitmapFont is a font from a BDF file.
type bitmapFont struct {
	glyphs  map[rune]*glyph
	ascent  int
	descent int
	cell    int // the widest advance: one character of the fixed font
}

// loadBDF reads a BDF font.
func loadBDF(data []byte) (*bitmapFont, error) {
	f := &bitmapFont{glyphs: map[rune]*glyph{}}
	sc := bufio.NewScanner(bytes.NewReader(data))
	var g *glyph
	var enc rune
	inBitmap := false
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		num := func(i int) int {
			if i >= len(fields) {
				return 0
			}
			n, _ := strconv.Atoi(fields[i])
			return n
		}
		switch {
		case inBitmap && fields[0] == "ENDCHAR":
			inBitmap = false
			if enc >= 0 {
				g.inkL, g.inkR = ink(g)
				f.glyphs[enc] = g
				f.cell = max(f.cell, g.advance)
			}
		case inBitmap:
			v, err := strconv.ParseUint(fields[0], 16, 32)
			if err != nil {
				return nil, fmt.Errorf("bitmap row %q: %w", fields[0], err)
			}
			g.rows = append(g.rows, uint32(v)<<(32-4*len(fields[0])))
		case fields[0] == "FONT_ASCENT":
			f.ascent = num(1)
		case fields[0] == "FONT_DESCENT":
			f.descent = num(1)
		case fields[0] == "STARTCHAR":
			g = &glyph{}
		case fields[0] == "ENCODING":
			enc = rune(num(1))
		case fields[0] == "DWIDTH":
			g.advance = num(1)
		case fields[0] == "BBX":
			g.w, g.h, g.x, g.y = num(1), num(2), num(3), num(4)
		case fields[0] == "BITMAP":
			inBitmap = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(f.glyphs) == 0 || f.ascent+f.descent == 0 {
		return nil, fmt.Errorf("not a BDF font")
	}
	return f, nil
}

// ink finds the columns of a glyph that have pixels, in cell coordinates.
func ink(g *glyph) (int, int) {
	var all uint32
	for _, r := range g.rows {
		all |= r
	}
	if all == 0 {
		return -1, -1
	}
	l, r := 0, 31
	for all&(1<<(31-l)) == 0 {
		l++
	}
	for all&(1<<(31-r)) == 0 {
		r--
	}
	return g.x + l, g.x + r
}

// bdfFace draws a bitmapFont with fixed or variable width.
type bdfFace struct {
	f        *bitmapFont
	variable bool
}

func (b bdfFace) glyph(r rune) *glyph {
	if g := b.f.glyphs[r]; g != nil {
		return g
	}
	return b.f.glyphs['?']
}

// advance is how far a character moves the pen. Variable width: its
// pixels and one column of space; a space is half a cell.
func (b bdfFace) advance(g *glyph) int {
	if !b.variable {
		return g.advance
	}
	if g.inkL < 0 {
		return max(b.f.cell/2, 2)
	}
	return g.inkR - g.inkL + 2
}

func (b bdfFace) Width(s string) int {
	w := 0
	for _, r := range s {
		if g := b.glyph(r); g != nil {
			w += b.advance(g)
		}
	}
	if b.variable && w > 0 {
		w-- // no space after the last character
	}
	return w
}

func (b bdfFace) Height() int { return b.f.ascent + b.f.descent }

func (b bdfFace) Draw(dst *image.RGBA, x, y int, s string, c color.Color) {
	baseline := y + b.f.ascent
	for _, r := range s {
		g := b.glyph(r)
		if g == nil {
			continue
		}
		left := x + g.x
		if b.variable && g.inkL >= 0 {
			left = x + g.x - g.inkL // the first pixel column at x
		}
		top := baseline - g.y - g.h
		for row, bits := range g.rows {
			for col := 0; col < g.w; col++ {
				if bits&(1<<(31-col)) != 0 {
					px, py := left+col, top+row
					if image.Pt(px, py).In(dst.Rect) {
						dst.Set(px, py, c)
					}
				}
			}
		}
		x += b.advance(g)
	}
}

// bdfFonts are the fonts of fonts/, by name: "5x7", "7x13B" (bold).
func bdfFonts() map[string]*bitmapFont {
	out := map[string]*bitmapFont{}
	entries, _ := bdfFiles.ReadDir("fonts")
	for _, e := range entries {
		data, err := bdfFiles.ReadFile("fonts/" + e.Name())
		if err != nil {
			continue
		}
		f, err := loadBDF(data)
		if err != nil {
			panic(fmt.Sprintf("font %s: %v", e.Name(), err))
		}
		out[strings.TrimSuffix(e.Name(), ".bdf")] = f
	}
	return out
}
