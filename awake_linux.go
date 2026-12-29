package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

// stayAwake asks Linux not to go to sleep by itself. The screen can go off and
// the PC can lock. Every desktop listens to a request of its own, so Lanhalla
// makes them all. One that works is enough. They end when Lanhalla ends, also
// after a crash, because then its connections close.
func stayAwake() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	system := stayAwakeSystem(ctx)
	desktop := stayAwakeDesktop(ctx)
	if system != nil && desktop != nil {
		return errors.Join(system, desktop)
	}
	return nil
}

// stayAwakeSystem asks systemd, which also works without a desktop. Only "idle"
// is blocked: whoever chooses Sleep in the menu still gets it.
func stayAwakeSystem(ctx context.Context) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	var lock dbus.UnixFD
	if err := conn.Object("org.freedesktop.login1", "/org/freedesktop/login1").CallWithContext(ctx,
		"org.freedesktop.login1.Manager.Inhibit", 0, "idle", "Lanhalla", "LAN party", "block").Store(&lock); err != nil {
		conn.Close()
		return fmt.Errorf("systemd: %w", err)
	}
	return nil // the lock stays open for as long as Lanhalla runs
}

// stayAwakeDesktop asks the desktop, because GNOME, KDE and Xfce decide about
// sleep themselves.
func stayAwakeDesktop(ctx context.Context) error {
	// Never let the library start a bus of its own when there is no desktop.
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" {
		return errors.New("no desktop")
	}
	conn, err := dbus.Connect(address)
	if err != nil {
		return err
	}
	var cookie uint32
	const suspend = uint32(4) // not 8, which also keeps the screen on
	gnome := conn.Object("org.gnome.SessionManager", "/org/gnome/SessionManager").CallWithContext(ctx,
		"org.gnome.SessionManager.Inhibit", dbus.FlagNoAutoStart, "Lanhalla", uint32(0), "LAN party", suspend).Store(&cookie)
	others := conn.Object("org.freedesktop.PowerManagement", "/org/freedesktop/PowerManagement/Inhibit").CallWithContext(ctx,
		"org.freedesktop.PowerManagement.Inhibit.Inhibit", dbus.FlagNoAutoStart, "Lanhalla", "LAN party").Store(&cookie)
	if gnome != nil && others != nil {
		conn.Close()
		return errors.Join(gnome, others)
	}
	return nil // the connection stays open for as long as Lanhalla runs
}
