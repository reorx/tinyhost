package bundle

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
	"time"
)

// Version download archives (format 1). tar.gz and zip share one layout with no
// wrapping folder: .tinyhost/export.json, tinyhost.json, the merged view sorted
// by path, then .tinyhost/shadowed/<path>. See docs/json-output.md「版本下载」.
const (
	ExportFormat        = 1
	ExportManifestPath  = ".tinyhost/export.json"
	ExportShadowedDir   = ".tinyhost/shadowed/"
	ExportManifestLimit = 16 << 20

	exportTinyhostLimit = 1 << 20
	exportTrailingLimit = 1 << 20
	// Overlay files are a normalized directory (≤512 bytes) plus a bundle path (≤512).
	exportPathLimit = 1024
)

// Sources of an exported file: served from the App package, served from an
// overlay, or an App package file hidden by an overlay directory.
const (
	SourceApp      = "app"
	SourceOverlay  = "overlay"
	SourceShadowed = "shadowed"
)

// ExportFile is one entry of export.json's files list. SHA256 is lowercase hex.
type ExportFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Source string `json:"source"`
}

// ExportArchive is a prepared download. Files are in archive order; Manifest is
// the encoded export.json and Tinyhost the restored tinyhost.json.
type ExportArchive struct {
	Manifest []byte
	Tinyhost []byte
	Files    []ExportFile
	ModTime  time.Time
}

// ExportContents is what ReadExport verified: the raw export.json and its files.
type ExportContents struct {
	Manifest []byte
	Files    []ExportFile
}

// ExportEntryName is the archive name of f: shadowed files live under .tinyhost/shadowed/.
func ExportEntryName(f ExportFile) string {
	if f.Source == SourceShadowed {
		return ExportShadowedDir + f.Path
	}
	return f.Path
}

// checkExportFile applies normalizePath's rules (with a longer limit for overlay
// paths), refuses hidden paths and tinyhost.json, and validates the metadata.
func checkExportFile(f ExportFile) error {
	p := f.Path
	if p == "" || len(p) > exportPathLimit || strings.ContainsAny(p, "\\\x00") || hidden(p) || p == "tinyhost.json" {
		return fmt.Errorf("invalid export path: %q", p)
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("invalid export path: %q", p)
		}
	}
	if f.Source != SourceApp && f.Source != SourceOverlay && f.Source != SourceShadowed {
		return fmt.Errorf("invalid export source for %s: %q", p, f.Source)
	}
	if f.Size < 0 {
		return fmt.Errorf("invalid export size for %s", p)
	}
	if len(f.SHA256) != 64 || strings.Trim(f.SHA256, "0123456789abcdef") != "" {
		return fmt.Errorf("invalid export sha256 for %s", p)
	}
	return nil
}

// WriteTarGz streams the archive as tar.gz. Blob sizes and SHA-256 are verified
// while copying; on error the output is incomplete and must be discarded.
func WriteTarGz(w io.Writer, a ExportArchive, open func(sha256 string) (io.ReadCloser, error)) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	create := func(name string, size int64) (io.Writer, error) {
		return tw, tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: size, ModTime: a.ModTime, Typeflag: tar.TypeReg})
	}
	if err := writeExport(create, a, open); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// WriteZip streams the archive as zip with the same entries as WriteTarGz.
func WriteZip(w io.Writer, a ExportArchive, open func(sha256 string) (io.ReadCloser, error)) error {
	zw := zip.NewWriter(w)
	create := func(name string, size int64) (io.Writer, error) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: a.ModTime}
		h.SetMode(0644)
		return zw.CreateHeader(h)
	}
	if err := writeExport(create, a, open); err != nil {
		return err
	}
	return zw.Close()
}

func writeExport(create func(string, int64) (io.Writer, error), a ExportArchive, open func(string) (io.ReadCloser, error)) error {
	for _, f := range a.Files {
		if err := checkExportFile(f); err != nil {
			return err
		}
	}
	for _, meta := range []struct {
		name string
		body []byte
	}{{ExportManifestPath, a.Manifest}, {"tinyhost.json", a.Tinyhost}} {
		w, err := create(meta.name, int64(len(meta.body)))
		if err != nil {
			return err
		}
		if _, err = w.Write(meta.body); err != nil {
			return err
		}
	}
	for _, f := range a.Files {
		w, err := create(ExportEntryName(f), f.Size)
		if err != nil {
			return err
		}
		if err = copyBlob(w, f, open); err != nil {
			return err
		}
	}
	return nil
}

func copyBlob(w io.Writer, f ExportFile, open func(string) (io.ReadCloser, error)) error {
	r, err := open(f.SHA256)
	if err != nil {
		return fmt.Errorf("%s: %w", f.Path, err)
	}
	defer r.Close()
	digest := sha256.New()
	if _, err = io.CopyN(io.MultiWriter(w, digest), r, f.Size); err != nil {
		return fmt.Errorf("%s: blob shorter than %d bytes: %w", f.Path, f.Size, err)
	}
	extra, err := io.CopyN(io.Discard, r, 1)
	if err != nil && err != io.EOF {
		return fmt.Errorf("%s: %w", f.Path, err)
	}
	if extra > 0 {
		return fmt.Errorf("%s: blob longer than %d bytes", f.Path, f.Size)
	}
	if hex.EncodeToString(digest.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%s: blob sha256 mismatch", f.Path)
	}
	return nil
}

