package server

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // accepted logo format
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // accepted logo format
)

const (
	maxLogoBytes  = 5 << 20
	maxLogoPixels = 24_000_000
	logoSize      = 512
)

var errBadImage = errors.New("bad image")

// cleanLogo decodes an uploaded picture and draws it again as a small PNG. What
// is stored is always our own picture: no metadata, location or hidden content.
func cleanLogo(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") {
		return nil, errBadImage
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 12000 || cfg.Height > 12000 || cfg.Width*cfg.Height > maxLogoPixels {
		return nil, errBadImage
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errBadImage
	}
	w, h := cfg.Width, cfg.Height
	if m := max(w, h); m > logoSize {
		w, h = max(1, w*logoSize/m), max(1, h*logoSize/m)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
