package og

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
)

// Behavior: Only supported raster headers yield dimensions and probing stops at 64 KiB.
func TestProbeReadsRasterHeadersWithinBudget(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 31, 14))
	for kind, encode := range map[string]func(io.Writer) error{
		"gif":  func(w io.Writer) error { return gif.Encode(w, im, nil) },
		"jpeg": func(w io.Writer) error { return jpeg.Encode(w, im, nil) },
		"png":  func(w io.Writer) error { return png.Encode(w, im) },
	} {
		var b bytes.Buffer
		if err := encode(&b); err != nil {
			t.Fatal(err)
		}
		if info := ProbeImage(&b); info == nil || *info != (ImageInfo{31, 14, "image/" + kind}) {
			t.Fatal(kind, info)
		}
	}
	webp, _ := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if info := ProbeImage(bytes.NewReader(webp)); info == nil || *info != (ImageInfo{1, 1, "image/webp"}) {
		t.Fatal(info)
	}
	data := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0xff, 0xff}, make([]byte, 70000)...)
	r := bytes.NewReader(data)
	if ProbeImage(r) != nil || len(data)-r.Len() > 65536 {
		t.Fatal("invalid or oversized header")
	}
}
