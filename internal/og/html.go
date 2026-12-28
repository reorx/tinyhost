// Package og patches HTML response prefixes and draws social preview cards.
package og

import (
	"bytes"
	"cmp"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"
)

const HeadScanLimit = 256 << 10

type PageMeta struct {
	CanonicalURL  string
	FallbackTitle string
	FallbackDesc  string
	SiteName      string
	DefaultImage  string
}

type Extracted struct {
	Title       string
	Description string
	HasDocument bool
	ThemeColor  string
	Icons       []string
	BaseHref    string
	ImageTag    string // Original author tag, before Rewrite fills in missing OG values.
}

type Shared struct{ Title, Description, SiteName, Image string }

// ReadShared reads the first Open Graph values from a rewritten HTML prefix.
// The inserted tags may have expanded that prefix past HeadScanLimit.
func ReadShared(prefix []byte) Shared {
	m := scan(prefix).values
	return Shared{
		Title:       m["og:title"],
		Description: m["og:description"],
		SiteName:    m["og:site_name"],
		Image:       cmp.Or(m["og:image"], m["og:image:url"], m["og:image:secure_url"]),
	}
}

type link struct {
	key, value string
	start, end int
}

type head struct {
	insert, htmlStart, bodyStart int
	explicit                     bool
	base                         string
	values                       map[string]string
	links                        []link
	touchIcons, icons            []string
	theme                        string
	hasTheme, hasPlainTheme      bool
}

