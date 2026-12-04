package canvas

import (
	"image"
	"image/color"
	"sort"
	"strings"
	"unicode"
)

// Font draws text into an image.
type Font interface {
	// Width is the width of s in pixels.
	Width(s string) int
	// Height is the height of a line: the tallest glyph, without spacing.
	Height() int
	// Draw draws s with its top left corner at (x, y).
	Draw(dst *image.RGBA, x, y int, s string, c color.Color)
}

// FontInfo describes a font for people.
type FontInfo struct {
	Name   string `json:"name"`
	Width  int    `json:"width"`  // of a character in the fixed font
	Height int    `json:"height"` // of a line
	Bold   bool   `json:"bold,omitempty"`
}

var bitmapFonts = bdfFonts()

// fontFor returns a font by name: "small" (3x5, upper case), "medium" (the
// same as 7x13), or one of the X11 fonts: "4x6", "5x7", ... "10x20", bold
// ones with a B ("7x13B"). variable makes characters as wide as their
// pixels instead of a fixed cell.
func fontFor(name string, variable bool) (Font, bool) {
	switch name {
	case "", "small":
		return pixelFont{glyphs: small, height: 5, trim: variable}, true
	case "medium":
		name = "7x13"
	}
	for n, f := range bitmapFonts {
		if strings.EqualFold(n, name) {
			return bdfFace{f: f, variable: variable}, true
		}
	}
	return nil, false
}

// Fonts lists the fonts, smallest first.
func Fonts() []FontInfo {
	list := []FontInfo{{Name: "small", Width: 3, Height: 5}}
	for n, f := range bitmapFonts {
		list = append(list, FontInfo{Name: n, Width: f.cell, Height: f.ascent + f.descent, Bold: strings.HasSuffix(n, "B")})
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Height != b.Height {
			return a.Height < b.Height
		}
		if a.Width != b.Width {
			return a.Width < b.Width
		}
		return !a.Bold && b.Bold
	})
	return list
}

