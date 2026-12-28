package server

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/reorx/tinyhost/internal/og"
	"github.com/reorx/tinyhost/internal/slug"
	"github.com/reorx/tinyhost/internal/store"
)

// A nil app denotes a temporary preview. Never carry its local source path.
type contentMeta struct {
	app     *store.App
	version *store.Version
	ref     slug.Ref
	segment string
	digest  string // Non-empty only when requesting the image itself.
}

func (m contentMeta) prefix() string {
	if m.app == nil {
		return "/_p/" + m.segment + "/"
	}
	return "/" + m.segment + "/"
}

func (s *Server) appsOrigin() string {
	return strings.TrimRight(s.Config.AppsURL, "/")
}

func (s *Server) rootOGCard() og.Card {
	u, _ := url.Parse(s.appsOrigin())
	return og.Card{
		SiteName:    "tinyhost",
		Title:       "tinyhost",
		Description: "给 Agent 用的静态网站发布服务。先安装 CLI，再读 tinyhost skill。",
		DisplayURL:  u.Host + "/",
	}
}

// Use the resolved file for the card, so aliases like /docs/ and /docs/index.html
// produce a digest that can also be reconstructed from the image route.
func (s *Server) pageOGCard(m contentMeta, name string, extracted og.Extracted) og.Card {
	u, _ := url.Parse(s.appsOrigin())
	if path.Base(name) == "index.html" {
		name = strings.TrimSuffix(name, "index.html")
	}
	u.Path = m.prefix() + name
	display := u.Host + u.Path
	title, badge := "tinyhost preview", "Preview"
	if m.app != nil {
		title = cmp.Or(m.version.Manifest.Title, m.app.Title, m.app.Slug)
		if m.ref.Preview == "" {
			badge = ""
			if m.ref.Version != 0 {
				badge = fmt.Sprintf("v%d", m.ref.Version)
			}
		}
	}
	card := og.Card{
		Title:       cmp.Or(extracted.Title, title),
		Description: extracted.Description,
		SiteName:    "tinyhost",
		DisplayURL:  display,
		Badge:       badge,
	}
	if m.app != nil && og.ValidTemplate(m.app.OGTemplate) {
		card.Template = m.app.OGTemplate
		if card.Template != og.TemplateDefault {
			card.Seed, card.Accent = m.app.Slug, extracted.ThemeColor
		}
		if card.Template == og.TemplateIcon {
			if base, err := u.Parse(extracted.BaseHref); err == nil {
				u = base
			}
			card.Icon = s.pageIcon(m, u, extracted.Icons)
		}
	}
	return card
}

func (s *Server) pageIcon(m contentMeta, base *url.URL, hrefs []string) og.Icon {
	// Bound database lookups even when an untrusted head contains thousands of links.
	for _, href := range hrefs[:min(len(hrefs), 32)] {
		u, err := base.Parse(href)
		if err != nil {
			continue
		}
		file := s.localFile(m, u.String())
		if file == nil || file.Size > 2<<20 {
			continue
		}
		info := s.probeFile(file)
		if info != nil && info.Width <= 2048 && info.Height <= 2048 {
			return og.Icon{Key: file.Blob, Open: func() (io.ReadCloser, error) {
				return s.Blobs.Open(file.Blob)
			}}
		}
	}
	return og.Icon{}
}

func (s *Server) localFile(m contentMeta, absolute string) *store.File {
	u, err := url.Parse(absolute)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme+"://"+u.Host, s.appsOrigin()) {
		return nil
	}
	name, ok := strings.CutPrefix(u.Path, m.prefix())
	if !ok || !validContentPath(name) || path.Clean(name) != name {
		return nil
	}
	file, err := s.Store.LookupVersionFile(m.version, name)
	if err != nil {
		return nil
	}
	return file
}

func (s *Server) probeFile(file *store.File) *og.ImageInfo {
	if file == nil {
		return nil
	}
	data, err := s.Blobs.Open(file.Blob)
	if err != nil {
		return nil
	}
	defer data.Close()
	return og.ProbeImage(data)
}

// An outer SectionReader supplies Seek (including SeekEnd for ServeContent).
// The tail stays on disk and starts at the original, unpatched boundary.
type patchedHTML struct {
	prefix []byte
	tail   *io.SectionReader
}

func (p patchedHTML) ReadAt(b []byte, off int64) (int, error) {
	n := 0
	if off < int64(len(p.prefix)) {
		n = copy(b, p.prefix[off:])
		if n == len(b) {
			return n, nil
		}
	}
	k, err := p.tail.ReadAt(b[n:], off+int64(n)-int64(len(p.prefix)))
	return n + k, err
}

func readPrefix(data *os.File, size int64) ([]byte, error) {
	b := make([]byte, min(size, og.HeadScanLimit))
	_, err := data.ReadAt(b, 0)
	return b, err
}

