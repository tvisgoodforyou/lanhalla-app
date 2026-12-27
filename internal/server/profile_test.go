package server

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"path/filepath"
	"testing"
)

// testPhoto is a wide photo with a red middle and a note about the location.
func testPhoto(secret string) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	for y := range 600 {
		for x := range 1200 {
			c := color.RGBA{0, 0, 255, 255}
			if x >= 300 && x < 900 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var j bytes.Buffer
	jpeg.Encode(&j, img, nil)
	data := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	return append(data, j.Bytes()[2:]...)
}

func TestClanTag(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	noor.call(200, "PUT", "/api/me/clan", m{"clan": " [WOLF] "})
	if got := noor.call(200, "GET", "/api/me", nil)["me"].(m)["clan"]; got != "WOLF" {
		t.Errorf("got %v", got)
	}
	for _, bad := range []string{"TELANG!", "a\u202eb"} {
		noor.call(400, "PUT", "/api/me/clan", m{"clan": bad})
	}
	noor.call(400, "PUT", "/api/me/clan", m{"clan": "X", "id": ids[1]}) // nobody else's
	seen := false
	for _, r := range tank.call(200, "GET", "/api/me", nil)["ladders"].(m)["0"].([]any) {
		seen = seen || r.(m)["name"] == "Noor" && r.(m)["clan"] == "WOLF"
	}
	if !seen {
		t.Error("others do not see the clan tag in the ladder")
	}
	at(t, h, lanAddr, lanHost).call(401, "PUT", "/api/me/clan", m{"clan": "X"})
	tank.call(403, "DELETE", fmt.Sprintf("/api/admin/players/%d/profile", ids[0]), nil)
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/players/%d/profile", ids[0]), nil)
	if got := noor.call(200, "GET", "/api/me", nil)["me"].(m)["clan"]; got != nil {
		t.Errorf("the organiser cleared it, but it is %v", got)
	}
	noor.call(200, "PUT", "/api/me/clan", m{"clan": "WOLF"})
	noor.call(200, "PUT", "/api/me/clan", m{"clan": ""})
	for range 20 {
		tank.raw("PUT", "/api/me/clan", "application/json", []byte(`{"clan":"X"}`))
	}
	tank.call(429, "PUT", "/api/me/clan", m{"clan": "Y"})
}

func TestProfilePhoto(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	url, adminURL := fmt.Sprintf("/api/players/%d/photo", ids[0]), fmt.Sprintf("/api/admin/players/%d/photo", ids[0])
	tank.call(404, "GET", url, nil)

	secret := "GPS-51.05,3.72"
	put := func(want int, data []byte) {
		t.Helper()
		if w := noor.raw("PUT", "/api/me/photo", "image/jpeg", data); w.Code != want {
			t.Fatalf("photo gave %d %s", w.Code, w.Body)
		}
	}
	put(200, testPhoto(secret))
	w := tank.raw("GET", url, "", nil)
	img, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != photoSize || img.Bounds().Dy() != photoSize {
		t.Fatalf("got %d, %v", w.Code, err)
	}
	for _, x := range []int{4, photoSize - 5} { // only the middle is left
		if r, _, b, _ := img.At(x, 100).RGBA(); r < 0xc000 || b > 0x4000 {
			t.Errorf("wrong part of the photo at %d", x)
		}
	}
	if bytes.Contains(w.Body.Bytes(), []byte(secret)) {
		t.Error("the photo still holds the location")
	}

	// Only for players and the organiser.
	at(t, h, lanAddr, lanHost).call(401, "GET", url, nil)
	at(t, h, lanAddr, lanHost).call(401, "PUT", "/api/me/photo", nil)
	tank.call(403, "GET", adminURL, nil)
	if w := admin.raw("GET", adminURL, "", nil); w.Code != 200 {
		t.Errorf("the organiser got %d", w.Code)
	}

	bomb := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\xff\xff\x00\x00\xff\xff\x08\x02\x00\x00\x00")
	for _, b := range [][]byte{[]byte("<svg onload=alert(1)>"), nil, bomb, make([]byte, maxLogoBytes+1)} {
		put(400, b)
	}
	if w := tank.raw("GET", url, "", nil); w.Code != 200 {
		t.Error("a bad upload removed the photo")
	}

	noor.call(200, "DELETE", "/api/me/photo", nil)
	tank.call(404, "GET", url, nil)
	put(200, testPhoto(secret))
	noor.call(200, "PUT", "/api/me/clan", m{"clan": "WOLF"})
	noor.call(200, "DELETE", "/api/me", nil)
	tank.call(404, "GET", url, nil)
	var left int
	if err := a.store.db.QueryRow("SELECT COUNT(*) FROM players WHERE id = ? AND (clan <> '' OR photo IS NOT NULL OR photo_version <> 0)", ids[0]).Scan(&left); err != nil || left != 0 {
		t.Errorf("something of the profile is left: %d %v", left, err)
	}
}

func TestProfileUpgradeKeepsPlayers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "oud.db")
	all := migrations
	migrations = all[:3]
	s, err := OpenStore(p)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO players (name, name_key, created) VALUES ('Noor', 'noor', '2026-12-27T10:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = OpenStore(p); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ps, err := s.players(false); err != nil || len(ps) != 1 || ps[0].Name != "Noor" || ps[0].Clan != "" || ps[0].Photo != 0 {
		t.Errorf("got %+v, %v", ps, err)
	}
}
