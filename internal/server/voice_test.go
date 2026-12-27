package server

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

// testVoice makes a sound file as the page does, with extra parts before the sound.
func testVoice(samples int, extra string) []byte {
	sound := make([]byte, samples*2)
	for i := range samples {
		binary.LittleEndian.PutUint16(sound[i*2:], uint16(i*37))
	}
	part := func(name string, b []byte) []byte {
		out := binary.LittleEndian.AppendUint32([]byte(name), uint32(len(b)))
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
		return append(out, b...)
	}
	format := []byte{1, 0, 1, 0, 0x80, 0x3e, 0, 0, 0, 0x7d, 0, 0, 2, 0, 16, 0}
	b := append([]byte("WAVE"), part("fmt ", format)...)
	if extra != "" {
		b = append(b, part("LIST", []byte(extra))...)
	}
	return part("RIFF", append(b, part("data", sound)...))
}

func TestVoiceMessage(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	c := newChat(noor, "direct", m{"player": ids[1]})
	upload(noor, append(testVoice(voiceRate*3, "GEHEIMgps"), "GEHEIMstaart"...))
	noor.call(200, "POST", c+"/messages", m{"text": "", "file": 1})
	if f := lastMessage(tank, c)["file"].(m); f["seconds"] != 3.0 || f["gif"] != false {
		t.Errorf("got %v", f)
	}
	if !strings.Contains(body(tank, "/api/chats"), `"seconds":3`) {
		t.Error("the list of chats does not know that it is sound")
	}
	w := tank.raw("GET", "/api/files/1", "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || !bytes.Equal(w.Body.Bytes(), testVoice(voiceRate*3, "")) {
		t.Errorf("got %d, %s, %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
	if w.Header().Get("Cache-Control") != "private, max-age=3600" {
		t.Error("the sound may be kept by others")
	}
	tank.header.Set("Range", "bytes=0-1")
	if w := tank.raw("GET", "/api/files/1", "", nil); w.Code != 206 || w.Body.String() != "RI" {
		t.Errorf("a part gave %d", w.Code)
	}
	tank.header.Del("Range")
	pixel.call(404, "GET", "/api/files/1", nil)
	id := lastMessage(tank, c)["id"]
	tank.call(200, "POST", c+"/messages", m{"text": "ok", "reply": id})
	if q := lastMessage(noor, c)["reply"].(m); q["voice"] != true {
		t.Errorf("quote %v", q)
	}
	tank.call(200, "POST", fmt.Sprintf("/api/messages/%v/report", id), m{})
	if !strings.Contains(body(admin, "/api/admin/reports"), `"voice":true`) {
		t.Error("the organiser does not see that it is sound")
	}
	if w := admin.raw("GET", "/api/admin/reports/1/file", "", nil); w.Code != 200 {
		t.Errorf("the organiser cannot listen: %d", w.Code)
	}
}

func TestBadVoice(t *testing.T) {
	good := testVoice(voiceRate, "")
	at := func(i int, v byte) []byte { b := bytes.Clone(good); b[i] = v; return b }
	for name, b := range map[string][]byte{
		"too long": testVoice(voiceRate*(maxVoiceTime+1), ""), "too short": testVoice(100, ""), "only a head": good[:12], "cut off": good[:len(good)-5],
		"packed": at(20, 85), "stereo": at(22, 2), "another speed": at(24, 1), "a huge part": at(19, 255), "no format": append(bytes.Clone(good[:12]), good[36:]...),
	} {
		if _, err := cleanChatFile(b); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
	if f, err := cleanChatFile(testVoice(voiceRate*maxVoiceTime, "")); err != nil || f.seconds != maxVoiceTime {
		t.Errorf("two minutes: %v %d", err, f.seconds)
	}
}

// Pictures from before voice messages stay as they were.
func TestVoiceMigrationKeepsPictures(t *testing.T) {
	all := migrations
	defer func() { migrations = all }()
	path := t.TempDir() + "/x.db"
	migrations = all[:9]
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO players (id, name, created) VALUES (1,'a','');
		INSERT INTO files (player_id, hash, type, width, height, size, data, created, sent) VALUES (1,'x','image/gif',4,3,2,x'0102',5,1);
		INSERT INTO chats (kind) VALUES ('group');
		INSERT INTO messages (chat_id, player_id, kind, file_id, created) VALUES (1,1,'message',1,'')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	migrations = all
	if s, err = OpenStore(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var row string
	if err := s.db.QueryRow(`SELECT f.type || f.width || f.height || hex(f.data) || f.sent || f.seconds FROM messages m JOIN files f ON f.id = m.file_id`).Scan(&row); err != nil || row != "image/gif43010210" {
		t.Errorf("got %q %v", row, err)
	}
	if _, err := s.db.Exec("UPDATE files SET type = 'text/html'"); err == nil {
		t.Error("any type is allowed")
	}
}
