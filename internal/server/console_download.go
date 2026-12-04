package server

import (
	"errors"
	"net/http"

	"github.com/reorx/tinyhost/internal/store"
)

// consoleDownload sends version {n} of an App as a zip attachment. The Owner may
// download any live App regardless of visibility or creator. adminMiddleware
// checks the session; GET is not Origin-checked because a cross-site link can
// only start a download it cannot read, and the only side effect is the audit
// record. Like the Agent download it holds neither s.lifecycle nor the database
// while streaming.
func (s *Server) consoleDownload(w http.ResponseWriter, r *http.Request) {
	a := s.consoleFindApp(w, r)
	if a == nil {
		return
	}
	n, ok := parseExportVersion(r.PathValue("n"))
	if !ok || n == 0 {
		s.adminError(w, "无效版本号", 400)
		return
	}
	e, err := s.prepareExport(a.ID, n)
	switch {
	case errors.Is(err, store.ErrVersionNotFound):
		s.adminError(w, "版本不存在或已清理", 404)
	case errors.Is(err, store.ErrAppNotFound):
		s.adminError(w, "App 不存在或已删除", 404)
	case err != nil:
		s.adminInternal(w, err)
	default:
		s.sendExport(w, r, e, exportZip, "owner")
	}
}
