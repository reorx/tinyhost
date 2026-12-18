package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reorx/tinyhost/internal/og"
	"github.com/reorx/tinyhost/internal/token"
)

func ogPath(t *testing.T, b []byte) string {
	t.Helper()
	_, tail, found := strings.Cut(string(b), `property="og:image" content="http://apps.test`)
	p, _, _ := strings.Cut(tail, `"`)
	if !found || !strings.HasPrefix(p, "/_/og/") {
		t.Fatalf("no card in %.900s", b)
	}
	return p
}

func ogRequest(f *fixture, path, key, value string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://apps.test"+path, nil)
	r.Header.Set(key, value)
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	return w
}

// Behavior: Link unfurlers can visit pages and cards but generic crawling and indexing stay disabled.
func TestOGRobotsAllowsSocialPreviewsOnly(t *testing.T) {
	f := setup(t)
	code, b, h := f.request("GET", "/robots.txt", "", nil)
	if code != 200 || h.Get("X-Robots-Tag") != "noindex" || !strings.HasSuffix(string(b), "User-agent: *\nDisallow: /\n") {
		t.Fatal(code, h, string(b))
	}
	for _, bot := range strings.Fields("TelegramBot Twitterbot Discordbot Slackbot Slackbot-LinkExpanding facebookexternalhit Facebot WhatsApp LinkedInBot Applebot Pinterestbot Bluesky vkShare SkypeUriPreview") {
		if !strings.Contains(string(b), "User-agent: "+bot+"\nAllow: /\nDisallow: /_/api/\n") {
			t.Error(bot)
		}
	}
}

// Behavior: Home, app and version cards have stable conditional URLs and safe image headers.
func TestOGPublicCardsAndCachePolicy(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1&visibility=public", `<head><title>图表 Demo</title><meta name=description content="分析"></head>`)
	for _, path := range []string{"/", "/demo/", "/demo@v1/"} {
		b := f.want("GET", path+"?tracking=123", "", nil, 200)
		for _, key := range []string{"og:type", "og:site_name", "og:url", "og:title", "og:description", "og:image:width", "og:image:height", "og:image:type", "twitter:card", "twitter:image", "summary_large_image", "1200", "630"} {
			if !bytes.Contains(b, []byte(key)) || bytes.Contains(b, []byte("tracking=")) {
				t.Fatal(path, key)
			}
		}
		p := ogPath(t, b)
		code, data, headers := f.request("GET", p, "", nil)
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		tag := headers.Get("ETag")
		if code != 200 || err != nil || cfg.Width != 1200 || cfg.Height != 630 || headers.Get("Content-Type") != "image/png" ||
			headers.Get("Cache-Control") != "public, max-age=31536000, immutable" || headers.Get("X-Content-Type-Options") != "nosniff" ||
			headers.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || len(tag) != 18 || !strings.Contains(p, tag[1:17]) {
			t.Fatal(p, code, err, headers)
		}
		code, body, h := f.request("HEAD", p, "", nil)
		if code != 200 || len(body) != 0 || h.Get("Content-Length") != strconv.Itoa(len(data)) || ogRequest(f, p, "If-None-Match", tag).Code != 304 {
			t.Fatal(code, h)
		}
		stale := strings.Replace(p, tag[1:17], "0123456789abcdef", 1)
		if code, current, h := f.request("GET", stale, "", nil); code != 200 || !bytes.Equal(current, data) || h.Get("Cache-Control") != "no-cache" {
			t.Fatal(code, h)
		}
		f.want("POST", p, "", nil, 405)
		if code, body, _ := f.request("GET", p+"?title=Forged", "", nil); code == 200 && !bytes.Equal(body, data) {
			t.Fatal("query modified card")
		}
	}
	for _, file := range []string{"app.js", "missing.html", "tinyhost.json", "%2e%2e/index.html", ".hidden", "index", "/index.html", "index.html/"} {
		f.want("GET", "/_/og/c/0123456789abcdef/demo/"+file+".png", "", nil, 404)
	}
}

// Behavior: Patching a large document respects byte ranges and neither export path sees changes.
func TestOGStreamingPreservesDownloadsAndRangeSemantics(t *testing.T) {
	f := setup(t)
	original := `<head><meta charset=utf-8><title>标题</title><style>` + strings.Repeat("x", og.HeadScanLimit) + "</style></head><body>end</body>"
	f.deploy("?create=1&visibility=public", original)
	_, b, h := f.request("GET", "/demo/", "", nil)
	tag := h.Get("ETag")
	if !strings.HasPrefix(tag, `"og-`) || !bytes.HasSuffix(b, []byte(original[32:])) || !bytes.Contains(b[:1024], []byte("og:image")) {
		t.Fatal(h, string(b[:100]))
	}
	code, body, hh := f.request("HEAD", "/demo/", "", nil)
	if code != 200 || len(body) != 0 || hh.Get("Content-Length") != strconv.Itoa(len(b)) || hh.Get("ETag") != tag || ogRequest(f, "/demo/", "If-None-Match", tag).Code != 304 {
		t.Fatal(hh)
	}
	for _, start := range []int{0, len(b) - 128, len(b) - 8} {
		w := ogRequest(f, "/demo/", "Range", "bytes="+strconv.Itoa(start)+"-")
		if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), b[start:]) {
			t.Fatal(start, w.Code, w.Body.Len())
		}
	}
	got, _ := f.pull(archivePath("demo", "1"), f.key)
	_, files := ownerDownload(t, f, adminCookie(t, f), "demo", 1)
	if got.files["index.html"] != original || files["index.html"] != original {
		t.Fatal("export altered")
	}
	f.deploy("", "<head><title>new</title></head>")
	if ogPath(t, b) == ogPath(t, f.want("GET", "/demo/", "", nil, 200)) {
		t.Fatal("stale digest")
	}
}

