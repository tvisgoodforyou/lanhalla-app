package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
)

// Phones write the place where a video was made into the file: as a note, but
// sometimes also as a hidden track that follows the GPS. So nothing is removed
// from an uploaded video. Instead a new file is made with only the parts that
// are needed to play it: one track with images and one with sound.

const maxVideoIndex = 32 << 20 // the index of a video, not the images themselves

var errBadVideo = errors.New("bad video")

// The codecs that browsers can play.
var (
	videoCodecs = []string{"avc1", "avc3", "hvc1", "hev1", "dvh1", "dvhe", "av01", "vp09"}
	soundCodecs = []string{"mp4a", "Opus", "ac-3", "ec-3", ".mp3"}
)

type cleanVideo struct {
	head          []byte // everything before the images and sound
	parts         []span // where those are in the uploaded file
	size          int64
	width, height int
}

type span struct{ off, n int64 }

// reader gives the new file. src is the uploaded file.
func (v *cleanVideo) reader(src io.ReaderAt) io.Reader {
	rs := []io.Reader{bytes.NewReader(v.head)}
	for _, p := range v.parts {
		rs = append(rs, io.NewSectionReader(src, p.off, p.n))
	}
	return io.MultiReader(rs...)
}

// An MP4 or MOV file is a row of boxes: a size, a type of four letters, and a
// body that can hold more boxes.
type mp4box struct {
	typ  string
	body []byte
}

