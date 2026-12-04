package store

import (
	"database/sql"
	"sort"
	"strings"

	"github.com/reorx/tinyhost/internal/bundle"
)

// Export is a version prepared for download. Files are in archive order: the
// merged view sorted by path, then shadowed package files sorted by path.
type Export struct {
	App     *App
	Version *Version
	Files   []bundle.ExportFile
}

// ExportVersion reads the version (n=0 for main) and every layer's file list in
// one transaction and returns them fully in memory, so callers can stream blobs
// without holding the single database connection. app is the app ID.
func (s *Store) ExportVersion(app string, n int) (*Export, error) {
	var out *Export
	err := s.write(func(tx *sql.Tx) error {
		a, err := activeApp(tx, app)
		if err != nil {
			return err
		}
		v, err := resolve(tx, a, n)
		if err != nil {
			return err
		}
		base, err := exportLayerFiles(tx, v.BaseLayer)
		if err != nil {
			return err
		}
		overlays := make([][]File, len(v.Overlays))
		for i, o := range v.Overlays {
			if overlays[i], err = exportLayerFiles(tx, o.Layer); err != nil {
				return err
			}
		}
		out = &Export{App: a, Version: v, Files: classifyExport(v, base, overlays)}
		return nil
	})
	return out, err
}

func exportLayerFiles(tx *sql.Tx, layer string) ([]File, error) {
	rows, err := tx.Query("SELECT path,blob,size FROM layer_files WHERE layer_id=? ORDER BY path", layer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		if err = rows.Scan(&f.Path, &f.Blob, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// servingOverlay mirrors LookupVersionFile: the first overlay whose directory
// prefixes p decides the layer, or -1 for the App package layer.
func servingOverlay(v *Version, p string) int {
	for i, overlay := range v.Overlays {
		if strings.HasPrefix(p, overlay.Dir) {
			return i
		}
	}
	return -1
}

// classifyExport keeps exactly the files LookupVersionFile can serve in the merged
// view and lists package files hidden by an overlay as shadowed. Overlay files
// outside their own directory are never served and are not exported.
func classifyExport(v *Version, base []File, overlays [][]File) []bundle.ExportFile {
	entry := func(f File, source string) bundle.ExportFile {
		return bundle.ExportFile{Path: f.Path, Size: f.Size, SHA256: f.Blob, Source: source}
	}
	var merged, shadowed []bundle.ExportFile
	for _, f := range base {
		if servingOverlay(v, f.Path) < 0 {
			merged = append(merged, entry(f, bundle.SourceApp))
		} else {
			shadowed = append(shadowed, entry(f, bundle.SourceShadowed))
		}
	}
	for i, files := range overlays {
		for _, f := range files {
			if servingOverlay(v, f.Path) == i {
				merged = append(merged, entry(f, bundle.SourceOverlay))
			}
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Path < merged[j].Path })
	sort.Slice(shadowed, func(i, j int) bool { return shadowed[i].Path < shadowed[j].Path })
	return append(merged, shadowed...)
}
