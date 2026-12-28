package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reorx/tinyhost/internal/og"
)

// Behavior: deploy rejects unsupported styles and conflicting flags before upload, and conveys the style on create and update.
func TestDeployOGTemplateChecksBeforeUploading(t *testing.T) {
	f := setup(t)
	for _, args := range [][]string{{"--og-template=bad"}, {"--og-template="}, {"--og-template", "poster", "--no-promote"}} {
		code, _, stderr := run(append([]string{"deploy", f.site, "--app", "demo", "--create"}, args...)...)
		if code == 0 || f.requests.Load() != 0 || !strings.Contains(stderr, "--og-template") {
			t.Fatal(code, stderr)
		}
	}
	out := f.ok("deploy", f.site, "--app", "demo", "--create", "--og-template", "icon", "--json")
	if previewDoc(t, out)["og_template"] != "icon" {
		t.Fatal(out)
	}
	checkGolden(t, "deploy-og-template", out)
	for _, style := range og.Templates() {
		out = f.ok("deploy", f.site, "--og-template="+style, "--json")
		if previewDoc(t, out)["og_template"] != style {
			t.Fatal(out)
		}
	}
}

// Behavior: older servers can publish successfully without applying a style. Warn on stderr only if requested.
func TestDeployOGTemplateWarnsForOldServer(t *testing.T) {
	f := setup(t)
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"app":"demo","version":1}`)
	}))
	defer old.Close()
	t.Setenv("TINYHOST_SERVER", old.URL)
	for _, style := range []bool{true, false} {
		args := []string{"deploy", f.site, "--app", "demo", "--json"}
		if style {
			args = append(args, "--og-template", "icon")
		}
		code, out, stderr := run(args...)
		if code != 0 || previewDoc(t, out)["app"] != "demo" || strings.Contains(stderr, "样式没有改") != style {
			t.Fatal(code, out, stderr)
		}
	}
}
