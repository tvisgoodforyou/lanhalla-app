package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Posting results and announcements in a Discord channel, through a webhook
// that each organisation makes itself. Off until the main organiser sets it up.
//
// Whoever has the link of a webhook can post in that channel, so it is a
// secret: it is in a file of its own and never in the database, a backup, the
// log or an answer. Only names, results and announcements are sent.

// Only the number and the key are kept, so a link can never lead anywhere else.
var webhookRE = regexp.MustCompile(`^https://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/(?:v[0-9]{1,2}/)?webhooks/([0-9]{15,25})/([0-9A-Za-z_-]{20,200})/?$`)

var (
	discordAPI   = "https://discord.com/api/v10/webhooks/"
	discordWaits = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}
)

const (
	discordQueue   = 100
	discordMaxText = 1900 // Discord takes 2000
	discordMaxWait = 5 * time.Minute
	discordNames   = 10 // of one team in a message
)

type discordSettings struct {
	ID            string `json:"id"`
	Key           string `json:"key"`
	Results       bool   `json:"results"`
	Champions     bool   `json:"champions"`
	Announcements bool   `json:"announcements"`
}

type discord struct {
	mu       sync.Mutex
	settings discordSettings
	problem  string //  the code of what went wrong last, for the organiser
	queue    chan string
	tries    *limiter
	texts    map[string][]string
	http     *http.Client
}

// errDiscord is what went wrong, as a code for the page. It never holds the link.
type errDiscord struct {
	code  string
	retry bool
	wait  time.Duration
}

func (e errDiscord) Error() string { return e.code }

func loadDiscord(file string, static fs.FS) *discord {
	d := &discord{queue: make(chan string, discordQueue), tries: newLimiter(10, 10*time.Minute), http: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	texts, err := fs.ReadFile(static, "i18n.json")
	if err == nil {
		err = json.Unmarshal(texts, &d.texts)
	}
	if err != nil {
		panic(err) // built into the program
	}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &d.settings)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("discord.json: %v", err)
	}
	if d.settings.ID != "" && !webhookRE.MatchString("https://discord.com/api/webhooks/"+d.settings.ID+"/"+d.settings.Key) {
		d.settings = discordSettings{}
	}
	return d
}

func (d *discord) now() discordSettings {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.settings
}

func (d *discord) setProblem(code string) (changed bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	changed = d.problem != code
	d.problem = code
	return
}

// ---------- settings, for the main organiser ----------

func (a *App) discordFile() string { return filepath.Join(a.store.dir, "discord.json") }

// discordState is what the main organiser sees: never the link itself.
func (a *App) discordState() map[string]any {
	d := a.discord
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.settings
	return map[string]any{"on": s.ID != "", "results": s.Results, "champions": s.Champions, "announcements": s.Announcements, "problem": d.problem}
}

