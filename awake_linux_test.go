package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

// desktop imitates the part of a desktop that decides about sleep.
type desktop struct{ asked chan string }

func (d desktop) Inhibit(app, reason string) (uint32, *dbus.Error) {
	d.asked <- app
	return 1, nil
}

type gnome struct{ asked chan uint32 }

func (g gnome) Inhibit(app string, window uint32, reason string, flags uint32) (uint32, *dbus.Error) {
	g.asked <- flags
	return 1, nil
}

// TestStayAwakeDesktop runs on a bus of its own, so it never touches the real
// desktop.
func TestStayAwakeDesktop(t *testing.T) {
	if os.Getenv("LANHALLA_TEST_BUS") == "" {
		run, err := exec.LookPath("dbus-run-session")
		if err != nil {
			t.Skip("needs dbus-run-session")
		}
		cmd := exec.Command(run, "--", os.Args[0], "-test.run=^TestStayAwakeDesktop$", "-test.v")
		cmd.Env = append(os.Environ(), "LANHALLA_TEST_BUS=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS") {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	if stayAwakeDesktop(t.Context()) == nil {
		t.Fatal("there is no desktop yet, so this has to fail")
	}
	bus, err := dbus.Connect(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if err != nil {
		t.Fatal(err)
	}
	own := func(name, path, face string, v any) {
		if err := bus.Export(v, dbus.ObjectPath(path), face); err != nil {
			t.Fatal(err)
		}
		if r, err := bus.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
			t.Fatal(name, r, err)
		}
	}
	kde := desktop{make(chan string, 1)} // Xfce has the same
	own("org.freedesktop.PowerManagement", "/org/freedesktop/PowerManagement/Inhibit", "org.freedesktop.PowerManagement.Inhibit", kde)
	if err := stayAwakeDesktop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if app := <-kde.asked; app != "Lanhalla" {
		t.Fatal(app)
	}
	g := gnome{make(chan uint32, 1)}
	own("org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager", g)
	if err := stayAwakeDesktop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if flags := <-g.asked; flags != 4 {
		t.Fatalf("flags %d: only sleep may be stopped, not the screen", flags)
	}
}
