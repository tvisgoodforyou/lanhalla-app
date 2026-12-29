package server

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store keeps everything in one SQLite file on the organiser's PC, with big
// files in a folder next to it.
type Store struct {
	db        *sql.DB
	path, dir string
}

// Each entry upgrades the database by one version. Never change an entry that
// has been released; add a new one.
var migrations = []string{`
CREATE TABLE org (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  name TEXT NOT NULL DEFAULT '',
  lang TEXT NOT NULL DEFAULT 'nl',
  brand TEXT NOT NULL DEFAULT '#1f3fd1',
  accent TEXT NOT NULL DEFAULT '#ffd23f',
  plate TEXT NOT NULL DEFAULT 'none',
  logo BLOB,
  logo_version INTEGER NOT NULL DEFAULT 0,
  admin_hash TEXT NOT NULL DEFAULT '',
  screen_token TEXT NOT NULL DEFAULT '',
  setup_done INTEGER NOT NULL DEFAULT 0
);
INSERT INTO org (id) VALUES (1);
CREATE TABLE editions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  date_from TEXT NOT NULL,
  date_to TEXT NOT NULL,
  place TEXT NOT NULL DEFAULT '',
  announcement TEXT NOT NULL DEFAULT '',
  active INTEGER NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX one_active_edition ON editions(active) WHERE active = 1;
CREATE TABLE games (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  name TEXT NOT NULL,
  mode TEXT NOT NULL CHECK (mode IN ('solo','team'))
);
CREATE TABLE players (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  name_key TEXT UNIQUE,
  code_hash TEXT UNIQUE,
  created TEXT NOT NULL,
  deleted INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE matches (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  game_id INTEGER NOT NULL REFERENCES games(id),
  best_of INTEGER NOT NULL,
  starts_at TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','live','reported','done')),
  score_a INTEGER NOT NULL DEFAULT 0,
  score_b INTEGER NOT NULL DEFAULT 0,
  winner TEXT NOT NULL DEFAULT '' CHECK (winner IN ('','a','b')),
  reported_by TEXT NOT NULL DEFAULT '' CHECK (reported_by IN ('','a','b')),
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE match_players (
  match_id INTEGER NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  side TEXT NOT NULL CHECK (side IN ('a','b')),
  PRIMARY KEY (match_id, player_id)
);
CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('admin','player')),
  player_id INTEGER REFERENCES players(id) ON DELETE CASCADE,
  expires INTEGER NOT NULL
);
`, `
ALTER TABLE matches ADD COLUMN on_stream INTEGER NOT NULL DEFAULT 0;
CREATE TABLE streams (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  title TEXT NOT NULL,
  video_id TEXT NOT NULL,
  visibility TEXT NOT NULL CHECK (visibility IN ('link','public'))
);
`, chatTables, tournamentTables, adminTables, albumTables, drawTables + foodTables, profileColumns, ssoTables, gameHidden, partsOff, pinColumns, statusColumns, editionTables, costTables, bingoTables + achievementTables, awardTables, buddyTables, voiceType + pushTables, signupTables, streamColumns, serverTables, nextGameTables, guessTables, musicTables, trialTables,
	quizTables, recapTables, jamColumn}

// OpenStore opens the database and brings it up to date.
func OpenStore(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	q := url.Values{"_pragma": {"foreign_keys(1)", "journal_mode(WAL)", "synchronous(FULL)", "busy_timeout(5000)", "secure_delete(1)"}}
	db, err := sql.Open("sqlite", dbURL(abs, q.Encode()))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: abs, dir: filepath.Dir(abs)}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return s, nil
}

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return errors.New("deze gegevens horen bij een nieuwere versie / this data belongs to a newer version")
	}
	if err := s.checkTables(v); err != nil {
		return err
	}
	for ; v < len(migrations); v++ {
		err := s.tx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(migrations[v]); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", v+1))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// checkTables refuses a database that has other tables than this version made in
// its first v steps: it comes from a separate test version. Nothing is changed.
func (s *Store) checkTables(v int) error {
	fresh, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.SetMaxOpenConns(1)
	for _, m := range migrations[:v] {
		if _, err := fresh.Exec(m); err != nil {
			return err
		}
	}
	const names = "SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name"
	scan := func(r *sql.Rows, n *string) error { return r.Scan(n) }
	want, err := query(&Store{db: fresh}, scan, names)
	if err != nil {
		return err
	}
	got, err := query(s, scan, names)
	if err != nil {
		return err
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("deze gegevens komen uit een losse testversie en passen niet bij deze versie. Er is niets veranderd. "+
			"Hernoem deze map en start Lanhalla opnieuw / this data comes from a separate test version. Nothing was changed. "+
			"Rename this folder and start Lanhalla again: %s", s.dir)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ResetAdminPassword forgets the password and ends all organiser sessions.
func (s *Store) ResetAdminPassword() error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE org SET admin_hash = ''"); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM sessions WHERE kind = 'admin'")
		return err
	})
}

