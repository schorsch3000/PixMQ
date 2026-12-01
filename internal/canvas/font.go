package canvas

import (
	"image"
	"image/color"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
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

// Fonts by name, as used in draw operations.
var fonts = map[string]Font{
	"small":  pixelFont{glyphs: small, height: 5},
	"medium": basicFont{face: basicfont.Face7x13},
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
}

// pixelFont is a bitmap font from strings ('#' is a pixel), one pixel
// between characters.
type pixelFont struct {
	glyphs map[rune][]string
	height int
}

func (f pixelFont) glyph(r rune) []string {
	if g, ok := f.glyphs[unicode.ToUpper(r)]; ok {
		return g
	}
	return f.glyphs['?']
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

// basicFont adapts a font.Face without anti-aliasing (basicfont).
type basicFont struct {
	face *basicfont.Face
}

func (f basicFont) Width(s string) int {
	return font.MeasureString(f.face, s).Ceil()
}

func (f basicFont) Height() int { return f.face.Ascent + f.face.Descent }

func (f basicFont) Draw(dst *image.RGBA, x, y int, s string, c color.Color) {
	d := font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(c),
		Face: f.face,
		Dot:  fixed.P(x, y+f.face.Ascent),
	}
	d.DrawString(strings.ToValidUTF8(s, "?"))
}
