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
	"io"
	"reflect"
	"strings"
	"testing"
	"time"
)

func digest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// memBlobs is an in-memory blob store keyed by SHA-256.
type memBlobs map[string]string

func (m memBlobs) open(hash string) (io.ReadCloser, error) {
	content, ok := m[hash]
	if !ok {
		return nil, errors.New("blob missing")
	}
	return io.NopCloser(strings.NewReader(content)), nil
}

type exportItem struct {
	path, body, source string
}

var longExportPath = strings.Repeat("deep/", 22) + "页面.html"

// sampleExport covers app, overlay and shadowed files, a non-ASCII path, a
// path longer than tar's 100-byte name field and an empty file.
func sampleExport(t *testing.T) (ExportArchive, memBlobs) {
	t.Helper()
	items := []exportItem{
		{"empty.txt", "", SourceApp},
		{"index.html", "<h1>hi</h1>", SourceApp},
		{"中文/说明.md", "你好", SourceApp},
		{longExportPath, "long", SourceApp},
		{"data/a.json", `{"new":true}`, SourceOverlay},
		{"data/a.json", `{"old":true}`, SourceShadowed},
		{"data/gone.json", "gone", SourceShadowed},
	}
	return exportOf(t, items...)
}

func exportOf(t *testing.T, items ...exportItem) (ExportArchive, memBlobs) {
	t.Helper()
	blobs := memBlobs{}
	a := ExportArchive{Tinyhost: []byte("{\n  \"app\": \"demo\"\n}\n"), ModTime: time.Unix(1796342400, 0)}
	for _, item := range items {
		hash := digest(item.body)
		blobs[hash] = item.body
		a.Files = append(a.Files, ExportFile{Path: item.path, Size: int64(len(item.body)), SHA256: hash, Source: item.source})
	}
	manifest, err := json.MarshalIndent(map[string]any{"format": ExportFormat, "files": a.Files}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	a.Manifest = append(manifest, '\n')
	return a, blobs
}

type readEntry struct{ name, body string }

func readExport(data []byte) ([]readEntry, ExportContents, error) {
	var entries []readEntry
	contents, err := ReadExport(bytes.NewReader(data), func(name string, r io.Reader) error {
		b, err := io.ReadAll(r)
		entries = append(entries, readEntry{name, string(b)})
		return err
	})
	return entries, contents, err
}

func writeTarGz(t *testing.T, a ExportArchive, blobs memBlobs) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := WriteTarGz(&out, a, blobs.open); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Behavior: a written tar.gz reads back entry by entry in format order with identical bytes.
func TestExportTarGzRoundTripsThroughReadExport(t *testing.T) {
	a, blobs := sampleExport(t)
	entries, contents, err := readExport(writeTarGz(t, a, blobs))
	if err != nil {
		t.Fatal(err)
	}
	want := []readEntry{
		{ExportManifestPath, string(a.Manifest)},
		{"tinyhost.json", string(a.Tinyhost)},
	}
	for _, f := range a.Files {
		want = append(want, readEntry{ExportEntryName(f), blobs[f.SHA256]})
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("entries\n got %q\nwant %q", entries, want)
	}
	if !bytes.Equal(contents.Manifest, a.Manifest) || !reflect.DeepEqual(contents.Files, a.Files) {
		t.Fatalf("contents %+v", contents)
	}
	if ExportEntryName(ExportFile{Path: "data/a.json", Source: SourceShadowed}) != ".tinyhost/shadowed/data/a.json" {
		t.Fatal("shadowed entry name")
	}
}

// Behavior: every tar entry is a regular 0644 file stamped with the version time and no directory entries.
func TestExportTarEntriesAreRegularFilesWithVersionTime(t *testing.T) {
	a, blobs := sampleExport(t)
	gz, err := gzip.NewReader(bytes.NewReader(writeTarGz(t, a, blobs)))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	count := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		count++
		if h.Typeflag != tar.TypeReg || h.Mode != 0644 || !h.ModTime.Equal(a.ModTime) {
			t.Fatalf("%s: type %c mode %o time %v", h.Name, h.Typeflag, h.Mode, h.ModTime)
		}
	}
	if count != len(a.Files)+2 {
		t.Fatalf("entries %d", count)
	}
}