func makeBox(typ string, parts ...[]byte) []byte {
	b := append(make([]byte, 4, 8), typ...)
	for _, p := range parts {
		b = append(b, p...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// boxes splits a body into the boxes it holds.
func boxes(b []byte) ([]mp4box, error) {
	var out []mp4box
	for len(b) >= 8 {
		n, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		if n == 1 && len(b) >= 16 {
			n, head = binary.BigEndian.Uint64(b[8:]), 16
		} else if n == 0 {
			if out != nil && binary.BigEndian.Uint32(b[4:]) == 0 {
				return out, nil // QuickTime may close a list with four empty bytes
			}
			n = uint64(len(b))
		}
		if n < head || n > uint64(len(b)) {
			return nil, errBadVideo
		}
		out = append(out, mp4box{string(b[4:8]), b[head:n]})
		b = b[n:]
	}
	return out, nil
}

// child returns the body of the first box of a type, or nil.
func child(bs []mp4box, typ string) []byte {
	for _, b := range bs {
		if b.typ == typ {
			return b.body
		}
	}
	return nil
}

// inspectVideo reads the index of an uploaded video and prepares the new file.
func inspectVideo(src io.ReaderAt, size int64) (*cleanVideo, error) {
	ftyp, moov, err := findIndex(src, size)
	if err != nil {
		return nil, err
	}
	top, err := boxes(moov)
	if err != nil {
		return nil, err
	}
	mvhd := timeless(child(top, "mvhd"), 100)
	if mvhd == nil {
		return nil, errBadVideo
	}
	var image, sound *track
	for _, b := range top {
		if b.typ != "trak" {
			continue
		}
		t, err := readTrack(b.body, size)
		if err != nil {
			return nil, err
		}
		if t == nil {
			continue // subtitles, GPS and anything else
		}
		if t.kind == "vide" && image == nil {
			image = t
		} else if t.kind == "soun" && sound == nil {
			sound = t
		}
	}
	if image == nil {
		return nil, errBadVideo
	}
	tracks := []*track{image}
	if sound != nil {
		tracks = append(tracks, sound)
	}

	// The chunks of both tracks, in the order in which they were recorded.
	var all []*chunk
	var total int64
	for _, t := range tracks {
		for i := range t.chunks {
			all = append(all, &t.chunks[i])
			total += t.chunks[i].n
			if total > size {
				return nil, errBadVideo // a small file that would grow into a huge one
			}
		}
	}
	slices.SortStableFunc(all, func(a, b *chunk) int {
		switch {
		case a.off < b.off:
			return -1
		case a.off > b.off:
			return 1
		}
		return 0
	})

	v := &cleanVideo{width: image.width, height: image.height}
	at := int64(0)
	for _, c := range all {
		c.at = at
		at += c.n
		if c.n == 0 {
			continue
		}
		if k := len(v.parts); k > 0 && v.parts[k-1].off+v.parts[k-1].n == c.off {
			v.parts[k-1].n += c.n
		} else {
			v.parts = append(v.parts, c.span)
		}
	}
	build := func(start int64) []byte {
		parts := [][]byte{makeBox("mvhd", mvhd)}
		for _, t := range tracks {
			parts = append(parts, t.build(start))
		}
		return append(makeBox("ftyp", ftyp), makeBox("moov", parts...)...)
	}
	start := int64(len(build(0))) + 8
	if start+total > 1<<32-1 {
		return nil, errBadVideo
	}
	v.head = binary.BigEndian.AppendUint32(build(start), uint32(total+8))
	v.head = append(v.head, "mdat"...)
	v.size = start + total
	return v, nil
}

// findIndex walks over the outer boxes. The images themselves are skipped.
func findIndex(src io.ReaderAt, size int64) (ftyp, moov []byte, err error) {
	for at, i := int64(0), 0; at+8 <= size && i < 10000; i++ {
		var h [16]byte
		if _, err := src.ReadAt(h[:min(16, size-at)], at); err != nil && err != io.EOF {
			return nil, nil, err
		}
		n, head := int64(binary.BigEndian.Uint32(h[:])), int64(8)
		if n == 1 {
			n, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		} else if n == 0 {
			n = size - at
		}
		if n < head || n > size-at {
			break // some phones put their own notes after the video
		}
		typ := string(h[4:8])
		if typ == "ftyp" && ftyp == nil && n-head <= 256 || typ == "moov" && moov == nil && n-head <= maxVideoIndex {
			body := make([]byte, n-head)
			if _, err := src.ReadAt(body, at+head); err != nil && err != io.EOF {
				return nil, nil, err
			}
			if typ == "ftyp" {
				ftyp = body
			} else {
				moov = body
			}
		}
		if typ == "moof" {
			return nil, nil, errBadVideo // cut into pieces for streaming
		}
		at += n
	}
	if len(ftyp) < 8 || moov == nil {
		return nil, nil, errBadVideo
	}
	return ftyp, moov, nil
}

// timeless copies a box that starts with a version, and clears the date.
func timeless(b []byte, least int) []byte {
	if len(b) < least || len(b) > 1024 {
		return nil
	}
	b = bytes.Clone(b)
	n := 8
	if b[0] == 1 {
		n = 16
	}
	clear(b[4 : 4+n])
	return b
}

type chunk struct {
	span
	at int64 // the place in the new file, counted from the first chunk
}

type track struct {
	kind          string // vide or soun
	tkhd, mdhd    []byte
	hdlr          []byte
	edits         []byte
	media         []byte // the box that says how to show or play this track
	tables        []byte // how the samples follow each other
	chunks        []chunk
	width, height int
}

func (t *track) build(start int64) []byte {
	offsets := binary.BigEndian.AppendUint32(make([]byte, 4), uint32(len(t.chunks)))
	for _, c := range t.chunks {
		offsets = binary.BigEndian.AppendUint32(offsets, uint32(start+c.at))
	}
	here := makeBox("dinf", makeBox("dref", []byte{0, 0, 0, 0, 0, 0, 0, 1}, makeBox("url ", []byte{0, 0, 0, 1})))
	return makeBox("trak", makeBox("tkhd", t.tkhd), t.edits, makeBox("mdia", makeBox("mdhd", t.mdhd), makeBox("hdlr", t.hdlr),
		makeBox("minf", t.media, here, makeBox("stbl", t.tables, makeBox("stco", offsets)))))
}

// readTrack returns nil for a track that is not needed to play the video.
func readTrack(b []byte, size int64) (*track, error) {
	trak, err := boxes(b)
	if err != nil {
		return nil, err
	}
	mdia, err := boxes(child(trak, "mdia"))
	if err != nil {
		return nil, err
	}
	hdlr := child(mdia, "hdlr")
	if len(hdlr) < 12 {
		return nil, nil
	}
	t := &track{kind: string(hdlr[8:12])}
	if t.kind != "vide" && t.kind != "soun" {
		return nil, nil
	}
	t.hdlr = append(bytes.Clone(hdlr[:12]), make([]byte, 13)...) // without the name of the maker
	minf, err := boxes(child(mdia, "minf"))
	if err != nil {
		return nil, err
	}
	stbl, err := boxes(child(minf, "stbl"))
	if err != nil {
		return nil, err
	}
	stsd := child(stbl, "stsd")
	if len(stsd) < 16 {
		return nil, nil
	}
	codecs, media := videoCodecs, "vmhd"
	if t.kind == "soun" {
		codecs, media = soundCodecs, "smhd"
	}
	if !slices.Contains(codecs, string(stsd[12:16])) {
		return nil, nil
	}
	t.tkhd, t.mdhd = timeless(child(trak, "tkhd"), 84), timeless(child(mdia, "mdhd"), 24)
	if t.tkhd == nil || t.mdhd == nil {
		return nil, errBadVideo
	}
	t.tkhd[3] |= 3 // switched on
	if m := child(minf, media); m != nil && len(m) <= 64 {
		t.media = makeBox(media, m)
	}
	if edts, err := boxes(child(trak, "edts")); err == nil {
		if elst := child(edts, "elst"); elst != nil {
			t.edits = makeBox("edts", makeBox("elst", elst))
		}
	}
	for _, x := range stbl {
		switch x.typ {
		case "stsd", "stts", "ctts", "cslg", "stss", "stps", "stsc", "stsz", "sgpd", "sbgp":
			t.tables = append(t.tables, makeBox(x.typ, x.body)...)
		}
	}
	if t.kind == "vide" {
		// The size and the way the phone was held are at the end of the box.
		e := t.tkhd[len(t.tkhd)-44:]
		t.width, t.height = int(binary.BigEndian.Uint16(e[36:])), int(binary.BigEndian.Uint16(e[40:]))
		if binary.BigEndian.Uint32(e) == 0 {
			t.width, t.height = t.height, t.width
		}
		if t.width < 1 || t.height < 1 {
			return nil, errBadVideo
		}
	}
	t.chunks, err = readChunks(stbl, size)
	return t, err
}

// readChunks finds out which parts of the file belong to a track.
func readChunks(stbl []mp4box, size int64) ([]chunk, error) {
	u32 := func(b []byte, i int) uint64 { return uint64(binary.BigEndian.Uint32(b[i:])) }
	stsz, stsc := child(stbl, "stsz"), child(stbl, "stsc")
	offs, wide := child(stbl, "stco"), uint64(4)
	if offs == nil {
		offs, wide = child(stbl, "co64"), 8
	}
	if len(stsz) < 12 || len(stsc) < 8 || len(offs) < 8 {
		return nil, errBadVideo
	}
	same, samples := u32(stsz, 4), u32(stsz, 8)
	runs, count := u32(stsc, 4), u32(offs, 4)
	if (same == 0 && uint64(len(stsz)-12) < samples*4) || uint64(len(stsc)-8) < runs*12 || uint64(len(offs)-8) < count*wide {
		return nil, errBadVideo
	}
	out := make([]chunk, 0, count)
	run, sample := uint64(0), uint64(0)
	for i := range count {
		for run+1 < runs && u32(stsc, int(8+(run+1)*12)) <= i+1 {
			run++
		}
		var n, off uint64
		if run < runs {
			per := min(u32(stsc, int(8+run*12+4)), samples-sample)
			if same != 0 {
				n = per * same
			} else {
				for k := range per {
					n += u32(stsz, int(12+(sample+k)*4))
				}
			}
			sample += per
		}
		if wide == 4 {
			off = u32(offs, int(8+i*4))
		} else {
			off = binary.BigEndian.Uint64(offs[8+i*8:])
		}
		if n > uint64(size) || (n > 0 && off > uint64(size)-n) {
			return nil, errBadVideo
		}
		if n == 0 {
			off = 0
		}
		out = append(out, chunk{span: span{int64(off), int64(n)}})
	}
	return out, nil
}
