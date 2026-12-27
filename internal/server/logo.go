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

// decodePicture reads an uploaded picture, but only when its size is reasonable:
// a tiny file can otherwise unpack to many gigabytes.
func decodePicture(data []byte) (image.Image, error) {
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
	return src, nil
}

// cleanLogo decodes an uploaded picture and draws it again as a small PNG. What
// is stored is always our own picture: no metadata, location or hidden content.
func cleanLogo(data []byte) ([]byte, error) {
	src, err := decodePicture(data)
	if err != nil {
		return nil, err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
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
