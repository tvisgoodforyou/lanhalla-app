// Lanhalla is a small server that runs a LAN party from one PC.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lanhalla/internal/server"
	"lanhalla/internal/winstore"
)

var version = "dev"

func main() {
	if err := run(); errors.Is(err, errStayClosed) {
		os.Exit(1)
	} else if err != nil {
		fmt.Fprintln(os.Stderr, "\nLanhalla: "+err.Error())
		if runtime.GOOS == "windows" {
			// Keep the window open so that a double-click still shows the error.
			fmt.Fprintln(os.Stderr, "Druk op Enter om te sluiten. / Press Enter to close.")
			fmt.Scanln()
		}
		os.Exit(1)
	}
}

func run() error {
	dataDir := flag.String("data", defaultDataDir(), "folder for the database")
	port := flag.Int("port", server.DefaultPort, "network port")
	noBrowser := flag.Bool("no-browser", false, "do not open the browser")
	resetPassword := flag.Bool("reset-password", false, "forget the organiser password, so a new one can be chosen on this PC")
	second := flag.Bool("second", false, "start although another Lanhalla runs on this network")
	showVersion := flag.Bool("version", false, "show the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}

	adminURL := fmt.Sprintf("http://localhost:%d/beheer", *port)
	ln, err := net.Listen("tcp4", ":"+strconv.Itoa(*port))
	if err != nil {
		if alreadyRunning(*port) {
			if *resetPassword {
				return errors.New("sluit eerst het andere venster van Lanhalla / close the other Lanhalla window first")
			}
			fmt.Println("Lanhalla draait al. / Lanhalla is already running: " + adminURL)
			if !*noBrowser {
				openBrowser(adminURL)
			}
			return nil
		}
		return fmt.Errorf("poort %d is bezet / port %d is in use: %w", *port, *port, err)
	}
	defer func() {
		if ln != nil {
			ln.Close()
		}
	}()

	// Before anything happens with the data.
	if !*second {
		if other := server.FindNeighbour(context.Background(), *port); other != "" {
			if err := askSecond(other, os.Stdin, os.Stdout); err != nil {
				return err
			}
		}
	}

	if winstore.Dir() != "" && *dataDir == defaultDataDir() {
		old := zipDataDir()
		copied, err := winstore.ImportOld(old, *dataDir)
		if err != nil {
			return fmt.Errorf("de gegevens van de vorige versie kopiëren lukt niet / copying the data of the earlier version failed: %w", err)
		}
		if copied {
			fmt.Println("Je gegevens zijn overgenomen. De oude map blijft staan. / Your data was copied. The old folder stays:", old)
		}
	}
	if err := stayAwake(); err != nil {
		fmt.Println("Zet zelf de slaapstand van deze pc uit, anders valt Lanhalla weg. / Turn off sleep on this PC yourself, or Lanhalla drops out:", err)
	}
	for {
		again, err := serve(ln, *dataDir, *port, *resetPassword, !*noBrowser)
		if err != nil || !again {
			return err
		}
		// The organiser starts all over. The open page finds the new server by itself.
		*resetPassword, *noBrowser = false, true
		if ln, err = net.Listen("tcp4", ":"+strconv.Itoa(*port)); err != nil {
			return fmt.Errorf("opnieuw starten lukt niet, open Lanhalla zelf opnieuw / starting again failed, open Lanhalla again yourself: %w", err)
		}
	}
}

// serve runs Lanhalla until someone stops it, or until everything has to be
// erased. Then it reports true, and the next run starts with nothing.
func serve(ln net.Listener, dataDir string, port int, resetPassword, browser bool) (again bool, err error) {
	if err := server.FinishReset(dataDir); err != nil {
		return false, fmt.Errorf("niet alles kon gewist worden, open Lanhalla opnieuw om verder te gaan / not everything could be erased, open Lanhalla again to go on: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return false, err
	}
	store, err := server.OpenStore(filepath.Join(dataDir, "lanhalla.db"))
	if err != nil {
		return false, err
	}
	defer store.Close()
	if resetPassword {
		if err := store.ResetAdminPassword(); err != nil {
			return false, err
		}
		fmt.Println("Kies een nieuw wachtwoord in de browser. / Choose a new password in the browser.")
	}

	adminURL := fmt.Sprintf("http://localhost:%d/beheer", port)
	app := server.New(store, port, version)
	srv := server.NewHTTPServer(app.Handler())
	if err := app.OpenOutside(); err != nil {
		// The party itself goes on; the management page shows that this is off.
		fmt.Println("Van thuis uit meedoen lukt nu niet. / Joining from home does not work now:", err)
	}

	fmt.Println("Lanhalla", version)
	fmt.Println()
	fmt.Println("  Beheer op deze pc / Manage on this PC:  " + adminURL)
	for _, a := range server.LANAddresses() {
		fmt.Printf("  Spelers / Players:                      http://%s:%d\n", a, port)
	}
	fmt.Println()
	fmt.Println("  Laat dit venster open tijdens de lanparty. De browser mag dicht. Stoppen: sluit dit venster.")
	fmt.Println("  Keep this window open during the LAN party. You may close the browser. Stop: close this window.")

	stops := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup ignores it, to go on without the terminal
		stops = append(stops, syscall.SIGHUP) // the terminal was closed
	}
	ctx, stop := signal.NotifyContext(context.Background(), stops...)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	if browser {
		openBrowser(adminURL)
	}
	select {
	case err := <-done:
		return false, err
	case <-ctx.Done():
	case <-app.Quit():
	}
	app.Shutdown()
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if srv.Shutdown(sctx) != nil {
		srv.Close() // someone is still sending or fetching a large file
	}
	return app.Again(), nil
}

// errStayClosed ends the program after the organiser read why.
var errStayClosed = errors.New("another Lanhalla runs on this network")

// askSecond tells that another Lanhalla runs on the network. It gives no error
// only when someone types that this one has to start anyway: another device could
// pretend to be Lanhalla, and that must not be able to stop a LAN party.
func askSecond(other string, in io.Reader, out io.Writer) error {
	fmt.Fprintf(out, `
Er draait al een Lanhalla op dit netwerk. / Another Lanhalla is running on this network:

  http://%s

Deze start daarom niet, en er is niets gewijzigd. Sluit eerst de andere af.
  Druk op Enter om te sluiten. Toch een tweede starten? Typ TOCH en druk op Enter.
So this one does not start, and nothing was changed. Stop the other one first.
  Press Enter to close. Start a second one anyway? Type ANYWAY and press Enter.
> `, other)
	line, err := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "toch", "anyway":
		return nil
	}
	if err != nil { // nobody can type here
		fmt.Fprintln(out, "\nToch starten / start anyway: -second")
	}
	return errStayClosed
}

func alreadyRunning(port int) bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/public", port))
	if err != nil {
		return false
	}
	defer r.Body.Close()
	return strings.HasPrefix(r.Header.Get("X-App"), "Lanhalla")
}

func defaultDataDir() string {
	if d := winstore.Dir(); d != "" {
		return filepath.Join(d, "Lanhalla")
	}
	return zipDataDir()
}

func zipDataDir() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Lanhalla")
		}
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "data"
	}
	return filepath.Join(d, "Lanhalla")
}

func openBrowser(url string) {
	if err := startBrowser(url); err != nil {
		log.Println("Open zelf / open this yourself:", url)
	}
}