// verifyReader reports a SHA-256 mismatch in place of the final io.EOF.
type verifyReader struct {
	r    io.Reader
	hash hash.Hash
	want string
	name string
	err  error
}

func (v *verifyReader) Read(p []byte) (int, error) {
	if v.err != nil {
		return 0, v.err
	}
	n, err := v.r.Read(p)
	v.hash.Write(p[:n])
	if err == io.EOF && hex.EncodeToString(v.hash.Sum(nil)) != v.want {
		err = fmt.Errorf("%s: sha256 mismatch", v.name)
	}
	v.err = err
	return n, err
}

func regularEntry(h *tar.Header) bool {
	return h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA
}

func parseExportManifest(raw []byte) (map[string]ExportFile, []ExportFile, error) {
	var m struct {
		Format int          `json:"format"`
		Files  []ExportFile `json:"files"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf("export.json: %w", err)
	}
	if m.Format != ExportFormat {
		return nil, nil, fmt.Errorf("export.json: unsupported format %d", m.Format)
	}
	expected := map[string]ExportFile{}
	for _, f := range m.Files {
		if err := checkExportFile(f); err != nil {
			return nil, nil, fmt.Errorf("export.json: %w", err)
		}
		name := ExportEntryName(f)
		if _, dup := expected[name]; dup {
			return nil, nil, fmt.Errorf("export.json: duplicate path: %s", name)
		}
		expected[name] = f
	}
	return expected, m.Files, nil
}

// ReadExport reads a WriteTarGz archive and hands every entry, including
// export.json and tinyhost.json, to sink under its archive name. Entries must
// match export.json exactly; a content mismatch surfaces as a read error in
// sink. Sink output is untrusted until ReadExport returns nil.
func ReadExport(r io.Reader, sink func(name string, r io.Reader) error) (ExportContents, error) {
	var out ExportContents
	gz, err := gzip.NewReader(r)
	if err != nil {
		return out, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err == io.EOF {
		return out, errors.New("archive is empty: missing " + ExportManifestPath)
	}
	if err != nil {
		return out, err
	}
	if h.Name != ExportManifestPath || !regularEntry(h) {
		return out, fmt.Errorf("first entry must be %s, got %s", ExportManifestPath, h.Name)
	}
	if h.Size < 0 || h.Size > ExportManifestLimit {
		return out, fmt.Errorf("%s exceeds %d bytes", ExportManifestPath, ExportManifestLimit)
	}
	raw, err := io.ReadAll(tr)
	if err != nil {
		return out, err
	}
	expected, files, err := parseExportManifest(raw)
	if err != nil {
		return out, err
	}
	if err = sink(ExportManifestPath, bytes.NewReader(raw)); err != nil {
		return out, err
	}
	seen := map[string]bool{ExportManifestPath: true}
	for {
		h, err = tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		if err = readExportEntry(tr, h, expected, seen, sink); err != nil {
			return out, err
		}
	}
	// Read to the gzip trailer so truncation and CRC errors are reported.
	n, err := io.Copy(io.Discard, io.LimitReader(gz, exportTrailingLimit+1))
	if err != nil {
		return out, err
	}
	if n > exportTrailingLimit {
		return out, errors.New("unexpected data after archive end")
	}
	if !seen["tinyhost.json"] {
		return out, errors.New("missing entry: tinyhost.json")
	}
	for _, f := range files {
		if !seen[ExportEntryName(f)] {
			return out, fmt.Errorf("missing entry: %s", ExportEntryName(f))
		}
	}
	out.Manifest, out.Files = raw, files
	return out, nil
}

func readExportEntry(tr *tar.Reader, h *tar.Header, expected map[string]ExportFile, seen map[string]bool, sink func(string, io.Reader) error) error {
	if !regularEntry(h) {
		return fmt.Errorf("unsupported entry: %s", h.Name)
	}
	if seen[h.Name] {
		return fmt.Errorf("duplicate entry: %s", h.Name)
	}
	seen[h.Name] = true
	var content io.Reader = tr
	if h.Name == "tinyhost.json" {
		if h.Size < 0 || h.Size > exportTinyhostLimit {
			return fmt.Errorf("tinyhost.json exceeds %d bytes", exportTinyhostLimit)
		}
	} else {
		f, ok := expected[h.Name]
		if !ok {
			return fmt.Errorf("entry not listed in %s: %s", ExportManifestPath, h.Name)
		}
		if h.Size != f.Size {
			return fmt.Errorf("%s: size %d, export.json says %d", h.Name, h.Size, f.Size)
		}
		content = &verifyReader{r: tr, hash: sha256.New(), want: f.SHA256, name: h.Name}
	}
	if err := sink(h.Name, content); err != nil {
		return err
	}
	// Drain in case the sink stopped early; this also runs the checksum.
	_, err := io.Copy(io.Discard, content)
	return err
}
