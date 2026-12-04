package server

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/reorx/tinyhost/internal/api"
	"github.com/reorx/tinyhost/internal/bundle"
	"github.com/reorx/tinyhost/internal/store"
	"github.com/reorx/tinyhost/internal/token"
	"github.com/reorx/tinyhost/internal/version"
)

func archivePath(slug, n string) string {
	return "/_/api/v1/apps/" + slug + "/versions/" + n + "/archive"
}

// rawGet returns transport and body read errors instead of failing the test.
func (f *fixture) rawGet(method, p, key string) (*http.Response, []byte, error) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.http.URL+p, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Host = "apps.test"
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return res, body, err
}

type pulled struct {
	files    map[string]string
	shadowed map[string]string
	tinyhost string
	manifest api.ExportManifest
	raw      map[string]any
}

func readPulled(t *testing.T, body []byte) pulled {
	t.Helper()
	out := pulled{files: map[string]string{}, shadowed: map[string]string{}}
	contents, err := bundle.ReadExport(bytes.NewReader(body), func(name string, r io.Reader) error {
		b, err := io.ReadAll(r)
		switch {
		case name == bundle.ExportManifestPath:
		case name == "tinyhost.json":
			out.tinyhost = string(b)
		case strings.HasPrefix(name, bundle.ExportShadowedDir):
			out.shadowed[strings.TrimPrefix(name, bundle.ExportShadowedDir)] = string(b)
		default:
			out.files[name] = string(b)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(contents.Manifest, &out.manifest); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(contents.Manifest, &out.raw); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fixture) pull(p, key string) (pulled, http.Header) {
	f.t.Helper()
	res, body, err := f.rawGet("GET", p, key)
	if err != nil {
		f.t.Fatal(err)
	}
	if res.StatusCode != 200 {
		f.t.Fatalf("GET %s: %d %s", p, res.StatusCode, body)
	}
	return readPulled(f.t, body), res.Header
}

func (f *fixture) clientID(key string) string {
	f.t.Helper()
	c, err := f.s.Store.ClientByTokenHash(token.Hash(key))
	if err != nil || c == nil {
		f.t.Fatalf("client: %v", err)
	}
	return c.ID
}

func errorCode(t *testing.T, body []byte) api.ErrorDetail {
	t.Helper()
	var out api.Error
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out.Error
}

// ownerApp creates an app as the Owner would, with one published version.
func (f *fixture) ownerApp(slug, visibility string) {
	f.t.Helper()
	a, err := f.s.Store.CreateApp(slug, "", visibility, "owner")
	if err != nil {
		f.t.Fatal(err)
	}
	layer := &store.Layer{}
	if err = f.s.layerSink(layer, "")("index.html", strings.NewReader("owner")); err != nil {
		f.t.Fatal(err)
	}
	if _, err = f.s.Store.CommitAppVersion(a.ID, layer, bundle.Manifest{}, "", "owner", true); err != nil {
		f.t.Fatal(err)
	}
}

// Behavior: any Agent downloads a public App version as tar.gz with attachment headers and the restored tinyhost.json.
func TestPublicAppDownloadableByAnyAgent(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1&visibility=public", "hello")
	got, h := f.pull(archivePath("demo", "1"), f.other)
	if h.Get("Content-Type") != "application/gzip" || h.Get("Content-Disposition") != `attachment; filename="demo-v1.tar.gz"` ||
		h.Get("X-Tinyhost-Version") != version.Version || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers %v", h)
	}
	want := map[string]string{"index.html": "hello", "app.js": "script", "data/old.json": "old"}
	if !reflect.DeepEqual(got.files, want) || len(got.shadowed) != 0 {
		t.Fatalf("files %q shadowed %q", got.files, got.shadowed)
	}
	if got.tinyhost != "{\n  \"app\": \"demo\"\n}\n" {
		t.Fatalf("tinyhost.json %q", got.tinyhost)
	}
}

// Behavior: a private App is downloadable only by its creator; other Agents get 403 download_forbidden pointing to the Owner.
func TestPrivateAppDownloadOnlyByCreator(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1", "secret")
	if got, _ := f.pull(archivePath("demo", "current"), f.key); got.files["index.html"] != "secret" {
		t.Fatalf("creator: %q", got.files)
	}
	for _, n := range []string{"1", "current", "bad"} {
		body := f.want("GET", archivePath("demo", n), f.other, nil, 403)
		e := errorCode(t, body)
		if e.Code != "download_forbidden" || !strings.Contains(e.Hint, "Owner") || bytes.Contains(body, []byte("secret")) {
			t.Fatalf("%s: %s", n, body)
		}
	}
	// Content routes still ignore Bearer tokens for private Apps.
	f.want("GET", "/demo/", f.key, nil, 401)
}

// Behavior: Owner-created private Apps are forbidden to Agents while Owner-created public Apps are downloadable.
func TestOwnerAppsFollowVisibility(t *testing.T) {
	f := setup(t)
	f.ownerApp("owned", "private")
	f.ownerApp("shared", "public")
	if e := errorCode(t, f.want("GET", archivePath("owned", "1"), f.key, nil, 403)); e.Code != "download_forbidden" {
		t.Fatalf("%+v", e)
	}
	if got, _ := f.pull(archivePath("shared", "1"), f.key); got.files["index.html"] != "owner" {
		t.Fatalf("%q", got.files)
	}
}

// Behavior: download requires a token, a live App and a valid existing version, checked in that order.
func TestDownloadErrors(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1&visibility=public", "hello")
	if _, err := f.s.Store.CreateApp("empty", "", "public", f.clientID(f.key)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path, key string
		status    int
		code      string
	}{
		{archivePath("demo", "1"), "", 401, "unauthorized"},
		{archivePath("nope", "1"), f.key, 404, "app_not_found"},
		{archivePath("nope", "bad"), f.key, 404, "app_not_found"},
		{archivePath("demo", "9"), f.key, 404, "version_not_found"},
		{archivePath("empty", "current"), f.key, 404, "version_not_found"},
		{archivePath("empty", "1"), f.key, 404, "version_not_found"},
	}
	for _, n := range []string{"0", "-1", "01", "v1", "abc", "1.0", "currentx", "99999999999999999999"} {
		cases = append(cases, struct {
			path, key string
			status    int
			code      string
		}{archivePath("demo", url.PathEscape(n)), f.key, 400, "bad_request"})
	}
	for _, c := range cases {
		res, body, err := f.rawGet("GET", c.path, c.key)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != c.status || errorCode(t, body).Code != c.code || res.Header.Get("X-Tinyhost-Version") != version.Version {
			t.Fatalf("%s: %d %s", c.path, res.StatusCode, body)
		}
	}
	f.want("DELETE", "/_/api/v1/apps/demo", f.key, nil, 200)
	if e := errorCode(t, f.want("GET", archivePath("demo", "1"), f.key, nil, 404)); e.Code != "app_not_found" {
		t.Fatalf("trashed: %+v", e)
	}
}

// Behavior: current follows the main pointer, including after promote, and export.json marks whether the version is current.
func TestDownloadCurrentFollowsMain(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1&visibility=public", "one")
	f.deploy("", "two")
	got, h := f.pull(archivePath("demo", "current"), f.key)
	if got.manifest.Version.Number != 2 || !got.manifest.Version.Current || got.files["index.html"] != "two" ||
		h.Get("Content-Disposition") != `attachment; filename="demo-v2.tar.gz"` {
		t.Fatalf("%+v %v", got.manifest.Version, h)
	}
	f.want("POST", "/_/api/v1/apps/demo/promote", f.key, []byte(`{"version":1}`), 200)
	if got, _ = f.pull(archivePath("demo", "current"), f.key); got.manifest.Version.Number != 1 || got.files["index.html"] != "one" {
		t.Fatalf("%+v", got.manifest.Version)
	}
	if got, _ = f.pull(archivePath("demo", "2"), f.key); got.manifest.Version.Current {
		t.Fatal("v2 is no longer current")
	}
}

// Behavior: data versions removed by GC are no longer downloadable.
func TestGCPrunedDataVersionIsNotDownloadable(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1&visibility=public", "one")
	for i := 0; i < 22; i++ {
		f.push("data/", "new")
	}
	f.gc()
	if e := errorCode(t, f.want("GET", archivePath("demo", "2"), f.key, nil, 404)); e.Code != "version_not_found" {
		t.Fatalf("%+v", e)
	}
	f.pull(archivePath("demo", "1"), f.key)
	f.pull(archivePath("demo", "23"), f.key)
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, content := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// Behavior: a packed directory published with an overlay downloads as what @vN serves, keeps covered files under .tinyhost/shadowed/, and the zip variant unpacks to the same merged view.
func TestDownloadRoundTripsPublishedDirectory(t *testing.T) {
	f := setup(t)
	var events []Event
	f.s.OnEvent = func(e Event) { events = append(events, e) }
	long := strings.Repeat("nested/", 16) + "page.html"
	manifest := "{\n  \"app\": \"demo\",\n  \"title\": \"报告\",\n  \"data\": {\n    \"data/\": \"数据\"\n  }\n}\n"
	served := map[string]string{
		"index.html":   `<link href="css/a.css">`,
		"css/a.css":    "body{}",
		"中文/页面.html":   "你好",
		long:           "long",
		"empty.txt":    "",
		"database.txt": "not covered",
	}
	original := map[string]string{"data/old.json": "old", "data/keep.json": "keep", "tinyhost.json": manifest,
		".DS_Store": "junk", "node_modules/x.js": "dep"}
	for p, c := range served {
		original[p] = c
	}
	root := t.TempDir()
	writeTree(t, root, original)
	packed, _, err := bundle.Pack(root)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(packed)
	payload, err := os.ReadFile(packed)
	if err != nil {
		t.Fatal(err)
	}
	f.want("POST", "/_/api/v1/apps/demo/deploys?create=1&visibility=public", f.key, payload, 201)
	f.push("data/", "fresh")

	got, _ := f.pull(archivePath("demo", "2"), f.key)
	wantFiles := map[string]string{"data/new.json": "fresh"}
	for p, c := range served {
		wantFiles[p] = c
	}
	if !reflect.DeepEqual(got.files, wantFiles) {
		t.Fatalf("files\n got %q\nwant %q", got.files, wantFiles)
	}
	if !reflect.DeepEqual(got.shadowed, map[string]string{"data/old.json": "old", "data/keep.json": "keep"}) {
		t.Fatalf("shadowed %q", got.shadowed)
	}
	if got.tinyhost != manifest {
		t.Fatalf("tinyhost.json %q", got.tinyhost)
	}
	for p, c := range got.files {
		f.content("/demo@v2/"+escapePath(p), c)
	}

	m := got.manifest
	other := f.clientID(f.other)
	if m.Format != 1 || m.ServerVersion != version.Version || m.ExportedAt != f.now.Unix() ||
		m.App != (api.ExportApp{Slug: "demo", Title: "报告", Visibility: "public", MainURL: "http://apps.test/demo/"}) ||
		m.Version.Number != 2 || m.Version.Kind != "data" || m.Version.DataDir == nil || *m.Version.DataDir != "data/" ||
		m.Version.CreatedBy != other || !m.Version.Current ||
		len(m.Overlays) != 1 || m.Overlays[0].Dir != "data/" || m.Overlays[0].PushedBy != other {
		t.Fatalf("export.json %+v", m)
	}
	var keys, appKeys []string
	for k := range got.raw {
		keys = append(keys, k)
	}
	for k := range got.raw["app"].(map[string]any) {
		appKeys = append(appKeys, k)
	}
	sort.Strings(keys)
	sort.Strings(appKeys)
	if strings.Join(keys, ",") != "app,exported_at,files,format,overlays,server_version,version" ||
		strings.Join(appKeys, ",") != "main_url,slug,title,visibility" {
		t.Fatalf("export.json keys %v app keys %v", keys, appKeys)
	}
	var paths []string
	for _, file := range m.Files {
		paths = append(paths, file.Source+":"+file.Path)
	}
	wantPaths := []string{"app:css/a.css", "overlay:data/new.json", "app:database.txt", "app:empty.txt", "app:index.html", "app:" + long,
		"app:中文/页面.html", "shadowed:data/keep.json", "shadowed:data/old.json"}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("files order %q", paths)
	}

	a, err := f.s.Store.AppBySlug("demo")
	if err != nil {
		t.Fatal(err)
	}
	e, err := f.s.prepareExport(a.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.s.sendExport(rec, httptest.NewRequest("GET", "/", nil), e, exportZip, "owner")
	if rec.Header().Get("Content-Type") != "application/zip" || rec.Header().Get("Content-Disposition") != `attachment; filename="demo-v2.zip"` {
		t.Fatalf("zip headers %v", rec.Header())
	}
	zipFiles := map[string]string{}
	summary, err := bundle.UnpackZip(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()), bundle.Limits{RequireIndex: true}, func(p string, r io.Reader) error {
		b, err := io.ReadAll(r)
		zipFiles[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(zipFiles, wantFiles) || summary.Manifest.Title != "报告" ||
		!reflect.DeepEqual(summary.Skipped, []string{bundle.ExportManifestPath, ".tinyhost/shadowed/data/keep.json", ".tinyhost/shadowed/data/old.json"}) {
		t.Fatalf("zip %q skipped %q", zipFiles, summary.Skipped)
	}
	if len(events) < 2 || events[len(events)-1].Actor != "owner" || events[len(events)-1].Detail != `{"format":"zip","version":2}` {
		t.Fatalf("events %+v", events)
	}
}

// Behavior: each GET download records app.downloaded with the Agent, version and format before sending.
func TestDownloadRecordsAuditEvent(t *testing.T) {
	f := setup(t)
	var events []Event
	f.s.OnEvent = func(e Event) { events = append(events, e) }
	f.deploy("?create=1&visibility=public", "hello")
	f.pull(archivePath("demo", "current"), f.other)
	a, err := f.s.Store.AppBySlug("demo")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := f.s.Store.Events(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	other := f.clientID(f.other)
	if stored[0].Action != "app.downloaded" || stored[0].Actor != other || stored[0].Detail != `{"format":"tar.gz","version":1}` {
		t.Fatalf("stored %+v", stored[0])
	}
	last := events[len(events)-1]
	if last.Action != "app.downloaded" || last.Actor != other || last.AppID != a.ID {
		t.Fatalf("callback %+v", last)
	}
}

func removeBlobs(t *testing.T, f *fixture) {
	t.Helper()
	err := f.s.Blobs.Walk(func(hash string, _ os.FileInfo) error { return f.s.Blobs.Remove(hash) })
	if err != nil {
		t.Fatal(err)
	}
}

// Behavior: HEAD answers with download headers but never packs blobs or records an audit event.
func TestHeadDownloadDoesNotPack(t *testing.T) {
	f := setup(t)
	f.deploy("?create=1&visibility=public", "hello")
	removeBlobs(t, f)
	res, body, err := f.rawGet("HEAD", archivePath("demo", "1"), f.key)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || len(body) != 0 || res.Header.Get("Content-Disposition") != `attachment; filename="demo-v1.tar.gz"` {
		t.Fatalf("%d %v %q", res.StatusCode, res.Header, body)
	}
	if res, _, _ = f.rawGet("HEAD", archivePath("demo", "9"), f.key); res.StatusCode != 404 {
		t.Fatalf("missing version HEAD: %d", res.StatusCode)
	}
	events, err := f.s.Store.Events("")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Action == "app.downloaded" {
			t.Fatalf("HEAD recorded %+v", e)
		}
	}
}

// Behavior: when a blob vanishes or changes mid-stream the client gets a transport error or an archive that fails verification, never a valid one.
func TestDownloadAbortsWhenBlobIsBroken(t *testing.T) {
	big := make([]byte, 1<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	for name, breakBlob := range map[string]func(path string) error{
		"missing":  os.Remove,
		"tampered": func(path string) error { return os.WriteFile(path, []byte("ZZZ"), 0600) },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			payload := archive(t, map[string]string{"a.bin": string(big), "index.html": "hello", "z.txt": "end"}, false)
			f.want("POST", "/_/api/v1/apps/demo/deploys?create=1&visibility=public", f.key, payload, 201)
			sum := sha256.Sum256([]byte("hello"))
			blob, err := f.s.Blobs.Open(hex.EncodeToString(sum[:]))
			if err != nil {
				t.Fatal(err)
			}
			blob.Close()
			if err = breakBlob(blob.Name()); err != nil {
				t.Fatal(err)
			}
			res, body, err := f.rawGet("GET", archivePath("demo", "1"), f.key)
			if err == nil {
				if res.StatusCode == 200 {
					_, err = bundle.ReadExport(bytes.NewReader(body), func(string, io.Reader) error { return nil })
				}
				if err == nil {
					t.Fatalf("client got a complete archive: %d", res.StatusCode)
				}
			}
			t.Log(err)
		})
	}
}

// Behavior: a slow download does not hold the upload/GC lifecycle lock while streaming.
func TestDownloadDoesNotHoldLifecycleLock(t *testing.T) {
	f := setup(t)
	big := make([]byte, 24<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	payload := archive(t, map[string]string{"index.html": "hi", "a.bin": string(big[:12<<20]), "b.bin": string(big[12<<20:])}, false)
	f.want("POST", "/_/api/v1/apps/demo/deploys?create=1&visibility=public", f.key, payload, 201)
	req, err := http.NewRequest("GET", f.http.URL+archivePath("demo", "1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "apps.test"
	req.Header.Set("Authorization", "Bearer "+f.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	head := make([]byte, 4096)
	if _, err = io.ReadFull(res.Body, head); err != nil {
		t.Fatal(err)
	}
	// The handler is now blocked writing the rest of a 24MiB response.
	if !f.s.lifecycle.TryLock() {
		t.Fatal("download holds the lifecycle lock while streaming")
	}
	f.s.lifecycle.Unlock()
	f.gc()
	if _, err = bundle.ReadExport(io.MultiReader(bytes.NewReader(head), res.Body), func(string, io.Reader) error { return nil }); err != nil {
		t.Fatalf("download after GC: %v", err)
	}
}