type org struct {
	Name        string   `json:"name"`
	Lang        string   `json:"lang"`
	Brand       string   `json:"brand"`
	Accent      string   `json:"accent"`
	Plate       string   `json:"plate"`
	LogoVersion int      `json:"logoVersion"` // 0 means no logo
	SetupDone   bool     `json:"setupDone"`
	Off         []string `json:"off"` // the parts that are turned off
}

type edition struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	From         string `json:"from"`
	To           string `json:"to"`
	Place        string `json:"place"`
	Pin          *pin   `json:"pin"` // where on the map; nil when nobody chose a spot
	Announcement string `json:"announcement"`
	Active       bool   `json:"active"`
	Debts        int    `json:"debts,omitempty"` // for the organiser
}

type game struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	Hidden bool   `json:"hidden"`
}

type player struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Clan    string `json:"clan,omitempty"`
	Photo   int64  `json:"photo,omitempty"` // 0 means no photo
	Deleted bool   `json:"deleted,omitempty"`
	Since   int    `json:"since"`
}

type match struct {
	ID         int64    `json:"id"`
	GameID     int64    `json:"gameId"`
	Game       string   `json:"game"`
	Mode       string   `json:"mode"`
	BestOf     int      `json:"bestOf"`
	StartsAt   string   `json:"startsAt"`
	Status     string   `json:"status"`
	ScoreA     int      `json:"scoreA"`
	ScoreB     int      `json:"scoreB"`
	Winner     string   `json:"winner"`
	ReportedBy string   `json:"reportedBy"`
	FinishedAt string   `json:"finishedAt"`
	OnStream   bool     `json:"onStream"`
	A          []player `json:"a"`
	B          []player `json:"b"`

	// Only for a match in a tournament.
	TournamentID int64  `json:"tournamentId"`
	Tournament   string `json:"tournament"`
	Stage        string `json:"stage"` // "group", "ko" or "third"
	Group        int    `json:"group"`
	Round        int    `json:"round"`    // in the knock-out: how many teams are left
	Walkover     bool   `json:"walkover"` // won because the other side stopped
}

