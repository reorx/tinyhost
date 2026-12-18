package og

import (
	"bytes"
	"image/png"
	"sync"
	"testing"
)

// Behavior: Mixed-script cards are real PNGs. Unsupported titles render the URL instead.
func TestCardSupportsChineseAndFallsBackWithoutMissingGlyphBoxes(t *testing.T) {
	r, err := NewRenderer(2)
	if err != nil {
		t.Fatal(err)
	}
	render := func(title string) []byte {
		p, err := r.RenderPNG(Card{Title: title, DisplayURL: "host/demo"})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(p))
		if err != nil || cfg.Width != 1200 || cfg.Height != 630 {
			t.Fatal(cfg, err)
		}
		return p
	}
	if !bytes.Equal(render("🦊🦊"), render("host/demo")) || bytes.Equal(render("中文 Demo"), render("Demo")) {
		t.Fatal("glyph fallback")
	}
}

// Behavior: Rendering is deterministic, concurrent callers share cached results and eviction is LRU.
func TestConcurrentCardsUseBoundedLRU(t *testing.T) {
	r, err := NewRenderer(2)
	if err != nil {
		t.Fatal(err)
	}
	a, b := Card{Title: "ab", Description: "c"}, Card{Title: "a", Description: "bc"}
	if a.Digest() == b.Digest() || len(a.Digest()) != 16 {
		t.Fatal("ambiguous key")
	}
	first, err := r.RenderPNG(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.RenderPNG(b); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := r.RenderPNG(a)
			if err != nil || !bytes.Equal(first, got) {
				t.Error("inconsistent PNG", err)
			}
		})
	}
	wg.Wait()
	if _, err := r.RenderPNG(Card{Title: "third"}); err != nil {
		t.Fatal(err)
	}
	if len(r.cache) != 2 || r.cache[b.Digest()] != nil {
		t.Fatal("wrong eviction")
	}
}
