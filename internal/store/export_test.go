package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"strings"
	"testing"

	"github.com/reorx/tinyhost/internal/bundle"
)

var exportSegments = []string{"a", "b", "c", "data", "dat", "database.json", "index.html", "x.json"}
var exportDirs = []string{"a/", "b/c/", "c/", "data/", "dat/", "b/"}

func randomPath(rng *rand.Rand) string {
	parts := make([]string, 1+rng.IntN(3))
	for i := range parts {
		parts[i] = exportSegments[rng.IntN(len(exportSegments))]
	}
	return strings.Join(parts, "/")
}

// randomLayer fills a layer with unique per-layer content so a blob identifies its layer.
func randomLayer(rng *rand.Rand, tag, prefix string, stray bool) *Layer {
	layer := &Layer{}
	seen := map[string]bool{}
	for i := 0; i < 1+rng.IntN(8); i++ {
		p := prefix + randomPath(rng)
		if stray && i == 0 {
			// Overlay paths are pre-prefixed by callers; a file outside its own
			// directory is never served, so it must not be exported either.
			p = "stray-" + randomPath(rng)
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		content := fmt.Sprintf("%s|%s|%d", tag, p, rng.Int())
		sum := sha256.Sum256([]byte(content))
		layer.Files = append(layer.Files, File{Path: p, Blob: hex.EncodeToString(sum[:]), Size: int64(len(content))})
	}
	return layer
}

func checkExport(t *testing.T, s *Store, v *Version, e *Export) {
	t.Helper()
	if e.Version.Number != v.Number || e.App.ID != v.AppID {
		t.Fatalf("exported v%d of %s, want v%d of %s", e.Version.Number, e.App.ID, v.Number, v.AppID)
	}
	candidates := map[string]bool{"missing/file": true, "data": true}
	layers := []string{v.BaseLayer}
	for _, o := range v.Overlays {
		layers = append(layers, o.Layer)
	}
	layerOf := map[string]string{}
	for _, key := range layers {
		files, err := s.LayerFiles(key)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			candidates[f.Path] = true
			layerOf[f.Blob] = key
		}
	}
	merged := map[string]bundle.ExportFile{}
	var order []bundle.ExportFile
	for _, f := range e.Files {
		order = append(order, f)
		if f.Source == bundle.SourceShadowed {
			continue
		}
		if _, dup := merged[f.Path]; dup {
			t.Fatalf("duplicate merged path %s", f.Path)
		}
		merged[f.Path] = f
	}
	for p := range candidates {
		served, err := s.LookupVersionFile(v, p)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := merged[p]
		if served == nil {
			if ok {
				t.Fatalf("%s exported but not served", p)
			}
			continue
		}
		if !ok || got.SHA256 != served.Blob || got.Size != served.Size {
			t.Fatalf("%s: exported %+v, served %+v", p, got, served)
		}
		wantSource := bundle.SourceOverlay
		if layerOf[served.Blob] == v.BaseLayer {
			wantSource = bundle.SourceApp
		}
		if got.Source != wantSource {
			t.Fatalf("%s: source %s want %s", p, got.Source, wantSource)
		}
	}
	base, err := s.LayerFiles(v.BaseLayer)
	if err != nil {
		t.Fatal(err)
	}
	var wantShadowed []bundle.ExportFile
	for _, f := range base {
		served, err := s.LookupVersionFile(v, f.Path)
		if err != nil {
			t.Fatal(err)
		}
		if served == nil || layerOf[served.Blob] != v.BaseLayer {
			wantShadowed = append(wantShadowed, bundle.ExportFile{Path: f.Path, Size: f.Size, SHA256: f.Blob, Source: bundle.SourceShadowed})
		}
	}
	gotShadowed := order[len(merged):]
	if len(gotShadowed) != len(wantShadowed) {
		t.Fatalf("shadowed %+v want %+v", gotShadowed, wantShadowed)
	}
	for i := range wantShadowed {
		if gotShadowed[i] != wantShadowed[i] {
			t.Fatalf("shadowed[%d] %+v want %+v", i, gotShadowed[i], wantShadowed[i])
		}
	}
	mergedOrder := order[:len(merged)]
	if !sort.SliceIsSorted(mergedOrder, func(i, j int) bool { return mergedOrder[i].Path < mergedOrder[j].Path }) {
		t.Fatal("merged view is not sorted by path")
	}
}

