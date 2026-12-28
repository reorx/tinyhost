package og

import (
	"bytes"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

var page = PageMeta{
	CanonicalURL:  "https://host/demo/docs/",
	FallbackTitle: "Fallback",
	FallbackDesc:  "demo",
	SiteName:      "tinyhost",
	DefaultImage:  "https://host/_/og/default.png",
}

// Behavior: Unconditional theme colors take priority and only #rgb and #rrggbb are recognized.
func TestThemeColorUsesFirstUnconditionalOrFirstConditional(t *testing.T) {
	for input, want := range map[string]string{
		`<meta name=theme-color media=screen content="#aBc"><meta name=theme-color content="#DDEEFf"><meta name=theme-color content="#000">`: "#ddeeff",
		`<meta name=THEME-COLOR media=screen content=" #aBc "><meta name=theme-color media=print content="#123">`:                            "#aabbcc",
		`<meta name=theme-color content="#ff0000ff">`:                                           "",
		`<meta name=theme-color content="abcdef">`:                                              "",
		`<meta name=theme-color content="#ggg">`:                                                "",
		`<meta name=theme-color content="red"><meta name=theme-color content="#111">`:           "",
		`<meta name=theme-color content=""><meta name=theme-color content="#222">`:              "",
		`<meta name=theme-color media="" content="#123"><meta name=theme-color content="#456">`: "#445566",
	} {
		if got := Extract([]byte("<head>" + input)).ThemeColor; got != want {
			t.Errorf("%s: got %q, want %q", input, got, want)
		}
	}
}

// Behavior: Touch icons precede ordinary icons in document order, keeping original URLs.
func TestIconsSkipInlineAndVectorImagesAndIgnoreBody(t *testing.T) {
	html := `<head><link rel="shortcut ICON" href="../a.png?foo=1&amp;b=2">
		<link rel=icon href="foo.SVG?rev=2"><link rel=icon href="DATA:image/png,abc">
		<link rel=apple-touch-icon href=tiny.webp><link rel=mask-icon href=mask.png>
		<link rel=icon href="https://cdn.example/pic.jpg"><link rel=apple-touch-icon href="/big.png">
		<link rel=icon type="image/svg+xml" href="vector"><link rel=icon href="">
		<template><link rel=icon href=fake></template></head><body><link rel=icon href=body>`
	want := []string{"tiny.webp", "/big.png", "../a.png?foo=1&b=2", "https://cdn.example/pic.jpg"}
	if got := Extract([]byte(html)).Icons; !slices.Equal(got, want) {
		t.Fatalf("icons %q, want %q", got, want)
	}
}

// Behavior: The preview reads exactly the final Open Graph fields, including image aliases.
func TestReadSharedReadsThePatchedDocument(t *testing.T) {
	for _, key := range []string{"og:image", "og:image:url", "og:image:secure_url", "twitter:image"} {
		input := `<head><meta name=twitter:title content="Ignored"><meta property=og:title content="A &amp; B">
			<meta name=description content="two words"><meta property=og:site_name content="My Site">
			<meta property="` + key + `" content="pic.jpg?a=1&amp;b=2"></head>`
		got := ReadShared([]byte(rewrite(t, input, nil)))
		want := Shared{"A & B", "two words", "My Site", page.CanonicalURL + "pic.jpg?a=1&b=2"}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", key, got, want)
		}
	}
	fallback := Shared{page.FallbackTitle, page.FallbackDesc, page.SiteName, page.DefaultImage}
	if got := ReadShared([]byte(rewrite(t, "<head></head>", nil))); got != fallback {
		t.Fatal(got)
	}
}

// Behavior: Inserting tags can push the author's Open Graph title past
// the scan limit of the original prefix. It is still part of the response.
func TestReadSharedIncludesTagsShiftedByRewrite(t *testing.T) {
	input := "<head>" + strings.Repeat(" ", HeadScanLimit-80) + `<meta property="og:title" content="Author"></head>`
	out, _ := Rewrite([]byte(input), page, nil)
	if got := ReadShared(out); got.Title != "Author" {
		t.Fatal(got)
	}
}

func rewrite(t *testing.T, input string, probe func(string) *ImageInfo) string {
	t.Helper()
	b := []byte(input)
	out, changed := Rewrite(b, page, probe)
	if !changed || string(b) != input {
		t.Fatalf("expected non-mutating patch of %s", input)
	}
	if again, changed := Rewrite(out, page, probe); changed || !bytes.Equal(again, out) {
		t.Fatalf("second rewrite changed %s to %s", out, again)
	}
	return string(out)
}

func contains(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(s, part) {
			t.Errorf("missing %q in %.1200s", part, s)
		}
	}
}

// Behavior: Only real head tags count. Defaults precede bulky inline resources.
func TestHeadIsPatchedAfterCharsetAndFakeTagsAreIgnored(t *testing.T) {
	fake := `<meta property="og:image" content="fake">`
	head := `<HTML><HeAd><META CHARSET=utf-8>`
	tail := "<style>" + fake + strings.Repeat(" ", 80000) + "</style><!--" + fake + "-->" +
		"<script>" + fake + "</script><noscript>" + fake + "</noscript><template><template></template>" + fake +
		"</template><title>A &amp; B</title><meta name=description content=' two   words '></head><body>" + fake
	got := rewrite(t, head+tail, nil)
	if !strings.HasPrefix(got, head+"<meta") || !strings.HasSuffix(got, tail) {
		t.Fatal("patch not adjacent to charset")
	}
	contains(t, got, page.DefaultImage, `property="og:title" content="A &amp; B"`, `content="two words"`,
		`content="1200"`, `content="630"`, `content="summary_large_image"`)
}

