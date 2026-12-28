package og

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"slices"
	"strings"
	"testing"
)

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func renderCard(t *testing.T, r *Renderer, c Card) []byte {
	t.Helper()
	p, err := r.RenderPNG(c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Behavior: The picker lists only supported styles, in order. Unknown styles still draw paper.
func TestTemplatesRetainTheDefaultAndRejectUnknownNames(t *testing.T) {
	if !slices.Equal(Templates(), []string{"default", "poster", "icon"}) || DefaultTemplate != TemplateDefault {
		t.Fatal(Templates())
	}
	for _, name := range Templates() {
		if !ValidTemplate(name) {
			t.Fatal(name)
		}
	}
	r, err := NewRenderer(4)
	if err != nil {
		t.Fatal(err)
	}
	paper := renderCard(t, r, Card{Template: TemplateDefault})
	for _, name := range []string{"", "ICON", "other"} {
		if ValidTemplate(name) || !bytes.Equal(paper, renderCard(t, r, Card{Template: name})) {
			t.Fatal(name)
		}
	}
}

// Behavior: A slug always selects the same one of six pale colors unless
// the author specifies a valid theme color.
func TestSlugsHaveStableFallbackColors(t *testing.T) {
	colors := make(map[color.RGBA]bool)
	for i := range 100 {
		c := Card{Seed: fmt.Sprintf("demo-%d", i)}
		bg := c.accent()
		c.Accent = "invalid"
		if !light(bg) || c.accent() != bg {
			t.Fatal(c.Seed, bg)
		}
		colors[bg] = true
		c.Accent = "#123456"
		if c.accent() != rgb(0x123456) {
			t.Fatal(c.Seed)
		}
	}
	if len(colors) != 6 {
		t.Fatal(colors)
	}
}

// Behavior: Every style fits five representative pages, using the URL for unsupported
// titles and reserving the bottom 90 pixels of poster and icon for social overlays.
func TestStylesFitPageContentAndKeepOverlaySpaceClear(t *testing.T) {
	r, err := NewRenderer(20)
	if err != nil {
		t.Fatal(err)
	}
	data := testPNG(t, 32, 32)
	for _, c := range []Card{
		{Title: "mini-lingling", Accent: "#cfe5fb", Icon: Icon{"logo", func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}},
		{Title: "第三季度销售分析报告：华东区渠道结构与复购率变化", Seed: "q3-sales"},
		{Title: "Orbit Playground", Accent: "#1b2440"},
		{Title: strings.Repeat("从山间到海边，我们一路向前。", 10), Description: strings.Repeat("远方的风景，沿途的故事。", 10)},
		{Title: "🦊🌙"},
	} {
		c.DisplayURL = "tinyhost.space/demo/"
		for _, name := range Templates() {
			c.Template = name
			key := c.Digest()
			data := renderCard(t, r, c)
			im, err := png.Decode(bytes.NewReader(data))
			if err != nil || im.Bounds() != image.Rect(0, 0, 1200, 630) || key != c.Digest() {
				t.Fatal(name, c.Title, err)
			}
			if c.Title == "🦊🌙" {
				alternate := c
				alternate.Title = c.DisplayURL
				if !bytes.Equal(data, renderCard(t, r, alternate)) {
					t.Fatal(name, "emoji fallback")
				}
			}
			if name == TemplateDefault {
				continue
			}
			bg := im.At(0, 0)
			if name == TemplatePoster && c.Accent == "#1b2440" && bg != (color.RGBA{27, 36, 64, 255}) {
				t.Fatal("theme color", bg)
			}
			for y := 540; y < CardHeight; y++ {
				for x := 0; x < CardWidth; x++ {
					if im.At(x, y) != bg {
						t.Fatalf("%s: text at %d,%d for %q", name, x, y, c.Title)
					}
				}
			}
		}
	}
}

// Behavior: The digest identifies the style, color, seed and icon bytes.
// Only an uncached icon card opens the blob, and changing the opener is immaterial.
func TestIconOpensOnlyOnCacheMiss(t *testing.T) {
	r, err := NewRenderer(4)
	if err != nil {
		t.Fatal(err)
	}
	opens := 0
	c := Card{Template: TemplateIcon, Title: "Example", Icon: Icon{"key", func() (io.ReadCloser, error) {
		opens++
		return io.NopCloser(bytes.NewReader(testPNG(t, 32, 32))), nil
	}}}
	for _, name := range []string{TemplateDefault, TemplatePoster} {
		other := c
		other.Template = name
		renderCard(t, r, other)
	}
	if opens != 0 {
		t.Fatal(opens)
	}
	original := renderCard(t, r, c)
	key := c.Digest()
	c.Icon.Open = nil
	if key != c.Digest() || opens != 1 || !bytes.Equal(original, renderCard(t, r, c)) {
		t.Fatal("opener affected cache")
	}
	for _, field := range []*string{&c.Template, &c.Seed, &c.Accent, &c.Icon.Key} {
		old := *field
		*field = "changed"
		if key == c.Digest() {
			t.Fatal("digest unchanged")
		}
		*field = old
	}
}

// Behavior: Missing, unreadable, damaged and oversized icons render exactly like the title initial.
func TestUnusableIconsFallBackToTheTitleInitial(t *testing.T) {
	r, err := NewRenderer(1)
	if err != nil {
		t.Fatal(err)
	}
	c := Card{Template: TemplateIcon, Title: "春天"}
	fallback := renderCard(t, r, c)
	small := testPNG(t, 1, 1)
	for key, data := range map[string][]byte{
		"open error": nil,
		"svg":        []byte("<svg/>"),
		"truncated":  small[:len(small)-10],
		"width":      testPNG(t, 2049, 1),
		"height":     testPNG(t, 1, 2049),
		"bytes":      append(small, make([]byte, 2<<20)...),
		"at limits":  append(testPNG(t, 2048, 1), make([]byte, 2<<20)...)[:2<<20],
	} {
		c.Icon = Icon{key, func() (io.ReadCloser, error) {
			if data == nil {
				return nil, errors.New("missing blob")
			}
			return io.NopCloser(bytes.NewReader(data)), nil
		}}
		if bytes.Equal(fallback, renderCard(t, r, c)) == (key == "at limits") {
			t.Error(key)
		}
	}
}

// Behavior: A valid JPEG icon with a large metadata segment can still be
// decoded within the icon budget, even when a quick probe cannot measure it.
func TestIconAcceptsLargeJPEGHeadersWithinTheByteLimit(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	data := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0xff, 0xff}, make([]byte, 65533)...)
	data = append(data, b.Bytes()[2:]...)
	icon := Icon{"jpeg", func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}
	if img := icon.decode(); img == nil || img.Bounds().Dx() != 32 {
		t.Fatal("valid icon rejected")
	}
}
