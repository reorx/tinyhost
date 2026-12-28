package og

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"

	_ "golang.org/x/image/webp"
)

type ImageInfo struct {
	Width, Height int
	MIMEType      string
}

func ProbeImage(r io.Reader) *ImageInfo {
	return imageInfo(io.LimitReader(r, 64<<10))
}

func imageInfo(r io.Reader) *ImageInfo {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	switch format {
	case "png", "jpeg", "gif", "webp":
		return &ImageInfo{cfg.Width, cfg.Height, "image/" + format}
	}
	return nil
}
