// Package server is the Lanhalla web server: storage, rights and the API.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"lanhalla/web"
)

// App is the web application.
type App struct {
	store       *Store
	port        int
	version     string
	hub         *hub
	moments     *moments
	lights      *lights
	cast        *cast
	machine     *machine
	backups     *backups
	stop        context.CancelFunc
	quit        chan struct{}
	quitOnce    sync.Once
	again       atomic.Bool // start again after stopping; see reset.go
	codeTries   *limiter
	adminTries  *limiter
	profiles    *limiter
	chatPosts   *limiter
	chatFiles   *limiter
	albumPosts  *limiter
	toolPosts   *limiter
	signupPosts *limiter
	signupLooks *limiter
	costs       sync.Mutex
	static      fs.FS
	crossOrigin *http.CrossOriginProtection
	background  sync.WaitGroup // what Shutdown waits for
	outside     outside
	sso         *sso
	discord     *discord
	ssoTries    *limiter
	push        *pusher
	texts       map[string][]string
	textsOnce   sync.Once
	maps        *maps
	// How many can upload to the album, or download all of it, at the same time.
	albumUploads, albumZips chan struct{}
}

// New makes the application on top of an open store.
func New(store *Store, port int, version string) *App {
	static, err := fs.Sub(web.Files, "static")
	if err != nil {
		panic(err)
	}
	if err := store.tidyAlbum(0); err != nil {
		log.Printf("album: %v", err)
	}
	b, err := newBackups(store)
	if err != nil {
		log.Printf("backups: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	go b.run(ctx)
	a := &App{
		store: store, port: port, version: version, hub: newHub(), backups: b, stop: stop, quit: make(chan struct{}),
		codeTries:    newLimiter(10, 10*time.Minute),
		sso:          loadSSO(filepath.Join(store.dir, "sso.json")),
		discord:      loadDiscord(filepath.Join(store.dir, "discord.json"), static),
		ssoTries:     newLimiter(20, 10*time.Minute),
		adminTries:   newLimiter(10, 10*time.Minute),
		profiles:     newLimiter(20, time.Minute),
		chatPosts:    newLimiter(40, 30*time.Second),
		chatFiles:    newLimiter(20, time.Minute),
		albumPosts:   newLimiter(200, 10*time.Minute),
		toolPosts:    newLimiter(90, time.Minute),
		signupPosts:  newLimiter(10, time.Hour),
		signupLooks:  newLimiter(200, 10*time.Minute),
		static:       static,
		crossOrigin:  http.NewCrossOriginProtection(),
		albumUploads: make(chan struct{}, 8), albumZips: make(chan struct{}, 3),
	}
	a.outside.quick.exe, a.outside.quick.ready = quickExe(), a.quickReady
	a.maps = loadMaps(a.mapFile(), version)
	a.machine = loadMachine(a.machineFile())
	if err := a.watchAllFood(); err != nil {
		log.Printf("open food orders: %v", err)
	}
	if err := a.watchAllStatuses(); err != nil {
		log.Printf("statuses: %v", err)
	}
	a.push = newPusher(ctx, a.pushFile())
	go a.watchMatches(ctx)
	go a.watchSignups(ctx)

	a.lights = loadLights(a.lightsFile(), a.hub.changed)
	a.moments = &moments{store: store}
	a.moments.on(a.lights.moment)
	a.moments.on(a.postMoment)
	a.moments.pause()() // what happened before now is old news
	a.background.Go(func() { a.moments.run(ctx, a.hub.server) })
	a.background.Go(func() { a.lights.run(ctx) })
	a.background.Go(func() { a.runDiscord(ctx) })
	a.cast = loadCast(a.castFile(), port+10, a.hub.changed)
	go a.runCast(ctx)
	return a
}

// Shutdown ends the live connections, so that the server can stop.
func (a *App) Shutdown() {
	a.stop()
	a.hub.close()
	a.outside.mu.Lock()
	a.outside.closed = true // no new tunnel from here on
	a.outside.mu.Unlock()
	a.stopQuick()
	done := make(chan struct{})
	go func() { a.background.Wait(); close(done) }()
	select { // puts the lamps back when a light show is on
	case <-done:
	case <-time.After(6 * time.Second):
	}
	select { // stops MediaMTX when the game view is on
	case <-a.cast.done:
	case <-time.After(5 * time.Second):
	}
	a.outside.mu.Lock()
	defer a.outside.mu.Unlock()
	a.closeDoor()
}

// apiError is an error the page may show. The code is translated in the browser.
type apiError struct {
	status int
	code   string
}

func (e apiError) Error() string { return e.code }

func fail(status int, code string) error { return apiError{status, code} }

func bad(code string) error { return fail(http.StatusBadRequest, code) }

var errNotFound = fail(http.StatusNotFound, "not_found")

type handler func(http.ResponseWriter, *http.Request) error

func (a *App) wrap(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		err := h(w, r)
		if err == nil {
			return
		}
		var e apiError
		if !errors.As(err, &e) {
			// Details stay in the server window, never in the answer.
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			e = apiError{http.StatusInternalServerError, "server"}
		}
		writeJSON(w, e.status, map[string]string{"error": e.code})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return decodeJSON(r, json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)), v)
}

