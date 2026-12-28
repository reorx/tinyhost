package server

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/reorx/tinyhost/internal/og"
	"github.com/reorx/tinyhost/internal/store"
)

type ShareOption struct {
	Name, Label, Note, URL string
	Current                bool
}

type ShareView struct {
	og.Shared
	Domain, Preview, ImageURL, RefreshURL string
	ExternalURL, ImageTag                 string
	Warnings                              []string
	Options                               []ShareOption
}

func shareImageURL(slug, preview, style string) string {
	path := "/apps/" + slug + "/share-image"
	q := url.Values{}
	if style != "" {
		q.Set("template", style)
	}
	if preview != "" {
		q.Set("preview", preview)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func (s *Server) shareHead(m contentMeta) (pageHead, int64, error) {
	file, err := s.Store.LookupVersionFile(m.version, "index.html")
	if err != nil || file == nil {
		return pageHead{}, 0, err
	}
	data, err := s.Blobs.Open(file.Blob)
	if err != nil {
		return pageHead{}, 0, err
	}
	defer data.Close()
	head, err := s.rewriteHead(m, file, data, s.mainURL(m.app.Slug))
	return head, file.Size, err
}

// A candidate is shown as it will appear at the main URL, without a preview badge.
func (s *Server) shareView(a *store.App, v *store.Version, preview string) (ShareView, error) {
	view := ShareView{Preview: preview}
	if v == nil {
		view.Warnings = append(view.Warnings, "发布后，这里会显示分享卡片。")
		return view, nil
	}
	if a.Visibility == "private" {
		view.Warnings = append(view.Warnings, "这个 App 是私有的，X 等平台打不开它，不会显示卡片。改成公开后，卡片是下面这样。")
	}
	m := contentMeta{app: a, version: v, segment: a.Slug}
	head, size, err := s.shareHead(m)
	if err != nil {
		return view, err
	}
	if size > 2<<20 {
		view.Warnings = append(view.Warnings, fmt.Sprintf("index.html 有 %.2f MB。X 只读 2 MB 以内的页面，可能不显示卡片。把脚本和图片拆成单独的文件。", float64(size)/(1<<20)))
	}
	if !head.hasDocument {
		view.Warnings = append(view.Warnings, "index.html 没有 <head>，补不了分享信息，分享时没有卡片。")
		return view, nil
	}
	view.Shared = og.ReadShared(head.out)
	main := s.mainURL(a.Slug)
	u, _ := url.Parse(main)
	view.Domain = u.Host
	view.ImageTag = head.imageTag
	if view.ImageTag != "" {
		s.authorImage(&view, m)
	}
	current := a.OGTemplate
	if !og.ValidTemplate(current) {
		current = og.TemplateDefault
	}
	for _, name := range og.Templates() {
		option := ShareOption{Name: name, URL: shareImageURL(a.Slug, preview, name), Current: name == current}
		switch name {
		case og.TemplateDefault:
			option.Label, option.Note = "纸卡", "白色卡片，带 tinyhost 标志"
		case og.TemplatePoster:
			option.Label, option.Note = "大字", "页面主题色铺满，标题放大"
		case og.TemplateIcon:
			option.Label, option.Note = "图标", "App 图标在左，标题和摘要在右"
		}
		if option.Current && view.ImageTag == "" {
			view.ImageURL = option.URL
		}
		view.Options = append(view.Options, option)
	}
	if preview == "" && a.Visibility == "public" {
		hash := sha256.Sum256([]byte(view.Title + "\x00" + view.Description + "\x00" + view.Image))
		view.RefreshURL = fmt.Sprintf("%s?v=%x", main, hash[:4])
	}
	return view, nil
}

func (s *Server) authorImage(view *ShareView, m contentMeta) {
	u, err := url.Parse(view.Image)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && !strings.EqualFold(u.Scheme+"://"+u.Host, s.appsOrigin()) {
		view.ExternalURL = view.Image
		view.Warnings = append(view.Warnings, "预览图在 "+u.Host+" 上，后台不加载外部图片。")
		return
	}
	file := s.localFile(m, view.Image)
	if file == nil {
		view.Warnings = append(view.Warnings, "页面写的预览图 "+view.Image+" 不在 App 包里，分享时没有图。")
		return
	}
	if file.Size > 5<<20 {
		view.Warnings = append(view.Warnings, fmt.Sprintf("预览图有 %.2f MB。X 只下载 5 MB 以内的图，可能不显示。", float64(file.Size)/(1<<20)))
	}
	if s.probeFile(file) == nil {
		view.Warnings = append(view.Warnings, "后台只能显示 PNG、JPEG、GIF 或 WebP 格式的预览图。")
		return
	}
	view.ImageURL = shareImageURL(m.app.Slug, view.Preview, "")
}

func (s *Server) shareVersion(a *store.App, hash string) (*store.Version, error) {
	if hash == "" {
		return s.Store.ResolveVersion(a.ID, 0)
	}
	p, err := s.Store.AppPreview(a.ID, hash)
	if err != nil {
		return nil, err
	}
	if p.Layer == nil || p.ExpiresAt <= s.now().Unix() {
		return nil, store.ErrPreviewNotFound
	}
	return s.previewVersion(a, p)
}

func (s *Server) shareImage(w http.ResponseWriter, r *http.Request) {
	s.lifecycle.RLock()
	defer s.lifecycle.RUnlock()
	a := s.consoleFindApp(w, r)
	if a == nil {
		return
	}
	q := r.URL.Query()
	style, hash := q.Get("template"), q.Get("preview")
	if q.Has("template") && !og.ValidTemplate(style) {
		s.adminError(w, "无效的分享样式", 400)
		return
	}
	v, err := s.shareVersion(a, hash)
	if errors.Is(err, store.ErrPreviewNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.consoleError(w, err)
		return
	}
	m := contentMeta{app: a, version: v, segment: a.Slug}
	if style != "" {
		a.OGTemplate = style
		s.fileOGImage(w, r, m, "index.html")
		return
	}
	head, _, err := s.shareHead(m)
	if err != nil {
		s.adminInternal(w, err)
		return
	}
	file := s.localFile(m, og.ReadShared(head.out).Image)
	if head.imageTag == "" || file == nil {
		http.NotFound(w, r)
		return
	}
	data, err := s.Blobs.Open(file.Blob)
	if err != nil {
		s.adminInternal(w, err)
		return
	}
	defer data.Close()
	info := og.ProbeImage(data)
	if info == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Type", info.MIMEType)
	http.ServeContent(w, r, file.Path, time.Time{}, data)
}
