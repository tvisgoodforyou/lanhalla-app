package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testPhoto(w, h int) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil)
	// The way a phone writes notes such as the location into a photo.
	note := []byte("Exif\x00\x00GPSGEHEIM")
	app1 := append([]byte{0xff, 0xe1, 0, byte(len(note) + 2)}, note...)
	return append(append(bytes.Clone(b.Bytes()[:2]), app1...), b.Bytes()[2:]...)
}

// testVideo has a location in its notes, in a hidden GPS track and behind the video.
func testVideo(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/gps.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("GPSGEHEIM")) || !bytes.Contains(b, []byte("+51.0543")) {
		t.Fatal("the test video has no location")
	}
	return b
}

// addTo puts a file in the album and returns its path.
func addTo(c *client, wall string, data []byte) string {
	c.t.Helper()
	w := c.raw("POST", "/api/album?wall="+wall+"&caption=Finale%20%F0%9F%8E%89", "application/octet-stream", data)
	if w.Code != 200 {
		c.t.Fatalf("upload gave %d %s", w.Code, w.Body)
	}
	var id int
	fmt.Sscanf(w.Body.String(), `{"id":%d}`, &id)
	return fmt.Sprintf("/api/album/%d", id)
}

func filesIn(t *testing.T, dir string) (out []string) {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range es {
		out = append(out, e.Name())
	}
	return
}

func albumParty(t *testing.T) (a *App, admin, noor, tank *client, ids []int) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	return a, admin, login(t, h, codes[0]), login(t, h, codes[1]), ids
}

func TestAlbumKeepsNoLocation(t *testing.T) {
	a, _, noor, _, _ := albumParty(t)
	for _, data := range [][]byte{testPhoto(3000, 1000), testGif(3), testVideo(t)} {
		addTo(noor, "photo", data)
	}
	dir := a.store.filesDir()
	names := filesIn(t, dir)
	if len(names) != 3 {
		t.Fatalf("got %v", names)
	}
	for _, n := range names {
		b, _ := os.ReadFile(filepath.Join(dir, n))
		if bytes.Contains(b, []byte("GPSGEHEIM")) || bytes.Contains(b, []byte("51.05")) {
			t.Errorf("%s still holds the location", n)
		}
		if strings.HasSuffix(n, ".mp4") {
			v, err := inspectVideo(bytes.NewReader(b), int64(len(b)))
			if err != nil || v.width != 96 || v.height != 64 || v.size != int64(len(b)) {
				t.Errorf("the new video is broken: %+v, %v", v, err)
			}
			if bytes.Index(b, []byte("moov")) > bytes.Index(b, []byte("mdat")) {
				t.Error("the index should come first, so that a video starts right away")
			}
		}
	}
	items := noor.call(200, "GET", "/api/album?wall=photo", nil)["items"].([]any)
	if p := items[2].(m); p["width"] != 2560.0 || p["thumb"] != true || p["name"] != "Noor" || p["caption"] != "Finale 🎉" {
		t.Errorf("got %v", p)
	}
}

