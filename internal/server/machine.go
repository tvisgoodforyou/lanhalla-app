package server

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Some models of the Raspberry Pi are too light for everything that Lanhalla can
// do. At the first start on such a Pi, the main organiser sees what is too much
// and turns it off with one click, or keeps it. Later it can be turned on again
// in the usual place, which then still says that it is too much for this Pi.

// modelFile is where Linux tells which board it runs on. A PC does not have it.
var modelFile = "/proc/device-tree/model"

// machine is about this device, so what was answered is in a file of its own and
// not in a backup: that can be put back on another device.
type machine struct {
	file  string
	model string   // such as "Raspberry Pi 3 Model B Plus", or "" on anything else
	heavy []string // what is too much: "cast", or the name of a part

	mu    sync.Mutex
	asked bool
}

type machineAnswer struct {
	Model string `json:"model"` // the memory card may move to another Pi
}

func loadMachine(file string) *machine {
	m := &machine{file: file, heavy: []string{}, asked: true} // a PC has nothing to ask
	b, err := os.ReadFile(modelFile)
	if err != nil {
		return m
	}
	m.model, m.heavy = piModel(string(b))
	var answer machineAnswer
	if b, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(b, &answer); err != nil {
			log.Printf("machine.json: %v", err)
		}
	}
	m.asked = len(m.heavy) == 0 || answer.Model == m.model
	return m
}

// piModel reads what a Raspberry Pi says about itself. A model that is not known
// here is newer, so nothing is too much for it.
func piModel(text string) (model string, heavy []string) {
	model, _, _ = strings.Cut(strings.TrimRight(text, "\x00\n"), " Rev ")
	kind, isPi := strings.CutPrefix(model, "Raspberry Pi")
	if !isPi || len(model) > 100 {
		return "", []string{}
	}
	kind = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(kind), "Compute Module"))
	switch first, _, _ := strings.Cut(strings.TrimPrefix(kind, "Zero 2"), " "); {
	case first == "2", first == "3", first == "3+", strings.HasPrefix(kind, "Zero 2"):
		return model, []string{"cast"}
	case first == "", first == "Model", first == "Zero": // one slow core and 512 MB at most
		return model, []string{"cast", "album"}
	}
	return model, []string{}
}

func (a *App) machineNow() map[string]any {
	a.machine.mu.Lock()
	defer a.machine.mu.Unlock()
	return map[string]any{"model": a.machine.model, "heavy": a.machine.heavy, "ask": !a.machine.asked}
}

// answerMachine turns off what is too much for this Pi, or leaves it as it is.
func (a *App) answerMachine(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Off bool `json:"off"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	m := a.machine
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.asked {
		return a.done(w)
	}
	if in.Off {
		o, err := a.store.org()
		if err != nil {
			return err
		}
		off := slices.Clone(o.Off)
		for _, name := range m.heavy {
			if parts[name] != nil && !o.off(name) {
				off = append(off, name)
			}
		}
		if err := a.store.setPartsOff(off); err != nil {
			return err
		}
		if slices.Contains(m.heavy, "cast") {
			if err := a.cast.turnOff(); err != nil {
				return err
			}
		}
	}
	b, err := json.Marshal(machineAnswer{Model: m.model})
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.file, b, 0o600); err != nil {
		return err
	}
	m.asked = true
	return a.done(w)
}

func (a *App) machineFile() string { return filepath.Join(a.store.dir, "machine.json") }
