package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/reorx/tinyhost/internal/api"
	"github.com/reorx/tinyhost/internal/bundle"
)

func downloadPath(slug string, n any) string {
	return fmt.Sprintf("/apps/%s/versions/%v/download", slug, n)
}

// zipEntries returns entry names in archive order and their contents.
func zipEntries(t *testing.T, body []byte) ([]string, map[string]string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	files := map[string]string{}
	for _, entry := range zr.File {
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, entry.Name)
		files[entry.Name] = string(b)
	}
	return names, files
}

// ownerDownload fetches a download as the logged-in Owner and checks the attachment headers.
func ownerDownload(t *testing.T, f *fixture, c *http.Cookie, slug string, n int) ([]string, map[string]string) {
	t.Helper()
	w := authReq(f, "admin.test", "GET", downloadPath(slug, n), "", c)
	if w.Code != 200 {
		t.Fatalf("GET %s: %d %s", downloadPath(slug, n), w.Code, w.Body.String())
	}
	h := w.Header()
	if h.Get("Content-Type") != "application/zip" ||
		h.Get("Content-Disposition") != fmt.Sprintf(`attachment; filename="%s-v%d.zip"`, slug, n) ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" ||
		h.Get("Content-Security-Policy") == "" {
		t.Fatalf("headers %v", h)
	}
	return zipEntries(t, w.Body.Bytes())
}

func downloadEvents(t *testing.T, f *fixture) []string {
	t.Helper()
	events, err := f.s.Store.Events("")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		if e.Action == "app.downloaded" {
			out = append(out, e.Actor+" "+e.Detail)
		}
	}
	return out
}

// Behavior: without an admin session a version download redirects to login, sends no archive and records nothing.
func TestOwnerDownloadRequiresLogin(t *testing.T) {
	f := setup(t)
	adminCookie(t, f)
	f.deploy("?create=1&visibility=public", "first")
	for _, method := range []string{"GET", "HEAD"} {
		w := authReq(f, "admin.test", method, downloadPath("demo", 1), "")
		if w.Code != 302 || w.Header().Get("Location") != "/login?next="+url.QueryEscape(downloadPath("demo", 1)) ||
			w.Header().Get("Content-Disposition") != "" || w.Header().Get("Content-Type") == "application/zip" {
			t.Fatalf("%s: %d %v", method, w.Code, w.Header())
		}
	}
	if got := downloadEvents(t, f); len(got) != 0 {
		t.Fatal(got)
	}
}

// Behavior: the Owner downloads any version of private, public and Owner-created Apps as an attachment zip; the first entry is .tinyhost/export.json, then tinyhost.json, the merged view in path order and the shadowed files.
func TestOwnerDownloadsAnyAppVersionAsZip(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1", "first")
	f.push("data/", "fresh")
	f.ownerApp("owner-app", "private")

	names, files := ownerDownload(t, f, c, "demo", 2)
	wantNames := []string{bundle.ExportManifestPath, "tinyhost.json", "app.js", "data/new.json", "index.html", bundle.ExportShadowedDir + "data/old.json"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("entries %q", names)
	}
	if files["index.html"] != "first" || files["app.js"] != "script" || files["data/new.json"] != "fresh" ||
		files[bundle.ExportShadowedDir+"data/old.json"] != "old" || files["tinyhost.json"] != "{\n  \"app\": \"demo\"\n}\n" {
		t.Fatalf("files %q", files)
	}
	var m api.ExportManifest
	if err := json.Unmarshal([]byte(files[bundle.ExportManifestPath]), &m); err != nil {
		t.Fatal(err)
	}
	if m.App.Slug != "demo" || m.App.Visibility != "private" || m.Version.Number != 2 || !m.Version.Current || len(m.Files) != 4 {
		t.Fatalf("export.json %+v", m)
	}

	consolePost(t, f, c, "/apps/demo/visibility", "visibility=public", 302)
	names, files = ownerDownload(t, f, c, "demo", 1)
	if !reflect.DeepEqual(names, []string{bundle.ExportManifestPath, "tinyhost.json", "app.js", "data/old.json", "index.html"}) || files["data/old.json"] != "old" {
		t.Fatalf("v1 %q %q", names, files)
	}

	_, files = ownerDownload(t, f, c, "owner-app", 1)
	if files["index.html"] != "owner" {
		t.Fatalf("owner app %q", files)
	}
}