// Behavior: One package resolves local images against each entry URL and the current overlay.
func TestOGImagesResolveInAllFourNamespaces(t *testing.T) {
	f := setup(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 32, 17))); err != nil {
		t.Fatal(err)
	}
	doc := `<head><meta property="og:image" content="./data/cover.png"></head>`
	pack := archive(t, map[string]string{"index.html": doc, "data/cover.png": buf.String(), "404.html": doc, "sub/page.html": strings.Replace(doc, "./", "../", 1)}, false)
	f.want("POST", "/_/api/v1/apps/demo/deploys?create=1&visibility=public", f.key, pack, 201)
	var app struct{ Hash string }
	var temp previewResponse
	if err := json.Unmarshal(f.want("POST", appPreviewEndpoint, f.key, pack, 201), &app); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(f.want("POST", "/_/api/v1/previews?key=og", f.key, pack, 201), &temp); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"/demo/", "/demo@v1/", "/demo@" + app.Hash + "/", previewPath(temp)} {
		for _, page := range []string{"", "sub/page"} {
			b := f.want("GET", base+page, "", nil, 200)
			if !strings.Contains(string(b), `property="og:image" content="http://apps.test`+base+`data/cover.png"><meta property="og:image:width" content="32"><meta property="og:image:height" content="17"><meta property="og:image:type" content="image/png">`) || bytes.Contains(b, []byte("/_/og/")) {
				t.Fatal(string(b))
			}
		}
		if string(f.want("GET", base+"missing", "", nil, 404)) != doc {
			t.Fatal("patched 404")
		}
	}
	f.push("data/", "hidden")
	if b := f.want("GET", "/demo/", "", nil, 200); bytes.Contains(b, []byte("og:image:width")) {
		t.Fatal("probed hidden base layer")
	}
	f.want("POST", "/_/api/v1/apps/demo/data?dir=data/", f.key, archive(t, map[string]string{"cover.png": buf.String()}, false), 201)
	if b := f.want("GET", "/demo@"+app.Hash+"/", "", nil, 200); !bytes.Contains(b, []byte("og:image:width")) {
		t.Fatal("missing overlay")
	}
}

// Behavior: Author metadata stays intact and fragments bypass injection.
func TestOGRespectsCompleteAndPartialMetadata(t *testing.T) {
	f := setup(t)
	full := `<head><meta name=og:title content=Mine><meta property=og:image content="https://cdn/p"><meta name=twitter:image content="https://cdn/t"><meta property=og:type content=article><meta name=og:site_name content=Mine><meta name=og:url content="https://example.com/"><meta name=og:description content=test><meta name=twitter:card content=summary></head>`
	f.deploy("?create=1&visibility=public", full)
	f.content("/demo/", full)
	f.deploy("", "<div>hello</div>")
	f.content("/demo/", "<div>hello</div>")
	f.content("/demo/app.js", "script")
	f.deploy("", `<head><meta name=twitter:image content=//cdn/test><meta name=og:title content=Mine></head>`)
	b := f.want("GET", "/demo/", "", nil, 200)
	if !bytes.Contains(b, []byte(`property="og:image" content="http://cdn/test"`)) || bytes.Contains(b, []byte("/_/og/")) || bytes.Count(b, []byte("og:title")) != 1 {
		t.Fatal(string(b))
	}
}

// Behavior: Viewer authorization, trash and preview expiry precede cached card lookup.
func TestOGCardsCannotBypassViewerChecksOrExpiry(t *testing.T) {
	f := setup(t)
	doc := "<head><title>secret</title></head>"
	f.deploy("?create=1", doc)
	if err := f.s.Store.CreateSession(token.Hash("viewer"), "viewer", "", "", f.now.Unix()); err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: "__Host-th_view", Value: "viewer"}
	var app struct{ Hash string }
	payload := archive(t, map[string]string{"index.html": "<head></head>", "tinyhost.json": `{"title":"candidate"}`}, false)
	if err := json.Unmarshal(f.want("POST", appPreviewEndpoint+"?ttl=1h", f.key, payload, 201), &app); err != nil {
		t.Fatal(err)
	}
	var cards []string
	for _, page := range []string{"/demo/", "/demo@" + app.Hash + "/"} {
		f.want("GET", page, "", nil, 401)
		w := authReq(f, "apps.test", "GET", page, "", cookie)
		if page != "/demo/" && !strings.Contains(w.Body.String(), "candidate") {
			t.Fatal(w.Body.String())
		}
		p := ogPath(t, w.Body.Bytes())
		cards = append(cards, p)
		w = authReq(f, "apps.test", "GET", p, "", cookie)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatal(w.Code, w.Header())
		}
		if code, b, h := f.request("GET", p, f.key, nil); code != 401 || bytes.Contains(b, []byte("secret")) || h.Get("Cache-Control") != "no-store" {
			t.Fatal(code, h)
		}
	}
	temp := f.preview(f.key, "key=og&source=/secret/work&ttl=1h", "<head></head>")
	b := f.want("GET", previewPath(temp), "", nil, 200)
	if bytes.Contains(b, []byte("secret")) || !bytes.Contains(b, []byte("tinyhost preview")) {
		t.Fatal(string(b))
	}
	path := ogPath(t, b)
	f.want("GET", path, "", nil, 200)
	f.now = f.now.Add(time.Hour)
	f.want("GET", path, "", nil, 410)
	if w := authReq(f, "apps.test", "GET", cards[1], "", cookie); w.Code != 410 {
		t.Fatal(w.Code)
	}
	f.want("DELETE", "/_/api/v1/apps/demo", f.key, nil, 200)
	f.want("GET", cards[0], "", nil, 404)
}
