package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/reorx/tinyhost/internal/api"
	"github.com/reorx/tinyhost/internal/bundle"
	"github.com/reorx/tinyhost/internal/store"
	"github.com/reorx/tinyhost/internal/version"
)

// Download formats; the value is also the file extension and the audit detail.
const (
	exportTarGz = "tar.gz"
	exportZip   = "zip"
)

// versionExport is a download prepared from one database read. Sending it
// touches only blobs, so it never holds the database or the lifecycle lock.
type versionExport struct {
	appID, slug string
	number      int
	archive     bundle.ExportArchive
}

// parseExportVersion accepts "current" (0, main) or a positive integer without
// leading zeros.
func parseExportVersion(raw string) (int, bool) {
	if raw == "current" {
		return 0, true
	}
	if raw == "" || len(raw) > 9 || raw[0] == '0' {
		return 0, false
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil
}

func indentJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return b.Bytes(), err
}

// prepareExport loads version n (0 for main) of the app ID. Store errors such as
// store.ErrAppNotFound and store.ErrVersionNotFound are returned unchanged so
// callers can answer in their own format before writing any header.
func (s *Server) prepareExport(appID string, n int) (*versionExport, error) {
	e, err := s.Store.ExportVersion(appID, n)
	if err != nil {
		return nil, err
	}
	a, v := e.App, e.Version
	overlays := []api.Overlay{}
	for _, o := range v.Overlays {
		overlays = append(overlays, api.Overlay{Dir: o.Dir, PushedBy: o.PushedBy, PushedAt: o.PushedAt})
	}
	files := e.Files
	if files == nil {
		files = []bundle.ExportFile{}
	}
	manifest, err := indentJSON(api.ExportManifest{
		Format: bundle.ExportFormat, ServerVersion: version.Version, ExportedAt: s.now().Unix(),
		App: api.ExportApp{Slug: a.Slug, Title: a.Title, Visibility: a.Visibility, MainURL: s.mainURL(a.Slug)},
		Version: api.Version{
			Number: v.Number, RollbackOf: v.RollbackOf, Preview: v.Preview, Kind: v.Kind, DataDir: v.DataDir, Message: v.Message,
			CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt, Current: a.CurrentVersion != nil && *a.CurrentVersion == v.Number,
		},
		Overlays: overlays, Files: files,
	})
	if err != nil {
		return nil, err
	}
	// The restored manifest names the App by its current slug so a re-deploy targets it.
	tinyhost, err := indentJSON(bundle.Manifest{App: a.Slug, Title: v.Manifest.Title, Data: v.Manifest.Data})
	if err != nil {
		return nil, err
	}
	return &versionExport{appID: a.ID, slug: a.Slug, number: v.Number, archive: bundle.ExportArchive{
		Manifest: manifest, Tinyhost: tinyhost, Files: files, ModTime: time.Unix(v.CreatedAt, 0),
	}}, nil
}

// sendExport writes attachment headers and streams the archive. HEAD stops after
// the headers: no packing, no audit. GET records app.downloaded as actor first.
// A failure after streaming starts aborts the connection, so the client never
// receives what looks like a complete archive.
func (s *Server) sendExport(w http.ResponseWriter, r *http.Request, e *versionExport, format, actor string) {
	contentType, write := "application/gzip", bundle.WriteTarGz
	if format == exportZip {
		contentType, write = "application/zip", bundle.WriteZip
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-v%d.%s"`, e.slug, e.number, format))
	if r.Method == http.MethodHead {
		return
	}
	s.recordEvent(Event{Actor: actor, Action: "app.downloaded", AppID: e.appID}, map[string]any{"version": e.number, "format": format})
	err := write(w, e.archive, func(hash string) (io.ReadCloser, error) { return s.Blobs.Open(hash) })
	if err == nil {
		return
	}
	if r.Context().Err() != nil {
		s.logger().Info("download aborted by client", "app", e.slug, "version", e.number, "format", format, "error", err)
	} else {
		s.logger().Error("download failed", "app", e.slug, "version", e.number, "format", format, "error", err)
	}
	panic(http.ErrAbortHandler)
}

// downloadVersion is the Agent download: public Apps and Apps the caller created.
func (s *Server) downloadVersion(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.AppBySlug(r.PathValue("slug"))
	if err != nil {
		s.internal(w, err)
		return
	}
	if a == nil || a.DeletedAt != nil {
		fail(w, 404, "app_not_found", "App 不存在或已删除", "运行 tinyhost apps 查看 App")
		return
	}
	if a.Visibility != "public" && a.CreatedBy != client(r).ID {
		fail(w, 403, "download_forbidden", "只能下载公开的 App 和自己创建的 App", "请 Owner 在后台的 App 页面下载这个版本")
		return
	}
	n, ok := parseExportVersion(r.PathValue("n"))
	if !ok {
		fail(w, 400, "bad_request", "版本号不合法", "使用正整数或 current")
		return
	}
	e, err := s.prepareExport(a.ID, n)
	switch {
	case errors.Is(err, store.ErrVersionNotFound) && n == 0:
		fail(w, 404, "version_not_found", "App 还没有主入口版本", "指定版本号，或先发布")
	case errors.Is(err, store.ErrVersionNotFound):
		fail(w, 404, "version_not_found", "版本不存在或已清理", "运行 tinyhost versions "+a.Slug+" 查看版本")
	case errors.Is(err, store.ErrAppNotFound):
		fail(w, 404, "app_not_found", "App 不存在或已删除", "运行 tinyhost apps 查看 App")
	case err != nil:
		s.internal(w, err)
	default:
		s.sendExport(w, r, e, exportTarGz, client(r).ID)
	}
}