func decodeJSON(r *http.Request, d *json.Decoder, v any) error {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		return fail(http.StatusUnsupportedMediaType, "bad_request")
	}
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return bad("bad_request")
	}
	if _, err := d.Token(); err != io.EOF {
		return bad("bad_request")
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, errNotFound
	}
	return id, nil
}

// cleanText trims typed text and refuses control characters and invisible
// direction marks, which can make one name look like another.
func cleanText(s string, maxLen int, required bool) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" && required {
		return "", bad("empty")
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxLen {
		return "", bad("too_long")
	}
	for _, c := range s {
		// U+200D joins the parts of some emoji and is harmless.
		if unicode.IsControl(c) || (unicode.Is(unicode.Cf, c) && c != '\u200d') {
			return "", bad("bad_text")
		}
	}
	return s, nil
}

var (
	colorRE = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	langs   = map[string]bool{"nl": true, "en": true, "fr": true, "de": true, "es": true}
	plates  = map[string]bool{"none": true, "light": true, "dark": true}
)

// Handler returns the complete web application.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()

	// Open to everyone on the local network.
	mux.HandleFunc("GET /api/public", a.wrap(a.public))
	mux.HandleFunc("GET /api/logo", a.wrap(a.logo))
	mux.HandleFunc("GET /api/events", a.wrap(a.events))
	mux.HandleFunc("GET /api/events/next", a.wrap(a.nextEvent))
	mux.HandleFunc("POST /api/login", a.wrap(a.login))
	mux.HandleFunc("POST /api/logout", a.wrap(a.logout))
	// Needs the secret link of the big screen.
	mux.HandleFunc("GET /api/screen", a.wrap(a.screen))

	// Needs a logged-in player.
	mux.HandleFunc("GET /api/me", a.player(a.me))
	mux.HandleFunc("DELETE /api/me", a.player(a.deleteMe))
	mux.HandleFunc("PUT /api/me/clan", a.player(a.saveClan))
	mux.HandleFunc("PUT /api/me/status", a.player(a.saveStatus))
	mux.HandleFunc("PUT /api/me/photo", a.player(a.savePhoto))
	mux.HandleFunc("DELETE /api/me/photo", a.player(a.deletePhoto))
	mux.HandleFunc("GET /api/players/{id}/photo", a.player(a.playerPhoto))
	mux.HandleFunc("POST /api/matches/{id}/start", a.player(a.playerStart))
	mux.HandleFunc("POST /api/matches/{id}/report", a.player(a.playerReport))
	mux.HandleFunc("POST /api/matches/{id}/withdraw", a.player(a.playerWithdraw))
	mux.HandleFunc("POST /api/matches/{id}/confirm", a.player(a.playerConfirm))
	mux.HandleFunc("POST /api/matches/{id}/dispute", a.player(a.playerDispute))
	a.chatRoutes(mux)
	a.albumRoutes(mux)
	a.drawRoutes(mux)
	a.foodRoutes(mux)
	a.costRoutes(mux)
	a.hallRoutes(mux)
	a.gameServerRoutes(mux)
	a.musicRoutes(mux)
	a.trialRoutes(mux)
	a.bingoRoutes(mux)
	a.eggRoutes(mux)
	a.awardRoutes(mux)
	a.shameRoutes(mux)
	a.nextGameRoutes(mux)
	a.guessRoutes(mux)
	a.recapRoutes(mux)
	a.pushRoutes(mux)
	a.lightRoutes(mux)
	a.signupRoutes(mux)
	a.castRoutes(mux)
	a.quizRoutes(mux)

	// The management page: on the server PC, or through the https address.
	mux.HandleFunc("GET /api/admin/status", a.protected(a.adminStatus))
	mux.HandleFunc("POST /api/admin/code", a.protected(a.coAdminLogin))
	mux.HandleFunc("DELETE /api/admin/me/sso/{provider}", a.protected(a.adminUnlink))
	// Logging in with Google or Discord, only through the https address.
	mux.HandleFunc("POST /api/sso/{provider}/start", a.wrap(a.ssoStart))
	mux.HandleFunc("GET /api/sso/{provider}/callback", a.wrap(a.ssoCallback))
	mux.HandleFunc("DELETE /api/me/sso/{provider}", a.player(a.playerUnlink))
	mux.HandleFunc("POST /api/admin/logout", a.protected(a.adminLogout))
	// Only on the server PC itself.
	mux.HandleFunc("POST /api/admin/password", a.local(a.adminFirstPassword))
	mux.HandleFunc("POST /api/admin/login", a.local(a.adminLogin))
	// Only the main organiser: on the server PC, with the password.
	mux.HandleFunc("DELETE /api/admin/party", a.owner(a.deleteParty))
	mux.HandleFunc("DELETE /api/admin/everything", a.owner(a.startOver))
	mux.HandleFunc("POST /api/admin/editions", a.owner(a.newEdition))
	mux.HandleFunc("DELETE /api/admin/editions/{id}", a.owner(a.deleteEdition))
	mux.HandleFunc("PUT /api/admin/players/{id}/takes-part", a.admin(a.takePart))
	mux.HandleFunc("POST /api/admin/quit", a.owner(a.quitNow))
	mux.HandleFunc("POST /api/admin/players/{id}/code", a.owner(a.renewCode))
	mux.HandleFunc("DELETE /api/admin/players/{id}", a.owner(a.removePlayer))
	mux.HandleFunc("POST /api/admin/admins", a.owner(a.addAdmin))
	mux.HandleFunc("POST /api/admin/admins/{id}/code", a.owner(a.renewAdminCode))
	mux.HandleFunc("DELETE /api/admin/admins/{id}", a.owner(a.removeAdmin))
	mux.HandleFunc("PUT /api/admin/outside", a.owner(a.saveOutside))
	mux.HandleFunc("PUT /api/admin/outside/quick", a.owner(a.saveQuick))
	mux.HandleFunc("PUT /api/admin/sso/{provider}", a.owner(a.saveSSO))
	mux.HandleFunc("DELETE /api/admin/sso/{provider}", a.owner(a.deleteSSO))
	mux.HandleFunc("POST /api/admin/sso/{provider}/test", a.owner(a.testSSO))
	mux.HandleFunc("PUT /api/admin/discord", a.owner(a.saveDiscord))
	mux.HandleFunc("DELETE /api/admin/discord", a.owner(a.deleteDiscord))
	mux.HandleFunc("POST /api/admin/discord/test", a.owner(a.testDiscord))
	mux.HandleFunc("POST /api/admin/outside/test", a.owner(a.testOutside))
	// Every admin.
	mux.HandleFunc("GET /api/admin/state", a.admin(a.adminState))
	mux.HandleFunc("PUT /api/admin/org", a.admin(a.saveOrg))
	mux.HandleFunc("PUT /api/admin/logo", a.admin(a.saveLogo))
	mux.HandleFunc("DELETE /api/admin/logo", a.admin(a.deleteLogo))
	mux.HandleFunc("PUT /api/admin/parts", a.admin(a.saveParts))
	mux.HandleFunc("POST /api/admin/machine", a.owner(a.answerMachine))
	mux.HandleFunc("PUT /api/admin/edition", a.admin(a.saveEdition))
	mux.HandleFunc("POST /api/admin/map/search", a.admin(a.mapSearch))
	mux.HandleFunc("POST /api/admin/map/name", a.admin(a.mapName))
	mux.HandleFunc("GET /api/admin/map/{z}/{x}/{y}", a.admin(a.mapTile))
	mux.HandleFunc("GET /api/admin/backups", a.owner(a.backupList))
	mux.HandleFunc("POST /api/admin/backups", a.owner(a.backupMake))
	mux.HandleFunc("GET /api/admin/backups/{name}", a.owner(a.backupDownload))
	mux.HandleFunc("POST /api/admin/backups/{name}/restore", a.owner(a.backupRestore))
	mux.HandleFunc("PUT /api/admin/backup-folder", a.owner(a.backupFolder))
	mux.HandleFunc("PUT /api/admin/backup-upload", a.owner(a.backupUpload))
	mux.HandleFunc("POST /api/admin/backup-upload/restore", a.owner(a.backupRestoreUpload))
	mux.HandleFunc("POST /api/admin/games", a.admin(a.addGame))
	mux.HandleFunc("PUT /api/admin/games/{id}", a.admin(a.saveGame))
	mux.HandleFunc("DELETE /api/admin/games/{id}", a.admin(a.deleteGame))
	mux.HandleFunc("POST /api/admin/setup-done", a.admin(a.setupDone))
	mux.HandleFunc("PUT /api/admin/announcement", a.admin(a.saveAnnouncement))
	mux.HandleFunc("POST /api/admin/screen-link", a.admin(a.renewScreenLink))
	mux.HandleFunc("POST /api/admin/streams", a.admin(a.addStream))
	mux.HandleFunc("PUT /api/admin/streams/{id}", a.admin(a.changeStream))
	mux.HandleFunc("PUT /api/admin/streams/{id}/on-screen", a.admin(a.streamOnScreen))
	mux.HandleFunc("DELETE /api/admin/streams/{id}", a.admin(a.deleteStream))
	mux.HandleFunc("POST /api/admin/qr", a.admin(a.qr))
	mux.HandleFunc("POST /api/admin/players", a.admin(a.addPlayer))
	mux.HandleFunc("GET /api/admin/players/{id}/photo", a.admin(a.adminPhoto))
	mux.HandleFunc("DELETE /api/admin/players/{id}/profile", a.admin(a.clearProfile))
	mux.HandleFunc("POST /api/admin/matches", a.admin(a.addMatch))
	mux.HandleFunc("DELETE /api/admin/matches/{id}", a.admin(a.deleteMatch))
	mux.HandleFunc("POST /api/admin/matches/{id}/start", a.admin(a.adminStart))
	mux.HandleFunc("PUT /api/admin/matches/{id}/score", a.admin(a.adminScore))
	mux.HandleFunc("POST /api/admin/matches/{id}/confirm", a.admin(a.adminConfirm))
	mux.HandleFunc("PUT /api/admin/matches/{id}/on-stream", a.admin(a.adminOnStream))
	mux.HandleFunc("POST /api/admin/matches/{id}/reopen", a.admin(a.adminReopen))
	mux.HandleFunc("POST /api/admin/tournaments", a.admin(a.addTournament))
	mux.HandleFunc("DELETE /api/admin/tournaments/{id}", a.admin(a.deleteTournament))
	mux.HandleFunc("POST /api/admin/tournaments/{id}/draw", a.admin(a.redraw))
	mux.HandleFunc("POST /api/admin/tournaments/{id}/teams/{team}/withdraw", a.admin(a.withdrawTeam))

	mux.HandleFunc("/api/", a.wrap(func(http.ResponseWriter, *http.Request) error { return errNotFound }))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if isOutside(r) { // browsers allow voice messages only over https
			w.Header().Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=()")
		}
		a.serveFile(w, r, "index.html", http.StatusOK)
	})
	a.pushPages(mux)
	mux.HandleFunc("GET /beheer", func(w http.ResponseWriter, r *http.Request) {
		if !fromThisPC(r) && !isOutside(r) {
			a.serveFile(w, r, "not-here.html", http.StatusForbidden)
			return
		}
		a.serveFile(w, r, "beheer.html", http.StatusOK)
	})
	mux.HandleFunc("GET /scherm", a.page("scherm.html"))
	for _, view := range []string{"ladder", "match", "straks", "spel"} {
		mux.HandleFunc("GET /obs/"+view, a.page("obs.html"))
	}
	mux.HandleFunc("GET /static/{file...}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if path.Ext(name) == ".html" {
			http.NotFound(w, r)
			return
		}
		a.serveFile(w, r, name, http.StatusOK)
	})

	return a.guard(a.crossOrigin.Handler(a.partGate(mux)))
}