type pageHead struct {
	out         []byte
	offset      int64
	changed     bool
	hasDocument bool
	imageTag    string
}

// Both public responses and the console use the same patched HTML, including
// the canonical URL and any author-supplied metadata.
func (s *Server) rewriteHead(m contentMeta, file *store.File, data *os.File, canonical string) (pageHead, error) {
	prefix, err := readPrefix(data, file.Size)
	if err != nil {
		return pageHead{}, err
	}
	extracted := og.Extract(prefix)
	card := s.pageOGCard(m, file.Path, extracted)
	kind := "c"
	if m.app == nil {
		kind = "p"
	}
	image := url.URL{Path: "/_/og/" + kind + "/" + card.Digest() + "/" + m.segment + "/" + file.Path + ".png"}
	page := og.PageMeta{
		CanonicalURL:  canonical,
		FallbackTitle: card.Title,
		FallbackDesc:  cmp.Or(card.Description, card.DisplayURL),
		SiteName:      card.SiteName,
		DefaultImage:  s.appsOrigin() + image.EscapedPath(),
	}
	out, changed := og.Rewrite(prefix, page, func(absolute string) *og.ImageInfo {
		return s.probeFile(s.localFile(m, absolute))
	})
	return pageHead{out, int64(len(prefix)), changed, extracted.HasDocument, extracted.ImageTag}, nil
}

func (s *Server) serveHTML(w http.ResponseWriter, r *http.Request, m contentMeta, file *store.File, data *os.File) {
	head, err := s.rewriteHead(m, file, data, s.appsOrigin()+r.URL.EscapedPath())
	if err != nil {
		s.internal(w, err)
		return
	}
	if !head.changed {
		http.ServeContent(w, r, file.Path, time.Time{}, data)
		return
	}
	// Version bundles are immutable, but injected metadata follows the App.
	if m.ref.Version != 0 && w.Header().Get("Cache-Control") != "private, no-cache" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	out := head.out
	h := sha256.New()
	io.WriteString(h, file.Blob+"\x00")
	h.Write(out)
	w.Header().Set("ETag", fmt.Sprintf(`"og-%x"`, h.Sum(nil)[:16]))
	offset := head.offset
	tail := io.NewSectionReader(data, offset, file.Size-offset)
	body := io.NewSectionReader(patchedHTML{out, tail}, 0, int64(len(out))+tail.Size())
	http.ServeContent(w, r, file.Path, time.Time{}, body)
}

func (s *Server) ogImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/_/og/"), ".png")
	parts := strings.SplitN(raw, "/", 4)
	if !ok || len(parts) < 2 || len(parts[1]) != 16 || strings.Trim(parts[1], "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	if parts[0] == "root" && len(parts) == 2 {
		s.sendOG(w, r, s.rootOGCard(), parts[1])
		return
	}
	if len(parts) != 4 || parts[2] == "" || parts[3] == "" || strings.HasPrefix(parts[3], "/") || path.Clean(parts[3]) != parts[3] {
		http.NotFound(w, r)
		return
	}
	m := contentMeta{segment: parts[2], digest: parts[1]}
	switch parts[0] {
	case "p":
		s.previewFiles(w, r, m, parts[3], true)
	case "c":
		ref, err := slug.ParseRef(m.segment)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		m.ref = ref
		s.appContent(w, r, m, parts[3])
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) fileOGImage(w http.ResponseWriter, r *http.Request, m contentMeta, name string) {
	file, err := s.Store.LookupVersionFile(m.version, name)
	if err != nil {
		s.internal(w, err)
		return
	}
	if file == nil || !strings.HasPrefix(contentType(file.Path), "text/html") {
		http.NotFound(w, r)
		return
	}
	data, err := s.Blobs.Open(file.Blob)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer data.Close()
	prefix, err := readPrefix(data, file.Size)
	if err != nil {
		s.internal(w, err)
		return
	}
	s.sendOG(w, r, s.pageOGCard(m, file.Path, og.Extract(prefix)), m.digest)
}

func (s *Server) sendOG(w http.ResponseWriter, r *http.Request, card og.Card, requested string) {
	s.ogOnce.Do(func() { s.renderer, s.ogErr = og.NewRenderer(64) })
	if s.ogErr != nil {
		s.internal(w, s.ogErr)
		return
	}
	data, err := s.renderer.RenderPNG(card)
	if err != nil {
		s.internal(w, err)
		return
	}
	digest := card.Digest()
	if cache := w.Header().Get("Cache-Control"); cache != "private, no-cache" && cache != "no-store" {
		cache := "no-cache"
		if digest == requested {
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+digest+`"`)
	http.ServeContent(w, r, "card.png", time.Time{}, bytes.NewReader(data))
}
