package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPiModel(t *testing.T) {
	light, small := []string{"cast"}, []string{"cast", "album"}
	for text, want := range map[string][]string{
		"Raspberry Pi Model B Rev 2":               small,
		"Raspberry Pi Model B Plus Rev 1.2":        small,
		"Raspberry Pi Zero Rev 1.3":                small,
		"Raspberry Pi Zero W Rev 1.1":              small,
		"Raspberry Pi Compute Module Rev 1.0":      small,
		"Raspberry Pi 2 Model B Rev 1.1":           light,
		"Raspberry Pi 3 Model B Plus Rev 1.3":      light,
		"Raspberry Pi 3 Model A Plus Rev 1.0":      light,
		"Raspberry Pi Zero 2 W Rev 1.0":            light,
		"Raspberry Pi Compute Module 3 Plus Rev 1": light,
		"Raspberry Pi 4 Model B Rev 1.5":           {},
		"Raspberry Pi 400 Rev 1.0":                 {},
		"Raspberry Pi 5 Model B Rev 1.0":           {},
		"Raspberry Pi 500 Rev 1.0":                 {},
		"Raspberry Pi Compute Module 4 Rev 1.0":    {},
		"Raspberry Pi 6 Model B Rev 1.0":           {},
		"Some other board":                         {},
	} {
		if _, heavy := piModel(text + "\x00"); !slices.Equal(heavy, want) {
			t.Errorf("%s: %v, want %v", text, heavy, want)
		}
	}
	if model, _ := piModel("Raspberry Pi Zero W Rev 1.1\x00"); model != "Raspberry Pi Zero W" {
		t.Error(model)
	}
}

func TestMachineAsksOnce(t *testing.T) {
	before := modelFile
	modelFile = filepath.Join(t.TempDir(), "model")
	defer func() { modelFile = before }()
	board := func(name string) {
		if err := os.WriteFile(modelFile, []byte(name+" Rev 1.1\x00"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !loadMachine("").asked {
		t.Error("a PC gets a question")
	}
	board("Raspberry Pi Zero W")
	a, h := newApp(t)
	admin, _, codes := setUp(t, h)
	a.cast.cfg.On = true // from a time on another Pi
	state := func() m { return admin.call(200, "GET", "/api/admin/state", nil) }
	if x := state()["machine"].(m); x["ask"] != true || x["model"] != "Raspberry Pi Zero W" {
		t.Fatal(x)
	}
	login(t, h, codes[0]).call(403, "POST", "/api/admin/machine", m{"off": true})

	admin.call(200, "POST", "/api/admin/machine", m{"off": true})
	s := state()
	if s["machine"].(m)["ask"] != false || s["cast"].(m)["on"] != false || !slices.Contains(s["org"].(m)["off"].([]any), any("album")) {
		t.Fatal(s["machine"], s["cast"], s["org"])
	}
	// Turned on again by hand: a second answer does not change that.
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	admin.call(200, "POST", "/api/admin/machine", m{"off": true})
	if off := state()["org"].(m)["off"].([]any); len(off) != 0 {
		t.Fatal(off)
	}
	if !loadMachine(a.machineFile()).asked {
		t.Error("it asks again after a restart")
	}
	board("Raspberry Pi 3 Model B")
	if loadMachine(a.machineFile()).asked {
		t.Error("another Pi has other limits")
	}
}
