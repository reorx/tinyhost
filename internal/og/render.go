package og

import (
	"cmp"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

//go:embed fonts/gb2312.ttf
var chinese []byte

type typeface struct {
	source *sfnt.Font
	face   font.Face
}

type pair [2]typeface

type faces struct {
	brand, title, desc, path, badge pair
	poster, compact, posterDesc     pair
	initial, iconTitle, iconDesc    pair
}

func (f *faces) load() error {
	cjk, err := opentype.Parse(chinese)
	if err != nil {
		return err
	}
	for _, spec := range []struct {
		p    *pair
		data []byte
		size float64
	}{
		{&f.brand, gobold.TTF, 32},
		{&f.title, gobold.TTF, 54},
		{&f.desc, goregular.TTF, 28},
		{&f.path, gomono.TTF, 22},
		{&f.badge, gobold.TTF, 21},
		{&f.poster, gobold.TTF, 128},
		{&f.compact, gobold.TTF, 88},
		{&f.posterDesc, gobold.TTF, 34},
		{&f.initial, gobold.TTF, 170},
		{&f.iconTitle, gobold.TTF, 68},
		{&f.iconDesc, gobold.TTF, 30},
	} {
		latin, err := opentype.Parse(spec.data)
		if err != nil {
			return err
		}
		for i, source := range []*sfnt.Font{latin, cjk} {
			face, err := opentype.NewFace(source, &opentype.FaceOptions{Size: spec.size, DPI: 72})
			if err != nil {
				return err
			}
			spec.p[i] = typeface{source, face}
		}
	}
	return nil
}

type glyph struct {
	ch      rune
	face    font.Face
	advance fixed.Int26_6
}

type line []glyph

func (p pair) glyphs(s string) line {
	var result line
	var buf sfnt.Buffer
	for _, ch := range s {
		for _, f := range p {
			id, err := f.source.GlyphIndex(&buf, ch)
			if err != nil || id == 0 {
				continue
			}
			if a, ok := f.face.GlyphAdvance(ch); ok {
				result = append(result, glyph{ch, f.face, a})
				break
			}
		}
	}
	return result.trim()
}

func (l line) trim() line {
	for len(l) > 0 && unicode.IsSpace(l[0].ch) {
		l = l[1:]
	}
	for len(l) > 0 && unicode.IsSpace(l[len(l)-1].ch) {
		l = l[:len(l)-1]
	}
	return l
}

func (l line) width() fixed.Int26_6 {
	var w fixed.Int26_6
	for _, g := range l {
		w += g.advance
	}
	return w
}

func (l line) draw(dst draw.Image, x, y int, ink *image.Uniform) {
	d := font.Drawer{Dst: dst, Src: ink, Dot: fixed.P(x, y)}
	for _, g := range l {
		d.Face = g.face
		d.DrawString(string(g.ch))
	}
}

func closing(ch rune) bool {
	return strings.ContainsRune("，。、：；！？）》」』”’…】〕〉,.!?:;)>]}\"'", ch)
}

// Prefer word boundaries, but allow breaking inside a long word. Only
// consider positions before visible, non-closing characters so that trimming
// whitespace cannot expose a punctuation mark on the next line.
func breakAt(l line, n int) int {
	fallback := 0
	for i := n; i > 0; i-- {
		if unicode.IsSpace(l[i].ch) || closing(l[i].ch) {
			continue
		}
		if fallback == 0 {
			fallback = i
		}
		prev := l[i-1].ch
		if unicode.IsSpace(prev) || unicode.Is(unicode.Han, prev) || prev == '-' || prev == '/' || closing(prev) {
			return i
		}
	}
	return fallback
}

func (p pair) wrap(s string, width, rows int) []line {
	var lines []line
	left := p.glyphs(s)
	for len(left) > 0 && len(lines) < rows {
		var w fixed.Int26_6
		n := 0
		for n < len(left) && w+left[n].advance <= fixed.I(width) {
			w += left[n].advance
			n++
		}
		if n == len(left) {
			return append(lines, left)
		}
		if len(lines)+1 < rows {
			next := n
			for next < len(left) && unicode.IsSpace(left[next].ch) {
				next++
			}
			if cut := breakAt(left, next); cut > 0 {
				lines = append(lines, left[:cut].trim())
				left = left[cut:]
				continue
			}
		}
		// Last row, or a punctuation run that cannot fit even on a fresh line.
		dots := p.glyphs("…")
		for n > 0 && w+dots.width() > fixed.I(width) {
			n--
			w -= left[n].advance
		}
		if n > 0 {
			lines = append(lines, append(left[:n].trim(), dots...))
		}
		break
	}
	return lines
}

func (p pair) wrapTitle(c Card, width, rows int) []line {
	if lines := p.wrap(clean(c.Title, 200), width, rows); len(lines) != 0 {
		return lines
	}
	ascii := strings.Map(func(ch rune) rune {
		if ch >= 32 && ch < 127 {
			return ch
		}
		return -1
	}, c.DisplayURL)
	return p.wrap(cmp.Or(strings.TrimSpace(ascii), "tinyhost"), width, rows)
}

func rgb(n uint32) color.RGBA {
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}
}