func (a *App) saveDiscord(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL           string `json:"url"` // empty keeps the link that is there
		Results       bool   `json:"results"`
		Champions     bool   `json:"champions"`
		Announcements bool   `json:"announcements"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	link := webhookRE.FindStringSubmatch(strings.TrimSpace(in.URL))
	if in.URL != "" && link == nil {
		return bad("discord_link")
	}
	return a.changeDiscord(w, func(s *discordSettings) error {
		if link != nil {
			s.ID, s.Key = link[1], link[2]
		}
		if s.ID == "" {
			return bad("discord_link")
		}
		s.Results, s.Champions, s.Announcements = in.Results, in.Champions, in.Announcements
		return nil
	})
}

func (a *App) deleteDiscord(w http.ResponseWriter, _ *http.Request) error {
	return a.changeDiscord(w, func(s *discordSettings) error {
		*s = discordSettings{}
		return nil
	})
}

func (a *App) changeDiscord(w http.ResponseWriter, change func(*discordSettings) error) error {
	// What happened before this change goes by the old settings.
	if err := a.moments.check(); err != nil {
		return err
	}
	d := a.discord
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.settings
	if err := change(&next); err != nil {
		return err
	}
	if next.ID == "" {
		if err := os.Remove(a.discordFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := os.WriteFile(a.discordFile(), b, 0o600); err != nil {
			return err
		}
	}
	if next.ID != d.settings.ID || next.Key != d.settings.Key {
		d.problem = ""
	}
	d.settings = next
	return a.done(w)
}

func (a *App) testDiscord(w http.ResponseWriter, r *http.Request) error {
	d := a.discord
	s := d.now()
	if s.ID == "" {
		return errNotFound
	}
	if !d.tries.take("test") {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	text := "👋 " + d.text(o.Lang, "discordHello", "x", "**"+noMarkup(o.Name)+"**")
	if err := d.post(r.Context(), s, text); err != nil {
		var e errDiscord
		if errors.As(err, &e) {
			if e.code == "discord_gone" {
				d.setProblem(e.code)
				a.hub.changed()
			}
			return fail(http.StatusBadGateway, e.code)
		}
		return err
	}
	d.setProblem("")
	return a.done(w)
}

// ---------- the messages ----------

func (d *discord) text(lang, key string, blanks ...string) string {
	row := d.texts[key]
	if row == nil {
		return key
	}
	s := row[max(0, slices.Index([]string{"nl", "en", "fr", "de", "es"}, lang))]
	for i := 0; i+1 < len(blanks); i += 2 {
		blanks[i] = "{" + blanks[i] + "}"
	}
	return strings.NewReplacer(blanks...).Replace(s)
}

var markdown = regexp.MustCompile("[\\\\*_~|`<>@#:/\\[\\]()]")

// noMarkup makes typed text harmless: no mentions, links or layout.
func noMarkup(s string) string { return markdown.ReplaceAllString(s, `\$0`) }

// side names a team the way the pages do.
func (d *discord) side(lang string, ps []player) string {
	names := make([]string, 0, len(ps))
	shared := len(ps) > 1 && ps[0].Clan != ""
	for _, p := range ps {
		shared = shared && !p.Deleted && p.Clan == ps[0].Clan
	}
	for i, p := range ps {
		if i == discordNames {
			names = append(names, "…")
			break
		}
		switch {
		case p.Deleted:
			names = append(names, d.text(lang, "deletedPlayer"))
		case p.Clan != "" && !shared:
			names = append(names, "["+p.Clan+"] "+p.Name)
		default:
			names = append(names, p.Name)
		}
	}
	all := strings.Join(names, " + ")
	if shared {
		all = "[" + ps[0].Clan + "] " + all
	}
	return noMarkup(all)
}

func (d *discord) resultText(lang string, m *match) string {
	win, lose := m.A, m.B
	if m.Winner == "b" {
		win, lose = lose, win
	}
	head := "🎮 **" + noMarkup(m.Game) + "**"
	if m.TournamentID != 0 {
		var part string
		switch {
		case m.Stage == stageGroup:
			part = d.text(lang, "tourGroup", "x", string(rune('A'+m.Group-1)))
		case m.Stage == stageThird:
			part = d.text(lang, "tourThird")
		case m.Round == 2:
			part = d.text(lang, "tourFinal")
		case m.Round == 4:
			part = d.text(lang, "tourSemi")
		case m.Round == 8:
			part = d.text(lang, "tourQuarter")
		default:
			part = d.text(lang, "tourLast", "n", strconv.Itoa(m.Round))
		}
		head += " · " + noMarkup(m.Tournament) + ", " + part
	}
	key := "winsFrom"
	if m.ScoreA+m.ScoreB > 0 {
		key = "winsScore"
	}
	return head + "\n" + d.text(lang, key, "x", "**"+d.side(lang, win)+"**", "y", d.side(lang, lose),
		"s", fmt.Sprintf("%d–%d", max(m.ScoreA, m.ScoreB), min(m.ScoreA, m.ScoreB)))
}

// postMoment queues a message for what just happened, if the organiser wants it.
func (a *App) postMoment(m moment) {
	d := a.discord
	s := d.now()
	if s.ID == "" {
		return
	}
	o, err := a.store.org()
	if err != nil {
		log.Printf("discord: %v", err)
		return
	}
	text := ""
	switch {
	case m.Kind == "result" && s.Results && !m.Match.Walkover:
		text = d.resultText(o.Lang, m.Match)
	case m.Kind == "champion" && s.Champions:
		text = "🏆 **" + noMarkup(m.Tournament) + "**\n" + d.text(o.Lang, "tourChampion", "x", "**"+d.side(o.Lang, m.Winners)+"**")
	case m.Kind == "announcement" && s.Announcements:
		text = "📢 " + noMarkup(m.Text)
	default:
		return
	}
	if m.Again {
		text = "✏️ " + d.text(o.Lang, "discordFixed") + "\n" + text
	}
	d.add(text)
}

// add never waits: the LAN party goes on when Discord does not answer.
func (d *discord) add(text string) {
	select {
	case d.queue <- text:
	default:
		log.Print("discord: too many messages are waiting, one was left out")
	}
}

// ---------- sending ----------

// runDiscord sends the messages one by one, in the order they came.
func (a *App) runDiscord(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case text := <-a.discord.queue:
			a.sendDiscord(ctx, text)
		}
	}
}