// Behavior: Partial declarations take precedence and only the original URL value is patched.
func TestRelativeImagesKeepAuthorTagsAndReceiveAdjacentDimensions(t *testing.T) {
	input := `<head><base href="../assets/"><title>A</title><meta name=twitter:title content=B><meta PROPERTY=OG:Title content=C><meta name=twitter:card content=summary><meta data-x="content='z'" NAME='Og:IMAGE' CONTENT = './pic.png?a=1&amp;b=2' id=x><meta name=og:image:width content=12><meta name=og:url content=../><meta name=twitter:description content=desc></head>`
	got := rewrite(t, input, func(u string) *ImageInfo {
		if u != "https://host/demo/assets/pic.png?a=1&b=2" {
			t.Fatal(u)
		}
		return &ImageInfo{42, 30, "image/png"}
	})
	contains(t, got, `<meta data-x="content='z'" NAME='Og:IMAGE' CONTENT = 'https://host/demo/assets/pic.png?a=1&amp;b=2' id=x><meta property="og:image:height" content="30"><meta property="og:image:type" content="image/png"><meta name=og:image:width content=12>`,
		`<meta name=twitter:card content=summary>`, `content="desc"`, `<meta name=og:url content=https://host/demo/>`)
	if strings.Contains(got, "summary_large") || strings.Contains(got, page.DefaultImage) || strings.Contains(got, `property="og:title"`) || Extract([]byte(got)).Title != "C" {
		t.Fatal(got)
	}
}

// Behavior: All author image aliases suppress defaults, including Twitter-only pages.
func TestImageAliasesAndMultipleImagesArePreserved(t *testing.T) {
	got := rewrite(t, `<html><body><p>demo`, nil)
	contains(t, got, "<html><head>", "</head><body>")
	for _, key := range []string{"twitter:image:src", "twitter:image", "og:image", "og:image:secure_url", "og:image:url"} {
		got := rewrite(t, `<head><base href="https://evil/"><meta name=`+key+` content="//cdn/p.png"></head>`, nil)
		contains(t, got, `content="https://cdn/p.png"`)
		if strings.HasPrefix(key, "twitter") {
			contains(t, got, `property="og:image" content="https://cdn/p.png"`)
		}
		if strings.Contains(got, page.DefaultImage) {
			t.Fatal(got)
		}
	}
	got = rewrite(t, `<head><meta property=og:image content=a><meta property=og:image content=b></head>`, func(string) *ImageInfo {
		t.Fatal("probed multiple images")
		return nil
	})
	contains(t, got, page.CanonicalURL+"a", page.CanonicalURL+"b")
}

// Behavior: Omitted head tags still enclose existing metadata after the first patch.
func TestImplicitHeadRetainsAuthorMetadataAndCharset(t *testing.T) {
	got := rewrite(t, `<html><meta charset=utf-8><meta property=og:title content=Mine><title>Other</title><body>Hi`, nil)
	contains(t, got, `<html><head><meta charset=utf-8><meta`, `<title>Other</title></head><body>`)
	if strings.Count(got, "og:title") != 1 {
		t.Fatal(got)
	}
}

// Behavior: A secure URL is a structured property of a single image, not a second image.
func TestSingleImageWithSecureAliasCanStillBeMeasured(t *testing.T) {
	got := rewrite(t, `<head><meta property=og:image content=a><meta property=og:image:secure_url content=a></head>`, func(string) *ImageInfo {
		return &ImageInfo{120, 80, "image/png"}
	})
	contains(t, got, `content=https://host/demo/docs/a><meta property="og:image:width" content="120">`)
}

// Behavior: Fragments and complete metadata retain their bytes.
func TestUnchangedInputIsReturnedIntact(t *testing.T) {
	for _, input := range []string{"hello", "<title>fragment</title>", "<html>fragment", "<body>hi", rewrite(t, "<head></head>", nil)} {
		out, changed := Rewrite([]byte(input), page, nil)
		if changed || string(out) != input {
			t.Fatal(input)
		}
	}
}

// Behavior: Arbitrary fallback strings cannot escape attributes or cause repeated changes.
func TestEscapingIsBoundedAndIdempotent(t *testing.T) {
	rng := rand.New(rand.NewSource(237))
	alphabet := []rune("字<>\"'&\t\n \x01abc")
	for range 150 {
		var b strings.Builder
		b.WriteString(`"><script>alert(1)</script>`)
		for range rng.Intn(600) {
			b.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		p := page
		p.FallbackTitle, p.FallbackDesc = b.String(), b.String()
		out, _ := Rewrite([]byte("<head></head>"), p, nil)
		m := Extract(out)
		if bytes.Contains(out, []byte("<script")) || bytes.ContainsRune(out, 1) || len([]rune(m.Title)) > 200 || len([]rune(m.Description)) > 300 {
			t.Fatal(string(out))
		}
		if _, changed := Rewrite(out, p, nil); changed {
			t.Fatal(string(out))
		}
	}
}
