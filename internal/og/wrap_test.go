package og

import (
	"math/rand"
	"strings"
	"testing"
	"unicode"
)

const prohibited = "，。、：；！？）》」』”’…,.!?:;)>]}\"'"

func visible(lines []line) string {
	var b strings.Builder
	for _, l := range lines {
		for _, g := range l {
			if !unicode.IsSpace(g.ch) {
				b.WriteRune(g.ch)
			}
		}
	}
	return b.String()
}

// Behavior: A closing mark stays with the preceding text, even across spaces.
func TestWrapKeepsPunctuationWithThePreviousWord(t *testing.T) {
	r, err := NewRenderer(1)
	if err != nil {
		t.Fatal(err)
	}
	p := r.fonts.title
	for _, mark := range prohibited {
		for _, sep := range []string{"", " "} {
			s := "一二三四" + sep + string(mark) + "五六"
			got := p.wrap(s, 4*54, 3)
			if len(got) < 2 || strings.ContainsRune(prohibited, got[1][0].ch) || visible(got) != visible([]line{p.glyphs(s)}) {
				t.Errorf("bad break in %q: %q", s, visible(got))
			}
		}
	}
}

// Behavior: A URL used in place of an unsupported title can break after the host.
func TestFallbackTitleKeepsTheDomainTogether(t *testing.T) {
	r, err := NewRenderer(1)
	if err != nil {
		t.Fatal(err)
	}
	c := Card{Title: "🦊", DisplayURL: "tinyhost.space/night-sky/"}
	lines := r.fonts.iconTitle.wrapTitle(c, 664, 2)
	if len(lines) != 2 || visible(lines[:1]) != "tinyhost.space/" {
		t.Fatal(visible(lines))
	}
}

// Behavior: Mixed titles fit the requested rectangle and preserve all visible
// characters up to the truncation point, without hanging closing punctuation.
func TestWrapFitsAndPreservesDisplayableText(t *testing.T) {
	r, err := NewRenderer(1)
	if err != nil {
		t.Fatal(err)
	}
	p := r.fonts.title
	rng := rand.New(rand.NewSource(428))
	chars := []rune("一二三四五六七八九十abcdeABCD - 🦊")
	marks := []rune(prohibited)
	for range 400 {
		var b strings.Builder
		b.WriteString("标题")
		for range rng.Intn(100) {
			b.WriteRune(chars[rng.Intn(len(chars))])
			if rng.Intn(4) == 0 {
				b.WriteRune(marks[rng.Intn(len(marks))])
			}
		}
		s := b.String()
		width := 500 + rng.Intn(600)
		want := visible([]line{p.glyphs(s)})
		for _, rows := range []int{1 + rng.Intn(3), 200} {
			lines := p.wrap(s, width, rows)
			for _, l := range lines {
				if len(l) == 0 || l.width().Ceil() > width || strings.ContainsRune(prohibited, l[0].ch) {
					t.Fatalf("width %d: bad line %q in %q", width, visible([]line{l}), s)
				}
			}
			got := visible(lines)
			if len(lines) > rows || got != want && !(len(lines) == rows && strings.HasSuffix(got, "…") && strings.HasPrefix(want, strings.TrimSuffix(got, "…"))) {
				t.Fatalf("lost characters in %q: %q, want %q", s, got, want)
			}
		}
	}
}