// Behavior: a download GET is not Origin-checked, so a link followed from elsewhere still downloads; only the audit record is a side effect.
func TestOwnerDownloadIgnoresForeignOrigin(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1", "first")
	r := httptest.NewRequest("GET", "http://admin.test"+downloadPath("demo", 1), nil)
	r.Host = "admin.test"
	r.Header.Set("Origin", "http://evil.test")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// Behavior: missing versions, unknown or trashed Apps and malformed version numbers get the HTML error page with their status, no archive and no audit record.
func TestOwnerDownloadErrorsUseHTMLErrorPage(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1&visibility=public", "first")
	check := func(p string, status int) {
		t.Helper()
		w := authReq(f, "admin.test", "GET", p, "", c)
		if w.Code != status || !strings.Contains(w.Header().Get("Content-Type"), "text/html") ||
			!strings.Contains(w.Body.String(), "data-error-page") || w.Header().Get("Content-Disposition") != "" {
			t.Fatalf("%s: %d want %d %v %s", p, w.Code, status, w.Header(), w.Body.String())
		}
	}
	check(downloadPath("demo", 9), 404)
	check(downloadPath("missing-app", 1), 404)
	for _, n := range []string{"0", "-1", "01", "v1", "abc", "current", "99999999999"} {
		check(downloadPath("demo", n), 400)
	}
	consolePost(t, f, c, "/apps/demo/delete", "", 302)
	check(downloadPath("demo", 1), 404)
	if got := downloadEvents(t, f); len(got) != 0 {
		t.Fatal(got)
	}
}

// Behavior: each Owner GET download records app.downloaded by owner with the version and zip format, notifies OnEvent, and shows as 「下载版本」 on the events and App pages; HEAD sends the headers only and records nothing.
func TestOwnerDownloadIsAudited(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	var callbacks []Event
	f.s.OnEvent = func(e Event) { callbacks = append(callbacks, e) }
	f.deploy("?create=1", "first")
	a, err := f.s.Store.AppBySlug("demo")
	if err != nil || a == nil {
		t.Fatal(err)
	}
	w := authReq(f, "admin.test", "HEAD", downloadPath("demo", 1), "", c)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Disposition") != `attachment; filename="demo-v1.zip"` {
		t.Fatalf("HEAD %d %v", w.Code, w.Header())
	}
	if got := downloadEvents(t, f); len(got) != 0 {
		t.Fatal(got)
	}
	ownerDownload(t, f, c, "demo", 1)
	events, err := f.s.Store.Events(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e := events[0]; e.Actor != "owner" || e.Action != "app.downloaded" || e.Detail != `{"format":"zip","version":1}` {
		t.Fatalf("stored %+v", e)
	}
	last := callbacks[len(callbacks)-1]
	if last.Actor != "owner" || last.Action != "app.downloaded" || last.AppID != a.ID {
		t.Fatalf("callback %+v", last)
	}
	consolePage(t, f, c, "/events", "下载版本", "app.downloaded")
	consolePage(t, f, c, "/apps/demo", "下载版本")
}

// Behavior: every row of the version table, the main version included, links to its own zip download with the download attribute, and each link downloads that version.
func TestVersionTableLinksEachVersionDownload(t *testing.T) {
	f := setup(t)
	c := adminCookie(t, f)
	f.deploy("?create=1&visibility=public", "first")
	f.deploy("", "second")
	f.push("data/", "fresh")
	page := consolePage(t, f, c, "/apps/demo")
	for n := 1; n <= 3; n++ {
		link := fmt.Sprintf(`<a class="btn btn-sm" href="%s" download>`, downloadPath("demo", n))
		if strings.Count(page, link) != 1 {
			t.Fatalf("v%d link missing: %s", n, page)
		}
	}
	links := regexp.MustCompile(`href="(/apps/demo/versions/(\d+)/download)"`).FindAllStringSubmatch(page, -1)
	if len(links) != 3 {
		t.Fatalf("links %q", links)
	}
	for _, link := range links {
		var n int
		fmt.Sscan(link[2], &n)
		_, files := ownerDownload(t, f, c, "demo", n)
		var m api.ExportManifest
		if err := json.Unmarshal([]byte(files[bundle.ExportManifestPath]), &m); err != nil || m.Version.Number != n {
			t.Fatalf("%s: %v %+v", link[1], err, m.Version)
		}
	}
	if strings.Contains(page, "style=") || strings.Contains(page, "<style") {
		t.Fatal("inline style")
	}
}