func (a *App) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { a.serveFile(w, r, name, http.StatusOK) }
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".json": "application/json", ".woff2": "font/woff2", ".svg": "image/svg+xml", ".txt": "text/plain; charset=utf-8",
	".png": "image/png", ".webmanifest": "application/manifest+json",
}

func (a *App) serveFile(w http.ResponseWriter, r *http.Request, name string, status int) {
	ct, known := contentTypes[path.Ext(name)]
	data, err := fs.ReadFile(a.static, name)
	if err != nil || !known {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	if path.Ext(name) == ".woff2" {
		w.Header().Set("Cache-Control", "max-age=604800")
	}
	w.WriteHeader(status)
	w.Write(data)
}

// guard applies to every request, before anything else.
func (a *App) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-App", "Lanhalla")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; "+
			"img-src 'self' blob:; media-src 'self' blob:; connect-src 'self'; manifest-src 'self'; frame-src https://www.youtube-nocookie.com https://player.twitch.tv; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		if isOutside(r) {
			if a.guardOutside(w, r) {
				next.ServeHTTP(w, r)
			}
			return
		}
		if fromTunnel(r) || !isLocalNetwork(remoteIP(r)) || !allowedHost(r) {
			http.Error(w, "Lanhalla: only on the local network", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// local only lets the server PC itself through.
func (a *App) local(h handler) http.HandlerFunc {
	return a.wrap(func(w http.ResponseWriter, r *http.Request) error {
		if !fromThisPC(r) {
			return fail(http.StatusForbidden, "only_this_pc")
		}
		return h(w, r)
	})
}

// protected lets a request through that nobody on the way can read: from the
// server PC itself, or through the https address.
func (a *App) protected(h handler) http.HandlerFunc {
	return a.wrap(func(w http.ResponseWriter, r *http.Request) error {
		if !fromThisPC(r) && !isOutside(r) {
			return fail(http.StatusForbidden, "only_this_pc")
		}
		return h(w, r)
	})
}

// owner is for the main organiser: the server PC and the password.
func (a *App) owner(h handler) http.HandlerFunc {
	return a.protected(func(w http.ResponseWriter, r *http.Request) error {
		ok, err := a.isOwner(r)
		if err != nil {
			return err
		}
		if ok {
			return h(w, r)
		}
		co, err := a.store.coAdmin(r)
		if err != nil {
			return err
		}
		if co != nil {
			return fail(http.StatusForbidden, "only_owner")
		}
		return fail(http.StatusUnauthorized, "login")
	})
}

// admin is for the main organiser and for admins with their own code.
func (a *App) admin(h handler) http.HandlerFunc {
	return a.protected(func(w http.ResponseWriter, r *http.Request) error {
		ok, err := a.isOwner(r)
		if err != nil {
			return err
		}
		if !ok {
			co, err := a.store.coAdmin(r)
			if err != nil {
				return err
			}
			if co == nil {
				return fail(http.StatusUnauthorized, "login")
			}
		}
		return h(w, r)
	})
}

func (a *App) player(h func(http.ResponseWriter, *http.Request, *player) error) http.HandlerFunc {
	return a.wrap(func(w http.ResponseWriter, r *http.Request) error {
		p, err := a.store.sessionPlayer(r)
		if err != nil {
			return err
		}
		if p == nil {
			return fail(http.StatusUnauthorized, "login")
		}
		return h(w, r, p)
	})
}

// done tells all open pages to refresh and answers the request.
func (a *App) done(w http.ResponseWriter) error {
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