func ink(n uint32) *image.Uniform {
	return image.NewUniform(rgb(n))
}

func box(dst draw.Image, rect image.Rectangle, radius int, fill *image.Uniform) {
	if radius == 0 {
		draw.Draw(dst, rect, fill, image.Point{}, draw.Src)
		return
	}
	z := vector.NewRasterizer(rect.Dx(), rect.Dy())
	w, h, r := float32(rect.Dx()), float32(rect.Dy()), float32(radius)
	k := r * 0.552285
	z.MoveTo(r, 0)
	z.LineTo(w-r, 0)
	z.CubeTo(w-r+k, 0, w, r-k, w, r)
	z.LineTo(w, h-r)
	z.CubeTo(w, h-r+k, w-r+k, h, w-r, h)
	z.LineTo(r, h)
	z.CubeTo(r-k, h, 0, h-r+k, 0, h-r)
	z.LineTo(0, r)
	z.CubeTo(0, r-k, r-k, 0, r, 0)
	z.ClosePath()
	z.Draw(dst, rect, fill, image.Point{})
}

func (r *Renderer) drawDefault(c Card) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, CardWidth, CardHeight))
	dark, border := ink(0x1c1b18), ink(0xe2dfd6)
	box(dst, dst.Bounds(), 0, ink(0xf6f5f1))
	box(dst, image.Rect(0, 0, CardWidth, 6), 0, ink(0x1f7a4d))
	box(dst, dst.Bounds().Inset(48), 24, border)
	box(dst, dst.Bounds().Inset(49), 23, ink(0xffffff))
	box(dst, image.Rect(104, 100, 146, 142), 11, dark)
	box(dst, image.Rect(114, 120, 127, 133), 3, ink(0x4cc38a))
	f := &r.fonts
	for _, l := range f.brand.wrap(cmp.Or(c.SiteName, "tinyhost"), 600, 1) {
		l.draw(dst, 160, 132, dark)
	}
	for _, l := range f.badge.wrap(c.Badge, 240, 1) {
		x := 1096 - l.width().Ceil() - 36
		box(dst, image.Rect(x, 100, 1096, 142), 21, ink(0xe2f1e7))
		l.draw(dst, x+18, 128, ink(0x17633e))
	}

	const width = 992
	title := f.title.wrapTitle(c, width, 2)
	desc := f.desc.wrap(clean(c.Description, 300), width, 2)
	y := 324 - (len(title)-1)*35 - len(desc)*21
	for _, l := range title {
		l.draw(dst, 104, y, dark)
		y += 70
	}
	for _, l := range desc {
		l.draw(dst, 104, y-6, ink(0x57534b))
		y += 40
	}
	box(dst, image.Rect(104, 476, 1096, 477), 0, border)
	for _, l := range f.path.wrap(c.DisplayURL, width, 1) {
		l.draw(dst, 104, 534, ink(0x6f6a60))
	}
	return dst
}