func TestBrokenVideos(t *testing.T) {
	good := testVideo(t)
	try := func(b []byte) (*cleanVideo, error) {
		v, err := inspectVideo(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		n, err := io.Copy(io.Discard, v.reader(bytes.NewReader(b)))
		if err != nil || n != v.size || n > int64(2*len(b))+4096 {
			t.Fatalf("wrote %d bytes, expected %d: %v", n, v.size, err)
		}
		return v, nil
	}
	if _, err := try(good); err != nil {
		t.Fatal(err)
	}
	for n := range len(good) {
		try(good[:n])
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		b := bytes.Clone(good)
		for range 1 + rnd.IntN(4) {
			b[rnd.IntN(len(b))] = []byte{0, 1, 0x7f, 0xff, byte(rnd.Uint32())}[rnd.IntN(5)]
		}
		try(b)
	}
	// Every chunk points at the same bytes: a small file that grows.
	b := bytes.Clone(good)
	at := bytes.Index(b, []byte("stsz"))
	for i := at + 16; i < at+16+40; i += 4 {
		copy(b[i:], []byte{0, 0, 0x10, 0})
	}
	if _, err := try(b); err == nil {
		t.Error("a video that grows was accepted")
	}
	for _, bad := range [][]byte{nil, []byte("ftyp"), []byte("\x00\x00\x00\x10ftypheic\x00\x00\x00\x00")} {
		if _, err := try(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestAlbumRights(t *testing.T) {
	a, admin, noor, tank, _ := albumParty(t)
	photo, video := addTo(noor, "photo", testPhoto(800, 600)), addTo(noor, "meme", testVideo(t))
	stranger := at(t, noor.h, lanAddr, lanHost)
	for _, p := range []string{"/api/album?wall=photo", photo, photo + "/thumb", photo + "/file", "/api/album.zip", "/api/admin/album", "/api/admin" + photo[4:] + "/file", "/api/screen/album"} {
		if w := stranger.raw("GET", p, "", nil); w.Code != 401 && w.Code != 403 {
			t.Errorf("a stranger got %d for %s", w.Code, p)
		}
	}
	if w := stranger.raw("POST", "/api/album?wall=photo", "", testPhoto(9, 9)); w.Code != 401 {
		t.Errorf("a stranger got %d for an upload", w.Code)
	}
	tank.call(403, "DELETE", photo, nil)
	tank.call(403, "DELETE", "/api/admin"+photo[4:], nil)
	tank.call(403, "PUT", "/api/admin/album-rules", m{"videoMB": 1, "totalGB": 1, "screen": true})

	// The still of a video: only from its owner, once, and only a picture.
	if w := tank.raw("PUT", video+"/poster", "image/jpeg", testPhoto(90, 60)); w.Code != 403 {
		t.Errorf("got %d", w.Code)
	}
	if w := noor.raw("PUT", video+"/poster", "image/jpeg", []byte("<svg>")); w.Code != 400 {
		t.Errorf("got %d", w.Code)
	}
	for _, want := range []int{200, 409} {
		if w := noor.raw("PUT", video+"/poster", "image/jpeg", testPhoto(90, 60)); w.Code != want {
			t.Errorf("got %d, want %d", w.Code, want)
		}
	}

	// Reactions: one for each player.
	tank.call(200, "PUT", photo+"/reaction", m{"emoji": "👍"})
	tank.call(200, "PUT", photo+"/reaction", m{"emoji": "😂"})
	noor.call(200, "PUT", photo+"/reaction", m{"emoji": "👍"})
	noor.call(200, "PUT", photo+"/reaction", m{"emoji": ""})
	tank.call(400, "PUT", photo+"/reaction", m{"emoji": "<b>"})
	tank.call(200, "POST", photo+"/comments", m{"text": "Wat een finale"})
	noor.call(200, "POST", photo+"/comments", m{"text": "Zeker"})
	tank.call(400, "POST", photo+"/comments", m{"text": "  "})
	one := tank.call(200, "GET", photo, nil)
	if rs := one["item"].(m)["reactions"].([]any); len(rs) != 1 || rs[0].(m)["emoji"] != "😂" || rs[0].(m)["name"] != "Tank" {
		t.Errorf("got %v", rs)
	}
	if len(one["comments"].([]any)) != 2 {
		t.Errorf("got %v", one["comments"])
	}
	tank.call(404, "DELETE", "/api/album-comments/2", nil)
	noor.call(200, "DELETE", "/api/album-comments/1", nil) // below their own photo
	admin.call(200, "DELETE", "/api/admin/album-comments/2", nil)

	// A report is for the organiser only, and takes the photo off the screen.
	noor.call(400, "POST", photo+"/report", m{})
	tank.call(200, "POST", photo+"/report", m{})
	if strings.Contains(body(noor, photo), "reports") || strings.Contains(body(noor, "/api/album?wall=photo"), "reports") {
		t.Error("the owner can see the report")
	}
	if n := len(admin.call(200, "GET", "/api/admin/album?reported", nil)["items"].([]any)); n != 1 {
		t.Errorf("%d reported", n)
	}
	if n := admin.call(200, "GET", "/api/admin/state", nil)["album"].(m)["reports"]; n != 1.0 {
		t.Errorf("%v reported", n)
	}

	admin.call(200, "DELETE", "/api/admin"+photo[4:], nil)
	noor.call(200, "DELETE", video, nil)
	noor.call(404, "GET", photo, nil)
	if left := filesIn(t, a.store.filesDir()); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

func TestAlbumLimits(t *testing.T) {
	a, admin, noor, _, _ := albumParty(t)
	refuse := func(want string, data []byte) {
		t.Helper()
		if w := noor.raw("POST", "/api/album?wall=photo", "", data); !strings.Contains(w.Body.String(), `"`+want+`"`) {
			t.Errorf("got %d %s, want %s", w.Code, w.Body, want)
		}
	}
	rules := func(mb, gb int) {
		admin.call(200, "PUT", "/api/admin/album-rules", m{"videoMB": mb, "totalGB": gb, "screen": true})
	}
	admin.call(400, "PUT", "/api/admin/album-rules", m{"videoMB": 5000, "totalGB": 1, "screen": true})
	refuse("album_bad_file", []byte("<html>"))
	refuse("album_bad_video", append(testVideo(t)[:600:600], make([]byte, 100)...))
	rules(1, 1)
	refuse("album_too_big", append(testVideo(t), make([]byte, 1<<20)...))
	rules(0, 1)
	refuse("album_no_video", testVideo(t))
	rules(100, 1)
	addTo(noor, "photo", testPhoto(50, 50))
	if _, err := a.store.db.Exec("UPDATE album_items SET size = ?", 1<<30); err != nil {
		t.Fatal(err)
	}
	refuse("album_full", testPhoto(50, 50))
	if n := filesIn(t, a.store.filesDir()); len(n) != 1 {
		t.Errorf("a refused upload left something: %v", n)
	}
	if r := noor.raw("POST", "/api/album?wall=x", "", testPhoto(5, 5)); r.Code != 400 {
		t.Errorf("got %d", r.Code)
	}
}

func TestAlbumPagesAndDownload(t *testing.T) {
	a, _, noor, tank, _ := albumParty(t)
	addTo(noor, "photo", testPhoto(60, 40))
	video := addTo(tank, "meme", testVideo(t))
	for range albumPage {
		addTo(noor, "photo", testPhoto(60, 40))
	}
	first := noor.call(200, "GET", "/api/album?wall=photo", nil)
	if len(first["items"].([]any)) != albumPage || first["more"] != true {
		t.Errorf("wrong first page")
	}
	next := noor.call(200, "GET", "/api/album?wall=photo&before=3", nil)
	if len(next["items"].([]any)) != 1 || next["more"] != false {
		t.Errorf("wrong second page: %v", next)
	}
	again := noor.call(200, "GET", "/api/album?wall=photo&from=3", nil)
	if len(again["items"].([]any)) != albumPage || again["more"] != true {
		t.Errorf("wrong refresh")
	}
	if s := noor.call(200, "GET", "/api/me", nil)["album"].(m); s["count"] != 62.0 || len(s["last"].([]any)) != 4 {
		t.Errorf("got %v", s)
	}

	// A phone asks for a video in pieces.
	noor.header.Set("Range", "bytes=4-7")
	w := noor.raw("GET", video+"/file", "", nil)
	if w.Code != 206 || w.Body.String() != "ftyp" || w.Header().Get("Content-Type") != "video/mp4" {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
	noor.header = http.Header{}

	w = noor.raw("GET", "/api/album.zip", "", nil)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(z.File) != 62 || !strings.HasPrefix(z.File[0].Name, "album/20") || !strings.HasSuffix(z.File[0].Name, " Noor 1.jpg") || !strings.HasSuffix(z.File[1].Name, " Tank 2.mp4") {
		t.Errorf("got %d files: %s, %s", len(z.File), z.File[0].Name, z.File[1].Name)
	}
	if got := zipName(`a/..\b:"c". `); strings.ContainsAny(got, `/\:"`) || strings.HasSuffix(got, ".") {
		t.Errorf("got %q", got)
	}
	_ = a
}

func TestAlbumOnBigScreen(t *testing.T) {
	_, admin, noor, tank, _ := albumParty(t)
	photo := addTo(noor, "photo", testPhoto(60, 40))
	other := addTo(noor, "photo", testPhoto(60, 40))
	tv := at(t, noor.h, lanAddr, lanHost)
	link := func() {
		tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	}
	link()
	items := func() []any { return tv.call(200, "GET", "/api/screen/album", nil)["items"].([]any) }
	src := items()[0].(m)["src"].(string)
	tv.header = http.Header{}
	if w := tv.raw("GET", src, "", nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("got %d", w.Code)
	}
	// The key opens one photo, and nothing else.
	id := func(p string) string { return p[strings.LastIndex(p, "/")+1:] }
	tv.call(401, "GET", strings.Replace(src, "/"+id(other)+"?", "/"+id(photo)+"?", 1), nil)
	tv.call(401, "GET", strings.Split(src, "?")[0], nil)

	link()
	tank.call(200, "POST", other+"/report", m{})
	if len(items()) != 1 {
		t.Error("a reported photo is still on the screen")
	}
	tv.call(404, "GET", src, nil)
	admin.call(200, "DELETE", "/api/admin"+other[4:]+"/reports", nil)
	if len(items()) != 2 {
		t.Error("the photo did not come back")
	}
	admin.call(200, "PUT", "/api/admin/album-rules", m{"videoMB": 100, "totalGB": 10, "screen": false})
	if len(items()) != 0 {
		t.Error("the screen is switched off")
	}
	tv.call(404, "GET", src, nil)
	admin.call(200, "POST", "/api/admin/screen-link", m{})
	tv.call(401, "GET", src, nil)
}

func TestDeletingAccountErasesAlbum(t *testing.T) {
	a, _, noor, tank, _ := albumParty(t)
	mine, theirs := addTo(noor, "photo", testPhoto(60, 40)), addTo(tank, "photo", testPhoto(60, 40))
	noor.call(200, "POST", theirs+"/comments", m{"text": "GEHEIM"})
	noor.call(200, "PUT", theirs+"/reaction", m{"emoji": "👍"})
	noor.call(200, "DELETE", "/api/me", nil)
	tank.call(404, "GET", mine, nil)
	if s := body(tank, theirs); strings.Contains(s, "GEHEIM") || strings.Contains(s, "👍") {
		t.Errorf("got %s", s)
	}
	if n := filesIn(t, a.store.filesDir()); len(n) != 1 {
		t.Errorf("files left: %v", n)
	}
}

func TestTidyAlbum(t *testing.T) {
	a, _, noor, _, _ := albumParty(t)
	addTo(noor, "photo", testPhoto(60, 40))
	dir := a.store.filesDir()
	for _, n := range []string{".album-123", "album" + strings.Repeat("a", 26) + ".mp4", "van-iemand-anders.txt"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	a.store.tidyAlbum(time.Hour)
	if n := filesIn(t, dir); len(n) != 4 {
		t.Errorf("new files are gone: %v", n)
	}
	a.store.tidyAlbum(0)
	if n := filesIn(t, dir); len(n) != 2 {
		t.Errorf("got %v", n)
	}
}