// Behavior: for random packages and overlays, the export's merged view equals what LookupVersionFile serves and every hidden package file is shadowed.
func TestExportVersionMatchesLookupVersionFile(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261204, 1))
	s := openTest(t)
	for round := 0; round < 40; round++ {
		app, err := s.CreateApp(fmt.Sprintf("app-%d", round), "", "public", "c_a")
		if err != nil {
			t.Fatal(err)
		}
		var versions []*Version
		for step := 0; step < 1+rng.IntN(6); step++ {
			tag := fmt.Sprintf("%d-%d", round, step)
			var v *Version
			if step == 0 || rng.IntN(4) == 0 {
				v, err = s.CommitAppVersion(app.ID, randomLayer(rng, tag, "", false), bundle.Manifest{Title: tag}, "", "c_a", true)
			} else {
				dir := exportDirs[rng.IntN(len(exportDirs))]
				v, err = s.CommitDataVersion(app.ID, dir, randomLayer(rng, tag, dir, rng.IntN(5) == 0), "", "c_a")
			}
			if errors.Is(err, ErrOverlayConflict) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			versions = append(versions, v)
		}
		for _, v := range versions {
			resolved, err := s.ResolveVersion(app.ID, v.Number)
			if err != nil {
				t.Fatal(err)
			}
			e, err := s.ExportVersion(app.ID, v.Number)
			if err != nil {
				t.Fatal(err)
			}
			checkExport(t, s, resolved, e)
		}
		main, err := s.ExportVersion(app.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if last := versions[len(versions)-1]; main.Version.Number != last.Number || main.App.CurrentVersion == nil || *main.App.CurrentVersion != last.Number {
			t.Fatalf("main exported v%d want v%d", main.Version.Number, last.Number)
		}
	}
}

// Behavior: export carries the version's manifest and overlays and the app as read in the same transaction.
func TestExportVersionCarriesMetadata(t *testing.T) {
	s := openTest(t)
	app := appTest(t, s)
	deploy(t, s, app, "base", true)
	if _, err := s.CommitDataVersion(app.ID, "data", layer("data/a.json", "new"), "push", "c_b"); err != nil {
		t.Fatal(err)
	}
	e, err := s.ExportVersion(app.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if e.Version.Kind != "data" || e.Version.Manifest.Title != "base" || len(e.Version.Overlays) != 1 ||
		e.Version.Overlays[0].Dir != "data/" || e.Version.Overlays[0].PushedBy != "c_b" || e.App.Slug != "report" {
		t.Fatalf("%+v %+v", e.Version, e.App)
	}
	want := []bundle.ExportFile{
		{Path: "data/a.json", Size: 1, SHA256: "new", Source: bundle.SourceOverlay},
		{Path: "index.html", Size: 1, SHA256: "base", Source: bundle.SourceApp},
	}
	if len(e.Files) != 2 || e.Files[0] != want[0] || e.Files[1] != want[1] {
		t.Fatalf("files %+v", e.Files)
	}
}

// Behavior: exporting a trashed app, a missing version, or main of an unpublished app fails with the store's not-found errors.
func TestExportVersionNotFound(t *testing.T) {
	s := openTest(t)
	app := appTest(t, s)
	if _, err := s.ExportVersion(app.ID, 0); !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("unpublished main: %v", err)
	}
	deploy(t, s, app, "base", true)
	if _, err := s.ExportVersion(app.ID, 9); !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("missing version: %v", err)
	}
	if _, err := s.ExportVersion("a_missing", 1); !errors.Is(err, ErrAppNotFound) {
		t.Fatalf("missing app: %v", err)
	}
	if err := s.SoftDeleteApp(app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExportVersion(app.ID, 1); !errors.Is(err, ErrAppNotFound) {
		t.Fatalf("trashed app: %v", err)
	}
}
