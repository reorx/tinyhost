package server

import (
	"bytes"
	"encoding/json"
	"html"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reorx/tinyhost/internal/og"
	"github.com/reorx/tinyhost/internal/token"
)

const shareImagePath = "/apps/demo/share-image"
const templatePath = "/apps/demo/og-template"
const deployPath = "/_/api/v1/apps/demo/deploys"

func coverPNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func checkCard(t *testing.T, f *fixture, c *http.Cookie, view ShareView) {
	t.Helper()
	shared := og.ReadShared(f.want("GET", "/demo/", "", nil, 200))
	if shared != view.Shared || shared.Title == "" || shared.Description == "" || shared.Image == "" {
		t.Fatalf("anonymous %+v, admin %+v", shared, view)
	}
	want := f.want("GET", strings.TrimPrefix(shared.Image, "http://apps.test"), "", nil, 200)
	w := authReq(f, "admin.test", "GET", view.ImageURL, "", c)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) {
		t.Fatal(view.ImageURL, w.Code, "image differs")
	}
}

// Behavior: admin shows exactly the anonymous main card, including a candidate's eventual URL and live data.
func TestShareMatchesAnonymousMainBeforeAndAfterPublish(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1&visibility=public&og_template=icon", `<head><title>原始 &amp; 标题</title></head>`)
	a, _ := f.s.Store.AppBySlug("demo")
	v, _ := f.s.Store.ResolveVersion(a.ID, 0)
	view, err := f.s.shareView(a, v, "")
	if err != nil {
		t.Fatal(err)
	}
	checkCard(t, f, c, view)
	pack := archive(t, map[string]string{"index.html": `<head><title>新标题</title><meta property="og:description" content="预览摘要"><link rel="icon" href="./data/cover.png"></head>`}, false)
	var candidate struct{ Hash string }
	if err := json.Unmarshal(f.want("POST", appPreviewEndpoint+"?ttl=1h", f.key, pack, 201), &candidate); err != nil {
		t.Fatal(err)
	}
	hash := candidate.Hash
	f.want("POST", "/_/api/v1/apps/demo/data?dir=data/", f.key, archive(t, map[string]string{"cover.png": coverPNG(t)}, false), 201)
	p, _ := f.s.Store.AppPreview(a.ID, hash)
	v, err = f.s.previewVersion(a, p)
	if err != nil {
		t.Fatal(err)
	}
	view, err = f.s.shareView(a, v, hash)
	if err != nil || !strings.Contains(view.ImageURL, "preview="+hash) {
		t.Fatal(view, err)
	}
	consolePage(t, f, c, "/apps/demo", "?share="+hash+"#share", "看分享卡片")
	consolePage(t, f, c, "/apps/demo?share="+hash, "来自预览", "返回主入口", "预览摘要", html.EscapeString(view.ImageURL))
	consolePage(t, f, c, "/apps/demo?share=invalid", "原始 &amp; 标题")
	f.want("POST", appPreviewEndpoint+"/"+hash+"/publish", f.key, nil, 201)
	checkCard(t, f, c, view)
	f.deploy("", "<head><title>已更新</title></head>")
	f.now = f.now.Add(time.Hour)
	consolePage(t, f, c, "/apps/demo?share="+hash, "已更新")
	if w := authReq(f, "admin.test", "GET", view.ImageURL, "", c); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

// Behavior: saving a style changes all App cards together, preserves temporary previews and logs the owner.
func TestShareTemplateOnlyAffectsAppAndRequiresOrigin(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	doc := `<head><title>乐谱</title><base href="assets/"><meta name="theme-color" content="#123456"><link rel="apple-touch-icon" href="missing.png"><link rel="icon" href="ok.png"></head>`
	pack := archive(t, map[string]string{"index.html": doc, "assets/ok.png": coverPNG(t)}, false)
	f.want("POST", deployPath+"?create=1&visibility=public", f.key, pack, 201)
	var p struct{ Hash string }
	var temp previewResponse
	if err := json.Unmarshal(f.want("POST", appPreviewEndpoint, f.key, pack, 201), &p); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(f.want("POST", "/_/api/v1/previews?key=og", f.key, pack, 201), &temp); err != nil {
		t.Fatal(err)
	}
	imagePath := func(path string) string { return ogPath(t, f.want("GET", path, "", nil, 200)) }
	paths := []string{"/demo/", "/demo@v1/", "/demo@" + p.Hash + "/", previewPath(temp), "/"}
	old := map[string]string{}
	for _, path := range paths {
		old[path] = imagePath(path)
	}
	if _, _, h := f.request("GET", "/demo@v1/", "", nil); h.Get("Cache-Control") != "no-cache" {
		t.Fatal("version HTML carries a mutable App style", h)
	}
	consolePage(t, f, c, "/apps/demo", "使用中", "http://apps.test/demo/?v=")
	consolePost(t, f, c, templatePath, "template=unknown", 400)
	r := httptest.NewRequest("POST", "http://admin.test"+templatePath, strings.NewReader("template=poster"))
	r.AddCookie(c)
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	if w.Code != 403 || imagePath("/demo/") != old["/demo/"] {
		t.Fatal(w.Code)
	}
	w = authReq(f, "admin.test", "POST", templatePath, "template=icon", c)
	if w.Code != 302 || w.Header().Get("Location") != "/apps/demo#share" {
		t.Fatal(w.Code, w.Header())
	}
	for i, path := range paths {
		now := imagePath(path)
		if (now != old[path]) != (i < 3) || !bytes.Equal(f.want("GET", now, "", nil, 200), f.want("GET", old[path], "", nil, 200)) {
			t.Fatal(path, now, old[path])
		}
	}
	a, _ := f.s.Store.AppBySlug("demo")
	v, _ := f.s.Store.ResolveVersion(a.ID, 0)
	file, _ := f.s.Store.LookupVersionFile(v, "assets/ok.png")
	card := f.s.pageOGCard(contentMeta{app: a, version: v, segment: "demo"}, "index.html", og.Extract([]byte(doc)))
	if card.Template != "icon" || card.Accent != "#123456" || card.Seed != "demo" || card.Icon.Key != file.Blob {
		t.Fatal(card)
	}
	events, err := f.s.Store.Events(a.ID)
	if err != nil || events[0].Action != "app.og_template_changed" || events[0].Detail != `{"og_template":"icon","slug":"demo"}` {
		t.Fatal(events, err)
	}
	consolePage(t, f, c, "/events", "修改分享样式")
}

// Behavior: an authored image wins byte for byte. Admin serves only probed raster images, with sandbox and nosniff.
func TestShareImageRespectsAuthorAndRejectsActiveContent(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	cover := coverPNG(t)
	pack := func(data string) []byte {
		return archive(t, map[string]string{"index.html": `<head><meta property="og:image" content="photo.jpg"></head>`, "photo.jpg": data}, false)
	}
	f.want("POST", deployPath+"?create=1&visibility=public", f.key, pack(cover), 201)
	want := f.want("GET", "/demo/", "", nil, 200)
	for _, name := range og.Templates() {
		consolePost(t, f, c, templatePath, "template="+name, 302)
		if !bytes.Equal(want, f.want("GET", "/demo/", "", nil, 200)) {
			t.Fatal(name)
		}
	}
	consolePage(t, f, c, "/apps/demo", "index.html 写了 og:image", "disabled", `src="/apps/demo/share-image"`)
	w := authReq(f, "admin.test", "GET", shareImagePath, "", c)
	if w.Code != 200 || w.Body.String() != cover || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(w.Code, w.Header())
	}
	for _, data := range []string{"<svg></svg>", "<html>bad</html>"} {
		f.want("POST", deployPath, f.key, pack(data), 201)
		if w := authReq(f, "admin.test", "GET", shareImagePath, "", c); w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
}

// Behavior: the console identifies the original image tag even when Rewrite supplies the corresponding og:image.
func TestShareNamesTheImageTagThatOverridesTemplates(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1", "<head></head>")
	for _, tag := range []string{"og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src"} {
		f.deploy("", `<head><meta name="`+tag+`" content="./missing.png"></head>`)
		consolePage(t, f, c, "/apps/demo", "index.html 写了 "+tag+"，", "disabled")
	}
}

// Behavior: admin image and detail require owner login, even with a real viewer session.
func TestShareImagesRequireOwnerLogin(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1", "<head><title>仅内部可见</title></head>")
	if err := f.s.Store.CreateSession(token.Hash("viewer"), "viewer", "", "", f.now.Unix()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/apps/demo", shareImagePath, shareImagePath + "?template=icon"} {
		for _, cookies := range [][]*http.Cookie{nil, {{Name: "__Host-th_view", Value: "viewer"}}} {
			w := authReq(f, "admin.test", "GET", path, "", cookies...)
			if w.Code != 302 || !strings.HasPrefix(w.Header().Get("Location"), "/login?") || strings.Contains(w.Body.String(), "仅内部可见") {
				t.Fatal(w.Code, w.Header())
			}
		}
	}
	w := authReq(f, "admin.test", "GET", shareImagePath+"?template=icon", "", c)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "image/png" {
		t.Fatal(w.Code, w.Header())
	}
}

// Behavior: all seven sharing caveats explain what the owner can expect.
func TestShareWarnings(t *testing.T) {
	for _, tc := range []struct{ name, query, doc, image, want string }{
		{"private", "", "<head></head>", "", "这个 App 是私有的，X 等平台打不开它，不会显示卡片。改成公开后，卡片是下面这样。"},
		{"empty", "&promote=0", "<head></head>", "", "发布后，这里会显示分享卡片。"},
		{"large page", "", "<head></head>" + strings.Repeat("x", 3<<20), "", "X 只读 2 MB 以内的页面"},
		{"fragment", "", "fragment", "", "没有 &lt;head&gt;，补不了分享信息"},
		{"missing", "", `<head><meta property="og:image" content="missing.png"></head>`, "", "不在 App 包里，分享时没有图。"},
		{"large image", "", `<head><meta property="og:image" content="cover.png"></head>`, coverPNG(t) + strings.Repeat("x", 6<<20), "X 只下载 5 MB 以内的图"},
		{"external", "", `<head><meta property="og:image" content="https://cdn.test/cover.png"></head>`, "", "预览图在 cdn.test 上，后台不加载外部图片。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			c := adminCookie(t, f)
			pack := archive(t, map[string]string{"index.html": tc.doc, "cover.png": tc.image}, false)
			f.want("POST", deployPath+"?create=1"+tc.query, f.key, pack, 201)
			page := consolePage(t, f, c, "/apps/demo", tc.want)
			if tc.name == "external" && (strings.Contains(page, `src="https://cdn.test`) || !strings.Contains(page, `href="https://cdn.test/cover.png"`)) {
				t.Fatal("external image must be a link only")
			}
		})
	}
}