// Behavior: an exported zip unpacks to the merged view; .tinyhost/ is skipped and tinyhost.json becomes the manifest.
func TestExportZipUnpacksToMergedView(t *testing.T) {
	a, blobs := sampleExport(t)
	var out bytes.Buffer
	if err := WriteZip(&out, a, blobs.open); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Mode() != 0644 || !f.Modified.Equal(a.ModTime) {
			t.Fatalf("%s: mode %v time %v", f.Name, f.Mode(), f.Modified)
		}
	}
	wantNames := []string{ExportManifestPath, "tinyhost.json"}
	merged := map[string]string{}
	var shadowed []string
	for _, f := range a.Files {
		wantNames = append(wantNames, ExportEntryName(f))
		if f.Source == SourceShadowed {
			shadowed = append(shadowed, ExportEntryName(f))
		} else {
			merged[f.Path] = blobs[f.SHA256]
		}
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("names %q", names)
	}
	files, summary, err := unpackZip(t, out.Bytes(), Limits{RequireIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(files, merged) || summary.Manifest.App != "demo" {
		t.Fatalf("files %q manifest %+v", files, summary.Manifest)
	}
	if !reflect.DeepEqual(summary.Skipped, append([]string{ExportManifestPath}, shadowed...)) {
		t.Fatalf("skipped %q", summary.Skipped)
	}
}

// Behavior: writing fails when a blob is missing, shorter, longer or has different content than recorded.
func TestWriteExportVerifiesBlobs(t *testing.T) {
	for name, tamper := range map[string]func(memBlobs, string){
		"missing": func(m memBlobs, h string) { delete(m, h) },
		"short":   func(m memBlobs, h string) { m[h] = m[h][:1] },
		"long":    func(m memBlobs, h string) { m[h] += "x" },
		"content": func(m memBlobs, h string) { m[h] = strings.ToUpper(m[h]) },
	} {
		t.Run(name, func(t *testing.T) {
			a, blobs := exportOf(t, exportItem{"index.html", "<h1>hi</h1>", SourceApp})
			tamper(blobs, a.Files[0].SHA256)
			if err := WriteTarGz(io.Discard, a, blobs.open); err == nil {
				t.Fatal("tar.gz accepted tampered blob")
			}
			if err := WriteZip(io.Discard, a, blobs.open); err == nil {
				t.Fatal("zip accepted tampered blob")
			}
		})
	}
}

// Behavior: writing refuses file paths that would collide with tinyhost.json or the .tinyhost/ directory.
func TestWriteExportRejectsReservedPaths(t *testing.T) {
	for _, p := range []string{"tinyhost.json", ".tinyhost/export.json", ".tinyhost/x"} {
		a, blobs := exportOf(t, exportItem{p, "x", SourceApp})
		if err := WriteTarGz(io.Discard, a, blobs.open); err == nil {
			t.Fatalf("tar.gz accepted %s", p)
		}
		if err := WriteZip(io.Discard, a, blobs.open); err == nil {
			t.Fatalf("zip accepted %s", p)
		}
	}
}

// Behavior: overlay paths up to 1024 bytes (512-byte directory plus 512-byte bundle path) export and read back; longer ones are refused.
func TestExportAcceptsLongOverlayPaths(t *testing.T) {
	p := strings.Repeat("d", 511) + "/" + strings.Repeat("f", 512)
	a, blobs := exportOf(t, exportItem{p, "x", SourceOverlay}, exportItem{p, "y", SourceShadowed})
	if _, _, err := readExport(writeTarGz(t, a, blobs)); err != nil {
		t.Fatal(err)
	}
	a, blobs = exportOf(t, exportItem{p + "g", "x", SourceOverlay})
	if err := WriteTarGz(io.Discard, a, blobs.open); err == nil {
		t.Fatal("accepted a 1025-byte path")
	}
}

type rawEntry struct {
	name, body string
	kind       byte
	size       int64
}

// rawTarGz writes entries verbatim; size overrides the header size when non-zero.
func rawTarGz(t *testing.T, trailing int, entries ...rawEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Mode: 0644, Size: int64(len(e.body)), Typeflag: kind}
		if kind == tar.TypeSymlink {
			h.Linkname, h.Size = "index.html", 0
		}
		if kind == tar.TypeDir {
			h.Size = 0
		}
		if e.size != 0 {
			h.Size = e.size
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			body := e.body
			if int64(len(body)) < h.Size {
				body += strings.Repeat(" ", int(h.Size)-len(body))
			}
			if _, err := io.WriteString(tw, body[:h.Size]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := gz.Write(make([]byte, trailing)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func manifestJSON(t *testing.T, format int, files ...ExportFile) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"format": format, "files": files})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Behavior: ReadExport rejects archives that are malformed, unsafe, incomplete, padded with extra entries or tampered with.
func TestReadExportRejectsMalformedArchives(t *testing.T) {
	index := ExportFile{Path: "index.html", Size: 2, SHA256: digest("hi"), Source: SourceApp}
	old := ExportFile{Path: "index.html", Size: 3, SHA256: digest("old"), Source: SourceShadowed}
	good := manifestJSON(t, 1, index, old)
	head := rawEntry{name: ExportManifestPath, body: good}
	meta := rawEntry{name: "tinyhost.json", body: `{"app":"demo"}`}
	body := rawEntry{name: "index.html", body: "hi"}
	shadow := rawEntry{name: ".tinyhost/shadowed/index.html", body: "old"}
	with := func(files ...ExportFile) rawEntry {
		return rawEntry{name: ExportManifestPath, body: manifestJSON(t, 1, files...)}
	}
	valid := rawTarGz(t, 0, head, meta, body, shadow)
	if _, _, err := readExport(valid); err != nil {
		t.Fatalf("baseline rejected: %v", err)
	}
	cases := map[string][]byte{
		"empty archive":            rawTarGz(t, 0),
		"missing export.json":      rawTarGz(t, 0, meta, body, shadow),
		"export.json not first":    rawTarGz(t, 0, meta, head, body, shadow),
		"export.json too large":    rawTarGz(t, 0, rawEntry{name: ExportManifestPath, body: good, size: ExportManifestLimit + 1}, meta, body, shadow),
		"export.json not json":     rawTarGz(t, 0, rawEntry{name: ExportManifestPath, body: "nope"}, meta),
		"unknown format":           rawTarGz(t, 0, rawEntry{name: ExportManifestPath, body: manifestJSON(t, 2, index)}, meta, body),
		"manifest traversal":       rawTarGz(t, 0, with(ExportFile{Path: "../x", Size: 2, SHA256: digest("hi"), Source: SourceApp}), meta, rawEntry{name: "../x", body: "hi"}),
		"manifest absolute":        rawTarGz(t, 0, with(ExportFile{Path: "/x", Size: 2, SHA256: digest("hi"), Source: SourceApp}), meta, rawEntry{name: "/x", body: "hi"}),
		"manifest hidden path":     rawTarGz(t, 0, with(ExportFile{Path: ".git/config", Size: 2, SHA256: digest("hi"), Source: SourceApp}), meta, rawEntry{name: ".git/config", body: "hi"}),
		"manifest tinyhost.json":   rawTarGz(t, 0, with(ExportFile{Path: "tinyhost.json", Size: 2, SHA256: digest("hi"), Source: SourceApp}), meta),
		"manifest unknown source":  rawTarGz(t, 0, with(ExportFile{Path: "index.html", Size: 2, SHA256: digest("hi"), Source: "other"}), meta, body),
		"manifest bad sha256":      rawTarGz(t, 0, with(ExportFile{Path: "index.html", Size: 2, SHA256: "ABC", Source: SourceApp}), meta, body),
		"manifest negative size":   rawTarGz(t, 0, with(ExportFile{Path: "index.html", Size: -1, SHA256: digest("hi"), Source: SourceApp}), meta, body),
		"manifest duplicate":       rawTarGz(t, 0, with(index, ExportFile{Path: "index.html", Size: 2, SHA256: digest("hi"), Source: SourceOverlay}), meta, body),
		"entry traversal":          rawTarGz(t, 0, head, meta, body, shadow, rawEntry{name: "../escape", body: "x"}),
		"entry dot prefix":         rawTarGz(t, 0, head, meta, rawEntry{name: "./index.html", body: "hi"}, shadow),
		"symlink entry":            rawTarGz(t, 0, head, meta, rawEntry{name: "index.html", kind: tar.TypeSymlink}, shadow),
		"directory entry":          rawTarGz(t, 0, head, meta, rawEntry{name: "assets/", kind: tar.TypeDir}, body, shadow),
		"duplicate entry":          rawTarGz(t, 0, head, meta, body, body, shadow),
		"duplicate tinyhost.json":  rawTarGz(t, 0, head, meta, meta, body, shadow),
		"duplicate export.json":    rawTarGz(t, 0, head, meta, body, shadow, head),
		"unlisted entry":           rawTarGz(t, 0, head, meta, body, shadow, rawEntry{name: "extra.html", body: "x"}),
		"missing entry":            rawTarGz(t, 0, head, meta, body),
		"missing tinyhost.json":    rawTarGz(t, 0, head, body, shadow),
		"tinyhost.json too large":  rawTarGz(t, 0, head, rawEntry{name: "tinyhost.json", body: "{}", size: 1<<20 + 1}, body, shadow),
		"size mismatch":            rawTarGz(t, 0, head, meta, rawEntry{name: "index.html", body: "hi!"}, shadow),
		"sha256 mismatch":          rawTarGz(t, 0, head, meta, rawEntry{name: "index.html", body: "HI"}, shadow),
		"truncated gzip trailer":   valid[:len(valid)-4],
		"truncated gzip stream":    valid[:len(valid)/2],
		"trailing decompression":   rawTarGz(t, 2<<20, head, meta, body, shadow),
		"not gzip":                 []byte("plain text"),
		"shadowed name for merged": rawTarGz(t, 0, head, meta, rawEntry{name: ".tinyhost/shadowed/index.html", body: "hi"}, rawEntry{name: "index.html", body: "old"}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := readExport(data)
			if err == nil {
				t.Fatal("accepted")
			}
			t.Log(err)
		})
	}
}

// Behavior: a sink reading tampered content sees a read error instead of a clean end of file.
func TestReadExportSinkSeesChecksumError(t *testing.T) {
	index := ExportFile{Path: "index.html", Size: 2, SHA256: digest("hi"), Source: SourceApp}
	data := rawTarGz(t, 0,
		rawEntry{name: ExportManifestPath, body: manifestJSON(t, 1, index)},
		rawEntry{name: "tinyhost.json", body: "{}"},
		rawEntry{name: "index.html", body: "HI"})
	var sinkErr error
	_, err := ReadExport(bytes.NewReader(data), func(name string, r io.Reader) error {
		if name == "index.html" {
			_, sinkErr = io.ReadAll(r)
		}
		return nil
	})
	if sinkErr == nil || err == nil {
		t.Fatalf("sink error %v, read error %v", sinkErr, err)
	}
}

// Behavior: a sink error stops reading and is returned.
func TestReadExportReturnsSinkError(t *testing.T) {
	a, blobs := sampleExport(t)
	boom := errors.New("disk full")
	_, err := ReadExport(bytes.NewReader(writeTarGz(t, a, blobs)), func(name string, r io.Reader) error {
		if name == "index.html" {
			return boom
		}
		return nil
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}
