package og

import (
	"bytes"
	"hash/fnv"
	"image"
	"image/color"
	"io"
	"strconv"
	"unicode"

	"golang.org/x/image/draw"
)

var palette = [...]uint32{0xdcebe1, 0xdbe6f3, 0xf4e3d3, 0xe8e0f1, 0xf3e6b8, 0xf0dcdc}

func (c Card) accent() color.RGBA {
	if theme := normalizeTheme(c.Accent); theme != "" {
		n, _ := strconv.ParseUint(theme[1:], 16, 24)
		return rgb(uint32(n))
	}
	h := fnv.New32a()
	h.Write([]byte(c.Seed))
	return rgb(palette[h.Sum32()%uint32(len(palette))])
}

func light(bg color.RGBA) bool {
	return 0.2126*float64(bg.R)+0.7152*float64(bg.G)+0.0722*float64(bg.B) > 127.5
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	blend := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	return color.RGBA{blend(a.R, b.R), blend(a.G, b.G), blend(a.B, b.B), 255}
}

func canvas(bg color.RGBA) (dst *image.RGBA, strong, soft *image.Uniform) {
	dst = image.NewRGBA(image.Rect(0, 0, CardWidth, CardHeight))
	box(dst, dst.Bounds(), 0, image.NewUniform(bg))
	fg, tint := rgb(0xffffff), 0.22
	if light(bg) {
		fg, tint = rgb(0x1c1b18), 0.28
	}
	return dst, image.NewUniform(fg), image.NewUniform(mix(fg, bg, tint))
}

func (r *Renderer) drawPoster(c Card) image.Image {
	dst, strong, soft := canvas(c.accent())
	const x, width = 80, 1040
	f := &r.fonts
	title, step := f.poster.wrapTitle(c, width, 3), 146
	if len(title) > 2 {
		title, step = f.compact.wrapTitle(c, width, 3), 106
	}
	for _, l := range f.path.wrap(c.DisplayURL, width, 1) {
		l.draw(dst, x, 96, soft)
	}
	y := 128 + step*3/4
	for _, l := range title {
		l.draw(dst, x, y, strong)
		y += step
	}
	desc := f.posterDesc.wrap(clean(c.Description, 300), width, 2)
	// Keep the last baseline above the bottom 90px reserved for X's overlay.
	y = min(y-24, 524-(len(desc)-1)*48)
	for _, l := range desc {
		l.draw(dst, x, y, soft)
		y += 48
	}
	return dst
}

func (icon Icon) decode() image.Image {
	if icon.Open == nil {
		return nil
	}
	src, err := icon.Open()
	if err != nil {
		return nil
	}
	defer src.Close()
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	info := imageInfo(bytes.NewReader(data))
	if info == nil || info.Width > 2048 || info.Height > 2048 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

func (r *Renderer) drawTile(dst *image.RGBA, icon Icon, title line, strong, bg *image.Uniform) {
	tile := image.Rect(96, 165, 396, 465)
	if src := icon.decode(); src != nil {
		scaled := image.NewRGBA(tile)
		draw.CatmullRom.Scale(scaled, tile, src, src.Bounds(), draw.Src, nil)
		mask := image.NewAlpha(tile)
		box(mask, tile, 68, image.NewUniform(color.White))
		draw.DrawMask(dst, tile, scaled, tile.Min, mask, tile.Min, draw.Over)
		return
	}
	box(dst, tile, 68, strong)
	ch := 'T'
	for _, g := range title {
		if unicode.IsLetter(g.ch) || unicode.IsDigit(g.ch) {
			ch = unicode.ToUpper(g.ch)
			break
		}
	}
	initial := r.fonts.initial.glyphs(string(ch))
	initial.draw(dst, tile.Min.X+(tile.Dx()-initial.width().Ceil())/2, tile.Min.Y+212, bg)
}

func (r *Renderer) drawIcon(c Card) image.Image {
	bg := c.accent()
	if light(bg) {
		bg = mix(bg, rgb(0xffffff), 0.55)
	}
	dst, strong, soft := canvas(bg)
	const x, width = 456, 664
	f := &r.fonts
	title := f.iconTitle.wrapTitle(c, width, 2)
	r.drawTile(dst, c.Icon, title[0], strong, image.NewUniform(bg))
	desc := f.iconDesc.wrap(clean(c.Description, 300), width, 3)
	height := 44 + len(title)*80 + 18 + len(desc)*44
	y := (CardHeight-height)/2 + 26
	for _, l := range f.path.wrap(c.DisplayURL, width, 1) {
		l.draw(dst, x, y, soft)
	}
	y += 78
	for _, l := range title {
		l.draw(dst, x, y, strong)
		y += 80
	}
	y -= 14
	for _, l := range desc {
		l.draw(dst, x, y, soft)
		y += 44
	}
	return dst
}