func clean(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	var b strings.Builder
	for _, ch := range s {
		if !unicode.IsControl(ch) {
			b.WriteRune(ch)
			limit--
			if limit == 0 {
				break
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func (h head) extract() Extracted {
	m := h.values
	var imageTag string
	for _, key := range []string{"og:image", "og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src"} {
		if m[key] != "" {
			imageTag = key
			break
		}
	}
	return Extracted{
		BaseHref:    h.base,
		ImageTag:    imageTag,
		Title:       clean(cmp.Or(m["og:title"], m["twitter:title"], m["title"]), 200),
		Description: clean(cmp.Or(m["og:description"], m["twitter:description"], m["description"]), 300),
		HasDocument: h.insert > 0,
		ThemeColor:  h.theme,
		Icons:       append(h.touchIcons, h.icons...),
	}
}

func Extract(prefix []byte) Extracted {
	return scan(prefix[:min(len(prefix), HeadScanLimit)]).extract()
}

func attr(t xhtml.Token, key string) string {
	for _, a := range t.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func scan(prefix []byte) head {
	h := head{values: make(map[string]string)}
	z := xhtml.NewTokenizer(bytes.NewReader(prefix))
	var pos, depth int
	var title bool
	var charset int
	for {
		kind := z.Next()
		start := pos
		pos += len(z.Raw())
		switch kind {
		case xhtml.ErrorToken:
			return h
		case xhtml.TextToken:
			if title && h.values["title"] == "" {
				h.values["title"] = strings.TrimSpace(string(z.Text()))
			}
			continue
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken, xhtml.EndTagToken:
		default:
			continue
		}
		t := z.Token()
		if t.Data == "template" {
			if kind != xhtml.EndTagToken {
				depth++
			} else if depth > 0 {
				depth--
			}
			continue
		}
		// The tokenizer itself consumes script, style and noscript as raw text.
		if depth > 0 {
			continue
		}
		if kind == xhtml.EndTagToken {
			if t.Data == "head" {
				return h
			}
			title = false
			continue
		}
		switch t.Data {
		case "html":
			h.htmlStart = pos
		case "body":
			if !h.explicit && h.htmlStart != 0 {
				h.insert = max(h.htmlStart, charset)
				h.bodyStart = start
			}
			return h
		case "head":
			if !h.explicit {
				h.insert, h.explicit = pos, true
				charset = 0
			}
		case "title":
			title = true
		case "link":
			h.icon(t)
		case "base":
			if h.base == "" {
				h.base = attr(t, "href")
			}
		case "meta":
			if charset == 0 && (attr(t, "charset") != "" || strings.EqualFold(attr(t, "http-equiv"), "content-type")) {
				charset = pos
				if h.explicit {
					h.insert = pos
				}
			}
			h.meta(t, start, pos)
		}
	}
}

func (h *head) icon(t xhtml.Token) {
	rel := strings.Fields(strings.ToLower(attr(t, "rel")))
	touch := slices.Contains(rel, "apple-touch-icon")
	if !touch && !slices.Contains(rel, "icon") {
		return
	}
	href := attr(t, "href")
	u, err := url.Parse(href)
	if err != nil || href == "" || u.Scheme == "data" {
		return
	}
	if strings.HasSuffix(strings.ToLower(u.Path), ".svg") || strings.EqualFold(attr(t, "type"), "image/svg+xml") {
		return
	}
	if touch {
		h.touchIcons = append(h.touchIcons, href)
	} else {
		h.icons = append(h.icons, href)
	}
}

func normalizeTheme(s string) string {
	if !strings.HasPrefix(s, "#") || len(s) != 4 && len(s) != 7 {
		return ""
	}
	if _, err := strconv.ParseUint(s[1:], 16, 24); err != nil {
		return ""
	}
	if len(s) == 4 {
		s = string([]byte{'#', s[1], s[1], s[2], s[2], s[3], s[3]})
	}
	return strings.ToLower(s)
}

func (h *head) meta(t xhtml.Token, start, end int) {
	value := attr(t, "content")
	if !h.hasPlainTheme && strings.EqualFold(attr(t, "name"), "theme-color") {
		media := slices.ContainsFunc(t.Attr, func(a xhtml.Attribute) bool { return a.Key == "media" })
		if !h.hasTheme || !media {
			h.theme = normalizeTheme(value)
			h.hasTheme, h.hasPlainTheme = true, !media
		}
	}
	if value == "" {
		return
	}
	recorded := false
	for _, name := range []string{"property", "name"} {
		key := strings.ToLower(attr(t, name))
		if key != "description" && !strings.HasPrefix(key, "og:") && !strings.HasPrefix(key, "twitter:") {
			continue
		}
		if h.values[key] == "" {
			h.values[key] = value
		}
		switch key {
		case "og:image", "og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src", "og:url":
			if !recorded {
				h.links = append(h.links, link{key, value, start, end})
				recorded = true
			}
		}
	}
}

type patch struct {
	start, end int
	text       string
}

// Locate only the raw content value inside a tokenizer-confirmed meta tag.
// Searching for the string "content=" could match another attribute's value.
func contentSpan(raw string) (int, int, bool) {
	const spaces = " \r\n\t\f"
	i := len("<meta")
	skip := func(set string) {
		for i < len(raw) && strings.IndexByte(set, raw[i]) >= 0 {
			i++
		}
	}
	for i < len(raw) {
		skip(spaces + "/")
		if i >= len(raw) || raw[i] == '>' {
			break
		}
		start := i
		i++
		for i < len(raw) && strings.IndexByte(spaces+"/=>", raw[i]) < 0 {
			i++
		}
		key := raw[start:i]
		skip(spaces)
		if i >= len(raw) || raw[i] != '=' {
			continue
		}
		i++
		skip(spaces)
		if i >= len(raw) {
			break
		}
		quote := raw[i]
		quoted := quote == '"' || quote == '\''
		if quoted {
			i++
		}
		start = i
		for i < len(raw) {
			if (quoted && raw[i] == quote) || (!quoted && strings.IndexByte(spaces+">", raw[i]) >= 0) {
				break
			}
			i++
		}
		if strings.EqualFold(key, "content") {
			return start, i, quoted
		}
		if quoted {
			i++
		}
	}
	return 0, 0, false
}

func (h head) resolve(prefix []byte, canonical string) []patch {
	base, err := url.Parse(canonical)
	if err != nil || base.Host == "" || len(canonical) > 8192 {
		return nil
	}
	if u, err := base.Parse(h.base); err == nil && len(h.base) <= 8192 && u.Scheme == base.Scheme && strings.EqualFold(u.Host, base.Host) && u.User == nil {
		base = u
	}
	var edits []patch
	budget := HeadScanLimit
	for i, l := range h.links {
		rel, err := url.Parse(l.value)
		if err != nil || rel.IsAbs() {
			continue
		}
		absolute := base.ResolveReference(rel).String()
		if len(absolute) > 8192 || len(absolute) > budget {
			continue
		}
		a, b, quoted := contentSpan(string(prefix[l.start:l.end]))
		if b <= a {
			continue
		}
		value := html.EscapeString(absolute)
		if !quoted && strings.ContainsAny(value, " \t\r\n=\x60") {
			value = `"` + value + `"`
		}
		edits = append(edits, patch{l.start + a, l.start + b, value})
		budget -= len(absolute)
		h.links[i].value = absolute
	}
	return edits
}

func (h head) defaults(page PageMeta, probe func(string) *ImageInfo) (string, *patch) {
	var tags strings.Builder
	add := func(key, value string) {
		if h.values[key] != "" || value == "" {
			return
		}
		attr := "property"
		if strings.HasPrefix(key, "twitter:") {
			attr = "name"
		}
		tags.WriteString(`<meta ` + attr + `="` + key + `" content="` + html.EscapeString(value) + `">`)
	}
	var image, twitter string
	var count, after int
	for _, l := range h.links {
		switch l.key {
		case "og:image", "og:image:url", "og:image:secure_url":
			if l.key != "og:image:secure_url" {
				count++
			}
			if image == "" || (l.key == "og:image" && after == 0) {
				image = l.value
			}
			if l.key == "og:image" {
				after = l.end
			}
		case "twitter:image", "twitter:image:src":
			twitter = cmp.Or(twitter, l.value)
		}
	}
	insertImage := image == ""
	needsDimensions := h.values["og:image:width"] == "" || h.values["og:image:height"] == "" || h.values["og:image:type"] == ""
	var info *ImageInfo
	if insertImage && twitter == "" && page.DefaultImage != "" {
		image = page.DefaultImage
		info = &ImageInfo{CardWidth, CardHeight, "image/png"}
	} else if probe != nil && needsDimensions && ((count == 1 && after > 0) || (insertImage && twitter != "")) {
		info = probe(cmp.Or(image, twitter))
	}
	image = cmp.Or(image, twitter)
	if len(image) > 8192 {
		image = ""
	}
	image = clean(image, 8192)
	var adjacent *patch
	if insertImage {
		add("og:image", image)
	}
	if info != nil {
		add("og:image:width", strconv.Itoa(info.Width))
		add("og:image:height", strconv.Itoa(info.Height))
		add("og:image:type", clean(info.MIMEType, 64))
		if after > 0 && tags.Len() > 0 {
			adjacent = &patch{after, after, tags.String()}
			tags.Reset()
		}
	}
	meta := h.extract()
	add("og:type", "website")
	add("og:site_name", clean(page.SiteName, 100))
	add("og:url", clean(page.CanonicalURL, 8192))
	add("og:title", clean(cmp.Or(meta.Title, page.FallbackTitle), 200))
	add("og:description", clean(cmp.Or(meta.Description, page.FallbackDesc), 300))
	if image != "" {
		add("twitter:card", "summary_large_image")
		if twitter == "" {
			add("twitter:image", image)
		}
	}
	return tags.String(), adjacent
}

// Rewrite returns the original prefix when no edit is necessary.
func Rewrite(prefix []byte, page PageMeta, probeLocal func(string) *ImageInfo) ([]byte, bool) {
	h := scan(prefix[:min(len(prefix), HeadScanLimit)])
	if h.insert == 0 {
		return prefix, false
	}
	edits := h.resolve(prefix, page.CanonicalURL)
	tags, adjacent := h.defaults(page, probeLocal)
	if adjacent != nil {
		edits = append(edits, *adjacent)
	}
	if tags != "" {
		if !h.explicit {
			edits = append(edits, patch{h.htmlStart, h.htmlStart, "<head>"})
		}
		edits = append(edits, patch{h.insert, h.insert, tags})
		if !h.explicit {
			edits = append(edits, patch{h.bodyStart, h.bodyStart, "</head>"})
		}
	}
	if len(edits) == 0 {
		return prefix, false
	}
	slices.SortStableFunc(edits, func(a, b patch) int { return a.start - b.start })
	var out bytes.Buffer
	pos := 0
	for _, p := range edits {
		out.Write(prefix[pos:p.start])
		out.WriteString(p.text)
		pos = p.end
	}
	out.Write(prefix[pos:])
	return out.Bytes(), true
}
