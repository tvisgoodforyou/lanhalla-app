package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// voiceType is part of the migrations: never change it once released.
//
// Files in the chat can now also be sound. The list of types was a rule on the
// column itself, so the column is made again. seconds is 0 for a picture.
const voiceType = `
ALTER TABLE files ADD COLUMN type2 TEXT NOT NULL DEFAULT 'image/jpeg' CHECK (type2 IN ('image/jpeg','image/gif','audio/wav'));
UPDATE files SET type2 = type;
ALTER TABLE files DROP COLUMN type;
ALTER TABLE files RENAME COLUMN type2 TO type;
ALTER TABLE files ADD COLUMN seconds INTEGER NOT NULL DEFAULT 0;
`

const (
	voiceRate    = 16000 // samples a second, of two bytes each
	maxVoiceTime = 120   // seconds
)

// cleanVoice makes a new sound file with only the samples of an uploaded one.
// The phone always sends plain samples, so that every device can play them and
// nothing has to be unpacked here. Notes in the file are left out.
func cleanVoice(data []byte) (cleanFile, error) {
	var format, sound []byte
	for b := data[12:]; len(b) >= 8 && sound == nil; {
		n := uint64(binary.LittleEndian.Uint32(b[4:]))
		if n > uint64(len(b)-8) {
			return cleanFile{}, errBadImage
		}
		switch body := b[8 : 8+n]; string(b[:4]) {
		case "fmt ":
			format = body
		case "data":
			sound = body
		}
		b = b[min(uint64(len(b)), 8+n+n%2):]
	}
	want := []byte{1, 0, 1, 0} // plain samples, one channel
	want = binary.LittleEndian.AppendUint32(want, voiceRate)
	want = binary.LittleEndian.AppendUint32(want, voiceRate*2)
	want = append(want, 2, 0, 16, 0)
	// Half a second extra, because a phone does not stop at exactly two minutes.
	if len(format) < 16 || !bytes.Equal(format[:16], want) || len(sound) < voiceRate/5 || len(sound)%2 != 0 || len(sound) > maxVoiceTime*voiceRate*2+voiceRate {
		return cleanFile{}, errBadImage
	}
	out := append(make([]byte, 0, 44+len(sound)), "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(36+len(sound)))
	out = append(append(out, "WAVEfmt \x10\x00\x00\x00"...), want...)
	out = binary.LittleEndian.AppendUint32(append(out, "data"...), uint32(len(sound)))
	out = append(out, sound...)
	sum := sha256.Sum256(out)
	return cleanFile{data: out, typ: "audio/wav", hash: hex.EncodeToString(sum[:]), seconds: max(1, (len(sound)+voiceRate)/(voiceRate*2))}, nil
}

func isVoice(data []byte) bool {
	return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE"
}