func (a *App) sendDiscord(ctx context.Context, text string) {
	d := a.discord
	for try := 0; ; try++ {
		d.mu.Lock()
		s, gone := d.settings, d.problem == "discord_gone"
		d.mu.Unlock()
		// Discord blocks who keeps using a webhook that no longer exists.
		if s.ID == "" || gone {
			return
		}
		err := d.post(ctx, s, text)
		if ctx.Err() != nil {
			return
		}
		code := ""
		var e errDiscord
		if errors.As(err, &e) {
			code = e.code
		} else if err != nil {
			code = "discord_failed"
		}
		if d.now() != s && err != nil {
			code = "" // about a link that has been replaced
		}
		if d.setProblem(code) {
			if code != "" {
				log.Printf("discord: %s", code)
			}
			a.hub.changed()
		}
		if err == nil || !e.retry || try == len(discordWaits) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(discordWaits[try], e.wait)):
		}
	}
}

func (d *discord) post(ctx context.Context, s discordSettings, text string) error {
	if utf8.RuneCountInString(text) > discordMaxText {
		text = string([]rune(text)[:discordMaxText]) + "…"
	}
	body, err := json.Marshal(map[string]any{
		"content":          text,
		"allowed_mentions": map[string]any{"parse": []string{}}, // nobody gets a ping
		"flags":            1 << 2,                              // no previews of links
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", discordAPI+s.ID+"/"+s.Key+"?wait=true", bytes.NewReader(body))
	if err != nil {
		return errDiscord{code: "discord_failed"} // the error itself holds the link
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Lanhalla")
	res, err := d.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the link
		}
		log.Printf("discord: %v", err)
		return errDiscord{code: "discord_offline", retry: true}
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch c := res.StatusCode; {
	case c == http.StatusOK || c == http.StatusNoContent:
		return nil
	case c == http.StatusUnauthorized || c == http.StatusForbidden || c == http.StatusNotFound:
		return errDiscord{code: "discord_gone"}
	case c == http.StatusTooManyRequests:
		sec, _ := strconv.ParseFloat(res.Header.Get("Retry-After"), 64)
		wait := time.Duration(min(max(sec, 1), discordMaxWait.Seconds()) * float64(time.Second))
		return errDiscord{code: "discord_busy", retry: true, wait: wait}
	case c >= 500:
		return errDiscord{code: "discord_failed", retry: true}
	}
	log.Printf("discord: status %d", res.StatusCode)
	return errDiscord{code: "discord_failed"}
}