// Behavior: invalid templates fail before unpack or app mutation. The result confirms only explicit style changes.
func TestDeployValidatesAndPersistsOGTemplate(t *testing.T) {
	f := setup(t)
	for _, q := range []string{"og_template=nope", "og_template=", "og_template=icon&promote=0"} {
		b := string(f.want("POST", deployPath+"?create=1&"+q, f.key, nil, 400))
		if !strings.Contains(b, "bad_request") || !strings.Contains(b, "default") || !strings.Contains(b, "poster") || !strings.Contains(b, "icon") {
			t.Fatal(b)
		}
	}
	if a, _ := f.s.Store.AppBySlug("demo"); a != nil {
		t.Fatal(a)
	}
	if got := f.deploy("?create=1&og_template=poster", "first"); got.OGTemplate != "poster" {
		t.Fatal(got)
	}
	f.want("POST", deployPath+"?og_template=nope", f.key, archive(t, map[string]string{"index.html": "wrong"}, false), 400)
	if got := f.deploy("?og_template=icon", "second"); got.OGTemplate != "icon" || got.Version != 2 {
		t.Fatal(got)
	}
	a, _ := f.s.Store.AppBySlug("demo")
	events, err := f.s.Store.Events(a.ID)
	if err != nil || !strings.Contains(events[0].Detail, `"og_template":"icon"`) {
		t.Fatal(events, err)
	}
	if got := f.deploy("", "third"); got.OGTemplate != "" || got.Version != 3 {
		t.Fatal(got)
	}
	if b := f.want("GET", "/_/api/v1/apps/demo", f.key, nil, 200); !strings.Contains(string(b), `"og_template":"icon"`) {
		t.Fatal(string(b))
	}
}