type ladderRow struct {
	Pos     int    `json:"pos"`
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Clan    string `json:"clan,omitempty"`
	Photo   int64  `json:"photo,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	Played  int    `json:"played"`
	Won     int    `json:"won"`
	Points  int    `json:"points"`
}

func (s *Store) org() (o org, err error) {
	var off string
	err = s.db.QueryRow("SELECT name, lang, brand, accent, plate, logo_version, setup_done, parts_off FROM org").
		Scan(&o.Name, &o.Lang, &o.Brand, &o.Accent, &o.Plate, &o.LogoVersion, &o.SetupDone, &off)
	o.Off = strings.FieldsFunc(off, func(c rune) bool { return c == ',' })
	return
}

const editionColumns = "SELECT id, name, date_from, date_to, place, lat, lon, announcement, active FROM editions"

func scanEdition(r *sql.Rows, e *edition) error {
	var lat, lon sql.NullFloat64
	if err := r.Scan(&e.ID, &e.Name, &e.From, &e.To, &e.Place, &lat, &lon, &e.Announcement, &e.Active); err != nil {
		return err
	}
	if lat.Valid && lon.Valid {
		e.Pin = &pin{lat.Float64, lon.Float64}
	}
	return nil
}

// edition returns the active edition, or nil when there is none yet.
func (s *Store) edition() (*edition, error) {
	list, err := query(s, scanEdition, editionColumns+" WHERE active = 1")
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (s *Store) editionByID(id int64) (*edition, error) {
	all, err := s.editions()
	if err != nil {
		return nil, err
	}
	for _, e := range all {
		if e.ID == id {
			return &e, nil
		}
	}
	return nil, errNotFound
}

func query[T any](s *Store, scan func(*sql.Rows, *T) error, q string, args ...any) ([]T, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) games(edition int64) ([]game, error) {
	return query(s, func(r *sql.Rows, g *game) error { return r.Scan(&g.ID, &g.Name, &g.Mode, &g.Hidden) },
		"SELECT id, name, mode, hidden FROM games WHERE edition_id = ? ORDER BY id", edition)
}

func scanPlayer(r *sql.Rows, p *player) error {
	var created string
	if err := r.Scan(&p.ID, &p.Name, &p.Clan, &p.Photo, &p.Deleted, &created); err != nil {
		return err
	}
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		p.Since = t.Local().Year()
	}
	return nil
}

func (s *Store) players(withDeleted bool) ([]player, error) { return loadPlayers(s.db, withDeleted) }

func loadPlayers(from queryer, withDeleted bool) ([]player, error) {
	q := "SELECT id, name, clan, photo_version, deleted, created FROM players"
	if !withDeleted {
		q += " WHERE deleted = 0"
	}
	return list(from, scanPlayer, q+" ORDER BY name_key, id")
}

// matches reads everything at one moment: a match that is made or deleted
// halfway would not fit with its players.
func (s *Store) matches(edition int64) (ms []match, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		ms, err = loadMatches(tx, edition)
		return err
	})
	return
}

func loadMatches(tx *sql.Tx, edition int64) ([]match, error) {
	ms, err := list(tx, func(r *sql.Rows, m *match) error {
		m.A, m.B = []player{}, []player{}
		return r.Scan(&m.ID, &m.GameID, &m.Game, &m.Mode, &m.BestOf, &m.StartsAt, &m.Status,
			&m.ScoreA, &m.ScoreB, &m.Winner, &m.ReportedBy, &m.FinishedAt, &m.OnStream,
			&m.TournamentID, &m.Tournament, &m.Stage, &m.Group, &m.Round, &m.Walkover)
	}, `SELECT m.id, m.game_id, g.name, g.mode, m.best_of, m.starts_at, m.status, m.score_a, m.score_b,
		m.winner, m.reported_by, m.finished_at, m.on_stream,
		COALESCE(t.id, 0), COALESCE(t.name, ''), m.stage, m.group_no, m.round, m.walkover
		FROM matches m JOIN games g ON g.id = m.game_id LEFT JOIN tournaments t ON t.id = m.tournament_id WHERE m.edition_id = ? ORDER BY m.starts_at, m.id`, edition)
	if err != nil {
		return nil, err
	}
	all, err := loadPlayers(tx, true)
	if err != nil {
		return nil, err
	}
	byID := map[int64]player{}
	for _, p := range all {
		byID[p.ID] = p
	}
	type link struct {
		match, player int64
		side          string
	}
	links, err := list(tx, func(r *sql.Rows, l *link) error { return r.Scan(&l.match, &l.player, &l.side) },
		`SELECT mp.match_id, mp.player_id, mp.side FROM match_players mp JOIN matches m ON m.id = mp.match_id
		WHERE m.edition_id = ? ORDER BY mp.rowid`, edition)
	if err != nil {
		return nil, err
	}
	idx := map[int64]int{}
	for i, m := range ms {
		idx[m.ID] = i
	}
	for _, l := range links {
		m := &ms[idx[l.match]]
		if l.side == "a" {
			m.A = append(m.A, byID[l.player])
		} else {
			m.B = append(m.B, byID[l.player])
		}
	}
	return ms, nil
}