// small is a 3x5 pixel font for 16x16 and 32x32 panels (8 characters per
// line on 32 pixels). Lower case letters are drawn as upper case.
var small = map[rune][]string{
	' ':  {"...", "...", "...", "...", "..."},
	'0':  {"###", "#.#", "#.#", "#.#", "###"},
	'1':  {".#.", "##.", ".#.", ".#.", "###"},
	'2':  {"###", "..#", "###", "#..", "###"},
	'3':  {"###", "..#", ".##", "..#", "###"},
	'4':  {"#.#", "#.#", "###", "..#", "..#"},
	'5':  {"###", "#..", "###", "..#", "###"},
	'6':  {"###", "#..", "###", "#.#", "###"},
	'7':  {"###", "..#", "..#", ".#.", ".#."},
	'8':  {"###", "#.#", "###", "#.#", "###"},
	'9':  {"###", "#.#", "###", "..#", "###"},
	'A':  {".#.", "#.#", "###", "#.#", "#.#"},
	'B':  {"##.", "#.#", "##.", "#.#", "##."},
	'C':  {".##", "#..", "#..", "#..", ".##"},
	'D':  {"##.", "#.#", "#.#", "#.#", "##."},
	'E':  {"###", "#..", "##.", "#..", "###"},
	'F':  {"###", "#..", "##.", "#..", "#.."},
	'G':  {".##", "#..", "#.#", "#.#", ".##"},
	'H':  {"#.#", "#.#", "###", "#.#", "#.#"},
	'I':  {"###", ".#.", ".#.", ".#.", "###"},
	'J':  {"..#", "..#", "..#", "#.#", ".#."},
	'K':  {"#.#", "#.#", "##.", "#.#", "#.#"},
	'L':  {"#..", "#..", "#..", "#..", "###"},
	'M':  {"#.#", "###", "###", "#.#", "#.#"},
	'N':  {"#.#", "###", "###", "###", "#.#"},
	'O':  {".#.", "#.#", "#.#", "#.#", ".#."},
	'P':  {"##.", "#.#", "##.", "#..", "#.."},
	'Q':  {".#.", "#.#", "#.#", "###", ".##"},
	'R':  {"##.", "#.#", "###", "##.", "#.#"},
	'S':  {".##", "#..", ".#.", "..#", "##."},
	'T':  {"###", ".#.", ".#.", ".#.", ".#."},
	'U':  {"#.#", "#.#", "#.#", "#.#", ".##"},
	'V':  {"#.#", "#.#", "#.#", ".#.", ".#."},
	'W':  {"#.#", "#.#", "###", "###", "#.#"},
	'X':  {"#.#", "#.#", ".#.", "#.#", "#.#"},
	'Y':  {"#.#", "#.#", ".#.", ".#.", ".#."},
	'Z':  {"###", "..#", ".#.", "#..", "###"},
	':':  {".", "#", ".", "#", "."},
	'.':  {".", ".", ".", ".", "#"},
	',':  {".", ".", ".", "#", "#"},
	'!':  {"#", "#", "#", ".", "#"},
	'\'': {"#", "#", ".", ".", "."},
	'-':  {"...", "...", "###", "...", "..."},
	'+':  {"...", ".#.", "###", ".#.", "..."},
	'=':  {"...", "###", "...", "###", "..."},
	'_':  {"...", "...", "...", "...", "###"},
	'*':  {"#.#", ".#.", "#.#", "...", "..."},
	'?':  {"###", "..#", ".#.", "...", ".#."},
	'/':  {"..#", "..#", ".#.", "#..", "#.."},
	'%':  {"#.#", "..#", ".#.", "#..", "#.#"},
	'#':  {"#.#", "###", "#.#", "###", "#.#"},
	'<':  {"..#", ".#.", "#..", ".#.", "..#"},
	'>':  {"#..", ".#.", "..#", ".#.", "#.."},
	'(':  {".#", "#.", "#.", "#.", ".#"},
	')':  {"#.", ".#", ".#", ".#", "#."},
	'°':  {"###", "#.#", "###", "...", "..."},
	'Ä':  {"#.#", ".#.", "#.#", "###", "#.#"},
	'Ö':  {"#.#", ".#.", "#.#", "#.#", ".#."},
	'Ü':  {"#.#", "...", "#.#", "#.#", ".##"},
	'ß':  {".#.", "#.#", "##.", "#.#", "##."},
	'ẞ':  {".#.", "#.#", "##.", "#.#", "##."},
}

// pixelFont is a bitmap font from strings ('#' is a pixel), one pixel
// between characters.
type pixelFont struct {
	glyphs map[rune][]string
	height int
	trim   bool // variable width: without empty columns
}

func (f pixelFont) glyph(r rune) []string {
	g, ok := f.glyphs[r]
	if !ok {
		g, ok = f.glyphs[unicode.ToUpper(r)]
	}
	if !ok {
		g = f.glyphs['?']
	}
	if f.trim {
		g = trimColumns(g)
	}
	return g
}

// trimColumns removes empty columns on both sides of a glyph; an empty
// glyph (space) keeps one.
func trimColumns(g []string) []string {
	l, r := len(g[0]), -1
	for _, row := range g {
		for x, px := range row {
			if px == '#' {
				l, r = min(l, x), max(r, x)
			}
		}
	}
	if r < 0 {
		l, r = 0, 0
	}
	out := make([]string, len(g))
	for i, row := range g {
		out[i] = row[l : r+1]
	}
	return out
}

func (f pixelFont) Width(s string) int {
	w := 0
	for i, r := range []rune(s) {
		if i > 0 {
			w++
		}
		w += len(f.glyph(r)[0])
	}
	return w
}

func (f pixelFont) Height() int { return f.height }

func (f pixelFont) Draw(dst *image.RGBA, x, y int, s string, c color.Color) {
	for _, r := range s {
		g := f.glyph(r)
		for gy, row := range g {
			for gx, px := range row {
				if px == '#' {
					dst.Set(x+gx, y+gy, c)
				}
			}
		}
		x += len(g[0]) + 1
	}
}
