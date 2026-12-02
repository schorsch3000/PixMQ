package render

import (
	"image"
	"image/color"
	"sort"
)

// Palette picks at most n colours for the frames: all colours if there are
// few enough, otherwise a median cut.
func Palette(frames []*image.RGBA, n int) color.Palette {
	counts := map[color.RGBA]int{}
	for _, img := range frames {
		for i := 0; i+3 < len(img.Pix); i += 4 {
			counts[color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], 255}]++
		}
	}
	if len(counts) <= n {
		pal := make(color.Palette, 0, len(counts))
		for c := range counts {
			pal = append(pal, c)
		}
		sort.Slice(pal, func(i, j int) bool { return less(pal[i].(color.RGBA), pal[j].(color.RGBA)) })
		return pal
	}

	// sorted, so that the same frames always give the same palette (map
	// order is random; an unchanged GIF must encode to the same bytes)
	all := make([]weighted, 0, len(counts))
	for c, w := range counts {
		all = append(all, weighted{c, w})
	}
	sort.Slice(all, func(i, j int) bool { return less(all[i].c, all[j].c) })
	boxes := []box{newBox(all)}
	for len(boxes) < n {
		// split the box with the widest channel range, weighted by pixels
		best, bestScore := -1, 0
		for i, b := range boxes {
			if len(b.colors) < 2 {
				continue
			}
			if s := b.spread() * b.pixels; s > bestScore {
				best, bestScore = i, s
			}
		}
		if best < 0 {
			break
		}
		a, b := boxes[best].split()
		boxes[best] = a
		boxes = append(boxes, b)
	}
	pal := make(color.Palette, len(boxes))
	for i, b := range boxes {
		pal[i] = b.mean()
	}
	return pal
}

func less(a, b color.RGBA) bool {
	if a.R != b.R {
		return a.R < b.R
	}
	if a.G != b.G {
		return a.G < b.G
	}
	return a.B < b.B
}

type weighted struct {
	c color.RGBA
	w int
}

type box struct {
	colors   []weighted
	pixels   int
	min, max [3]uint8
}

func newBox(colors []weighted) box {
	b := box{colors: colors, min: [3]uint8{255, 255, 255}}
	for _, c := range colors {
		b.pixels += c.w
		for ch, v := range channels(c.c) {
			b.min[ch] = min(b.min[ch], v)
			b.max[ch] = max(b.max[ch], v)
		}
	}
	return b
}

func channels(c color.RGBA) [3]uint8 { return [3]uint8{c.R, c.G, c.B} }

func (b box) widest() int {
	ch := 0
	for i := 1; i < 3; i++ {
		if int(b.max[i])-int(b.min[i]) > int(b.max[ch])-int(b.min[ch]) {
			ch = i
		}
	}
	return ch
}

func (b box) spread() int {
	ch := b.widest()
	return int(b.max[ch]) - int(b.min[ch])
}

// split cuts the box at the pixel median of its widest channel.
func (b box) split() (box, box) {
	ch := b.widest()
	sort.SliceStable(b.colors, func(i, j int) bool { return channels(b.colors[i].c)[ch] < channels(b.colors[j].c)[ch] })
	half, sum, cut := b.pixels/2, 0, 1
	for i, c := range b.colors {
		sum += c.w
		if sum >= half {
			cut = min(max(i+1, 1), len(b.colors)-1)
			break
		}
	}
	return newBox(b.colors[:cut]), newBox(b.colors[cut:])
}

func (b box) mean() color.RGBA {
	var r, g, bl, n int
	for _, c := range b.colors {
		r += int(c.c.R) * c.w
		g += int(c.c.G) * c.w
		bl += int(c.c.B) * c.w
		n += c.w
	}
	return color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 255}
}
