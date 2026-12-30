package server

import (
	"crypto/subtle"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"
)

// public is what the login page shows before anyone has logged in.
func (a *App) public(w http.ResponseWriter, r *http.Request) error {
	o, err := a.store.org()
	if err != nil {
		return err
	}
	e, err := a.store.edition()
	if err != nil {
		return err
	}
	if e != nil {
		e.Announcement, e.Pin = "", nil // for players only
		if isOutside(r) {
			// Do not tell the whole internet who is away from home, and when.
			e.Place, e.From, e.To = "", "", ""
		}
	}
	streams := []stream{}
	if e != nil {
		if streams, err = a.store.streams(e.ID, true); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"org": o, "edition": e, "streams": streams, "sso": a.offered(r)})
}

func (a *App) logo(w http.ResponseWriter, r *http.Request) error {
	var b []byte
	if err := a.store.db.QueryRow("SELECT logo FROM org").Scan(&b); err != nil {
		return err
	}
	if b == nil {
		return errNotFound
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	_, err := w.Write(b)
	return err
}

func (a *App) login(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	ip := clientIP(r).String()
	if !a.codeTries.take(ip) {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	code := normalizeCode(in.Code)
	if code == "" {
		return fail(http.StatusUnauthorized, "bad_code")
	}
	id, err := a.store.playerByCode(code)
	if err != nil {
		return err
	}
	if id == 0 {
		return fail(http.StatusUnauthorized, "bad_code")
	}
	a.codeTries.ok(ip)
	if err := a.store.startSession(w, r, "player", id); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.endSession(w, r, playerCookie); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// party is the shared part of what players, the organiser and the big screen see.
func (a *App) party() (map[string]any, []match, error) {
	o, err := a.store.org()
	if err != nil {
		return nil, nil, err
	}
	e, err := a.store.edition()
	if err != nil {
		return nil, nil, err
	}
	out, err := a.results(o, e, false)
	if err != nil {
		return nil, nil, err
	}
	streams, food := []stream{}, []openRound{}
	if e != nil {
		if streams, err = a.store.streams(e.ID, false); err != nil {
			return nil, nil, err
		}
		if !o.off("food") {
			if food, err = a.store.openFoodRounds(e.ID); err != nil {
				return nil, nil, err
			}
		}
	}
	out["org"], out["streams"], out["food"] = o, streams, food
	return out, out["matches"].([]match), nil
}

func (a *App) me(w http.ResponseWriter, r *http.Request, p *player) error {
	out, matches, err := a.party()
	if err != nil {
		return err
	}
	out["me"] = p
	if out["statuses"], err = a.store.statuses(); err != nil {
		return err
	}
	e, o := out["edition"].(*edition), out["org"].(org)
	if e != nil {
		if out["signup"], err = a.store.signupOpen(e, p.ID); err != nil {
			return err
		}
	}
	ordered := []int64{}
	if e != nil && !o.off("food") {
		if ordered, err = a.store.foodOrdered(e.ID, p.ID); err != nil {
			return err
		}
	}
	out["ordered"] = ordered
	if e != nil && !o.off("wheel") {
		if out["draws"], err = a.store.drawNews(e.ID, p.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("bingo") {
		if out["bingo"], err = a.store.bingoNow(e.ID, p.ID); err != nil {
			return err
		}
	}
	if !o.off("eggs") {
		if out["eggs"], err = a.eggs(p, e, matches); err != nil {
			return err
		}
	}
	if e != nil {
		if out["servers"], err = a.store.gameServers(o, e.ID, p.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("trials") {
		if out["myTrials"], err = a.store.trialAsks(e.ID, p.ID); err != nil {
			return err
		}
	}
	if out["sso"], err = a.linked(r, "player_id", p.ID); err != nil {
		return err
	}
	if out["push"], err = a.pushInfo(r); err != nil {
		return err
	}
	out["cast"] = a.castMe(r, p.ID)
	if e != nil && !o.off("quiz") {
		if out["quiz"], err = a.store.quizRuns(e.ID); err != nil {
			return err
		}
	}
	if out["album"], err = a.store.albumSummary(); err != nil {
		return err
	}
	if e != nil && !o.off("costs") {
		if out["costs"], err = a.store.costSummary(p.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("guesses") {
		if out["guessTodo"], err = a.store.guessTodo(e.ID, p.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("awards") {
		if out["awards"], err = a.store.awardNews(e.ID, p.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("nextgame") {
		if out["nextgame"], err = a.store.gameVoteNews(e.ID, p.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("recap") {
		state, err := a.store.recapState(e.ID)
		if err != nil {
			return err
		}
		out["recap"] = state.Open
	}
	return writeJSON(w, http.StatusOK, out)
}

// screenToken checks the secret link of the big screen.
func (a *App) screenToken(r *http.Request) (string, error) {
	var want string
	if err := a.store.db.QueryRow("SELECT screen_token FROM org").Scan(&want); err != nil {
		return "", err
	}
	got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return "", fail(http.StatusUnauthorized, "bad_link")
	}
	return want, nil
}

func (a *App) screen(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.screenToken(r); err != nil {
		return err
	}
	out, _, err := a.party()
	if err != nil {
		return err
	}
	// Only the streams that the organiser put on the screen.
	out["streams"] = slices.DeleteFunc(out["streams"].([]stream), func(s stream) bool { return !s.OnScreen })
	e, o := out["edition"].(*edition), out["org"].(org)
	if e != nil {
		e.Pin = nil // for players too
		if out["cast"], err = a.castScreen(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("awards") {
		if out["award"], err = a.store.screenAward(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("guesses") {
		if out["guesses"], err = a.store.screenGuesses(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("wheel") {
		if out["draw"], err = a.store.screenDraw(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("music") {
		if out["song"], err = a.store.songNow(e.ID); err != nil {
			return err
		}
		if out["jam"], err = a.store.jamQR(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("bingo") {
		if out["bingo"], err = a.store.screenBingo(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("nextgame") {
		if out["nextgame"], err = a.store.lastGameVote(e.ID, 0); err != nil {
			return err
		}
	}
	if e != nil && !o.off("quiz") {
		if out["quiz"], err = a.store.screenQuiz(e.ID); err != nil {
			return err
		}
	}
	if e != nil && !o.off("recap") {
		if out["recap"], err = a.screenRecap(o); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (a *App) deleteMe(w http.ResponseWriter, r *http.Request, p *player) error {
	if err := a.store.deletePlayer(p.ID); err != nil {
		return err
	}
	if err := a.store.endSession(w, r, playerCookie); err != nil {
		return err
	}
	return a.done(w)
}

// deletePlayer erases the name, the clan tag, the photo, the status, the code,
// the sessions, the chat messages, the album items, the food orders, the song requests, the bingo card,
// the guesses, the quiz answers, the sign-up and the achievements. Finished matches and time trials stay, without the name, so that the
// scores of others remain right. So do costs and repayments, because others
// still count on that money.
// Matches that are not finished cannot be played any more and disappear, except
// in a tournament: there the opponent wins.
func (s *Store) deletePlayer(id int64) error {
	var files []string
	err := s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE players SET name = '', clan = '', photo = NULL, photo_version = 0, status = '', status_note = '', status_until = '', name_key = NULL, code_hash = NULL, deleted = 1 WHERE id = ? AND deleted = 0", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		if _, err := tx.Exec("DELETE FROM sessions WHERE player_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM sso_links WHERE player_id = ?", id); err != nil {
			return err
		}
		if err := deleteChatsOf(tx, id); err != nil {
			return err
		}
		if files, err = deleteAlbumItems(tx, "player_id = ?", id); err != nil {
			return err
		}
		for _, table := range []string{"album_reactions", "album_comments", "album_reports"} {
			if _, err := tx.Exec("DELETE FROM "+table+" WHERE player_id = ?", id); err != nil {
				return err
			}
		}
		if err := deleteToolsOf(tx, id); err != nil {
			return err
		}
		if err := deleteMusicOf(tx, id); err != nil {
			return err
		}
		if err := deleteAwardsOf(tx, id); err != nil {
			return err
		}
		if err := deleteGameVotesOf(tx, id); err != nil {
			return err
		}
		if err := deleteRecapOf(tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM edition_players WHERE player_id = ?", id); err != nil {
			return err
		}
		if err := deleteBingoOf(tx, id); err != nil {
			return err
		}
		if err := deleteQuizOf(tx, id); err != nil {
			return err
		}
		if err := deleteEggsOf(tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM guesses WHERE player_id = ?", id); err != nil {
			return err
		}
		if err := deleteTrialsOf(tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM signups WHERE player_id = ?", id); err != nil {
			return err
		}
		if err := leaveTournaments(tx, id); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM matches WHERE status <> 'done' AND tournament_id IS NULL AND id IN (SELECT match_id FROM match_players WHERE player_id = ?)", id)
		return err
	})
	if err == nil {
		s.removeAlbumFiles(files)
	}
	return err
}

// ownMatch runs one change on a match, but only for someone who plays in it.
// side is the side of that player, "a" or "b".
func (a *App) ownMatch(w http.ResponseWriter, r *http.Request, p *player, change func(tx *sql.Tx, id int64, side, status, reportedBy string) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var side, status, reportedBy string
		err := tx.QueryRow(`SELECT mp.side, m.status, m.reported_by FROM matches m JOIN match_players mp ON mp.match_id = m.id
			JOIN editions e ON e.id = m.edition_id WHERE m.id = ? AND mp.player_id = ? AND e.active = 1`, id, p.ID).Scan(&side, &status, &reportedBy)
		if err == sql.ErrNoRows {
			return errNotFound // also when the match exists but belongs to others
		}
		if err != nil {
			return err
		}
		if err := change(tx, id, side, status, reportedBy); err != nil {
			return err
		}
		return syncMatch(tx, id)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

var errChanged = fail(http.StatusConflict, "changed")

func (a *App) playerStart(w http.ResponseWriter, r *http.Request, p *player) error {
	return a.ownMatch(w, r, p, func(tx *sql.Tx, id int64, _, status, _ string) error {
		if status != "planned" {
			return errChanged
		}
		_, err := tx.Exec("UPDATE matches SET status = 'live' WHERE id = ?", id)
		return err
	})
}

func (a *App) playerReport(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Winner string `json:"winner"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Winner != "a" && in.Winner != "b" {
		return bad("bad_request")
	}
	var match int64
	err := a.ownMatch(w, r, p, func(tx *sql.Tx, id int64, side, status, _ string) error {
		if status != "live" {
			return errChanged
		}
		match = id
		_, err := tx.Exec("UPDATE matches SET status = 'reported', winner = ?, reported_by = ? WHERE id = ?", in.Winner, side, id)
		return err
	})
	if err == nil {
		a.pushReported(match)
	}
	return err
}

// playerWithdraw lets the reporting side take back its report.
func (a *App) playerWithdraw(w http.ResponseWriter, r *http.Request, p *player) error {
	return a.ownMatch(w, r, p, func(tx *sql.Tx, id int64, side, status, by string) error {
		if status != "reported" || by != side {
			return errChanged
		}
		return backToLive(tx, id)
	})
}

// playerConfirm is only for the other side: nobody confirms their own report.
func (a *App) playerConfirm(w http.ResponseWriter, r *http.Request, p *player) error {
	return a.ownMatch(w, r, p, func(tx *sql.Tx, id int64, side, status, by string) error {
		if status != "reported" || by == side {
			return errChanged
		}
		return finishReported(tx, id)
	})
}

func (a *App) playerDispute(w http.ResponseWriter, r *http.Request, p *player) error {
	return a.ownMatch(w, r, p, func(tx *sql.Tx, id int64, side, status, by string) error {
		if status != "reported" || by == side {
			return errChanged
		}
		return backToLive(tx, id)
	})
}

func backToLive(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("UPDATE matches SET status = 'live', winner = '', reported_by = '', finished_at = '' WHERE id = ?", id)
	return err
}

// finishReported ends a match with the reported winner. A score that does not
// match that winner was never completed, so it is dropped.
func finishReported(tx *sql.Tx, id int64) error {
	var a, b, bestOf int
	var winner string
	if err := tx.QueryRow("SELECT score_a, score_b, best_of, winner FROM matches WHERE id = ?", id).Scan(&a, &b, &bestOf, &winner); err != nil {
		return err
	}
	if scoreWinner(a, b, bestOf) != winner {
		a, b = 0, 0
	}
	_, err := tx.Exec("UPDATE matches SET status = 'done', score_a = ?, score_b = ?, finished_at = ? WHERE id = ?", a, b, now(), id)
	return err
}

// scoreWinner returns the side that has won enough games, or "".
func scoreWinner(a, b, bestOf int) string {
	need := bestOf/2 + 1
	switch {
	case a == need && b < need:
		return "a"
	case b == need && a < need:
		return "b"
	}
	return ""
}

func now() string { return stamp(time.Now()) }

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
