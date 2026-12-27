package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"sync"

	"golang.org/x/image/draw"
)

const (
	maxChatFile  = 10 << 20
	maxPhotoSide = 1600
	maxGifSide   = 1200
	maxGifFrames = 600
	maxGifPixels = 60_000_000 // all frames together
)

type cleanFile struct {
	data          []byte
	typ, hash     string
	width, height int
	seconds       int // for sound
}

// fileMu handles one picture at a time, so that uploads cannot use up the memory.
var fileMu sync.Mutex

func cleanChatFile(data []byte) (cleanFile, error) {
	if isVoice(data) {
		return cleanVoice(data)
	}
	return cleanPicture(data, maxPhotoSide)
}

// cleanPicture draws an uploaded picture again, no larger than side. What is
// stored is always our own file: no location, no notes and nothing hidden
// behind the picture.
func cleanPicture(data []byte, side int) (cleanFile, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return cleanFile{}, errBadImage
	}
	out := cleanFile{width: cfg.Width, height: cfg.Height}
	var buf bytes.Buffer
	switch format {
	case "gif":
		if cfg.Width > maxGifSide || cfg.Height > maxGifSide || !gifFits(data) {
			return cleanFile{}, errBadImage
		}
		g, err := gif.DecodeAll(bytes.NewReader(data))
		if err != nil {
			return cleanFile{}, errBadImage
		}
		if err := gif.EncodeAll(&buf, g); err != nil {
			return cleanFile{}, errBadImage
		}
		out.typ = "image/gif"
	case "png", "jpeg", "webp":
		if cfg.Width > 12000 || cfg.Height > 12000 || cfg.Width*cfg.Height > maxLogoPixels {
			return cleanFile{}, errBadImage
		}
		src, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return cleanFile{}, errBadImage
		}
		if m := max(out.width, out.height); m > side {
			out.width, out.height = max(1, out.width*side/m), max(1, out.height*side/m)
		}
		dst := image.NewRGBA(image.Rect(0, 0, out.width, out.height))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 84}); err != nil {
			return cleanFile{}, err
		}
		out.typ = "image/jpeg"
	default:
		return cleanFile{}, errBadImage
	}
	out.data = buf.Bytes()
	sum := sha256.Sum256(out.data)
	out.hash = hex.EncodeToString(sum[:])
	return out, nil
}

// gifFits walks through the blocks of a gif without unpacking them, and adds up
// the size of all frames. A tiny file can otherwise unpack to many gigabytes.
func gifFits(b []byte) bool {
	if len(b) < 13 {
		return false
	}
	p := 13
	if b[10]&0x80 != 0 {
		p += 3 << (b[10]&7 + 1)
	}
	blocks := func() bool { // skips a row of data blocks
		for p < len(b) {
			n := int(b[p])
			p += n + 1
			if n == 0 {
				return true
			}
		}
		return false
	}
	frames, pixels := 0, 0
	for p < len(b) {
		switch b[p] {
		case 0x3b: // the end
			return frames > 0
		case 0x21: // extra information
			p += 2
			if !blocks() {
				return false
			}
		case 0x2c: // a frame
			if p+10 > len(b) {
				return false
			}
			w, h, flags := int(b[p+5])|int(b[p+6])<<8, int(b[p+7])|int(b[p+8])<<8, b[p+9]
			frames++
			pixels += w * h
			if frames > maxGifFrames || pixels > maxGifPixels {
				return false
			}
			p += 10
			if flags&0x80 != 0 {
				p += 3 << (flags&7 + 1)
			}
			p++ // the code size
			if !blocks() {
				return false
			}
		default:
			return false
		}
	}
	return false
}
