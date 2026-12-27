package server

import (
	"database/sql"
	"net/http"
	"strconv"
)

// buddyTables is part of the migrations: never change it once released.
//
// There is at most one row for two players: player_id asked buddy_id. Buddies
// belong to the players and not to an edition, so they stay for the next one.
const buddyTables = `
CREATE TABLE buddies (
  player_id INTEGER NOT NULL REFERENCES players(id),
  buddy_id INTEGER NOT NULL REFERENCES players(id),
  accepted INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (player_id, buddy_id),
  CHECK (player_id <> buddy_id)
);
CREATE INDEX buddies_buddy ON buddies(buddy_id);
`

// buddyList is what one player sees. Asked are the players who did not answer
// yet, and requests are the players who wait for an answer.
type buddyList struct {
	Buddies  []int64 `json:"buddies"`
	Asked    []int64 `json:"asked"`
	Requests []int64 `json:"requests"`
}

func (s *Store) buddiesOf(player int64) (*buddyList, error) {
	type link struct {
		id             int64
		accepted, mine bool
	}
	// A request from someone you blocked stays out of sight. That person only
	// sees that there is no answer.
	links, err := query(s, func(r *sql.Rows, l *link) error { return r.Scan(&l.id, &l.accepted, &l.mine) },
		`SELECT p.id, b.accepted, b.player_id = ?1 FROM buddies b JOIN players p ON p.id = CASE b.player_id WHEN ?1 THEN b.buddy_id ELSE b.player_id END
		WHERE (b.player_id = ?1 OR b.buddy_id = ?1) AND p.deleted = 0
		AND NOT EXISTS (SELECT 1 FROM blocks x WHERE x.player_id = ?1 AND x.blocked_id = p.id) ORDER BY p.name_key`, player)
	if err != nil {
		return nil, err
	}
	out := &buddyList{[]int64{}, []int64{}, []int64{}}
	for _, l := range links {
		switch {
		case l.accepted:
			out.Buddies = append(out.Buddies, l.id)
		case l.mine:
			out.Asked = append(out.Asked, l.id)
		default:
			out.Requests = append(out.Requests, l.id)
		}
	}
	return out, nil
}

// buddy asks someone to be a buddy, or says yes to someone who asked first.
// Switched off, it says no, takes the question back or ends it.
func (a *App) buddy(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		On bool `json:"on"`
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if id == p.ID {
		return bad("bad_request")
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if !in.On {
			return endBuddies(tx, p.ID, id)
		}
		var there, blocked bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM players WHERE id = ?2 AND deleted = 0),
			EXISTS (SELECT 1 FROM blocks WHERE player_id = ?1 AND blocked_id = ?2)`, p.ID, id).Scan(&there, &blocked); err != nil {
			return err
		}
		if !there {
			return errNotFound
		}
		if blocked {
			return fail(http.StatusConflict, "buddy_blocked")
		}
		res, err := tx.Exec("UPDATE buddies SET accepted = 1 WHERE player_id = ? AND buddy_id = ?", id, p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		_, err = tx.Exec("INSERT INTO buddies (player_id, buddy_id) VALUES (?,?) ON CONFLICT DO NOTHING", p.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	a.hub.chatChanged([]int64{p.ID, id})
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func endBuddies(tx *sql.Tx, a, b int64) error {
	_, err := tx.Exec("DELETE FROM buddies WHERE (player_id = ?1 AND buddy_id = ?2) OR (player_id = ?2 AND buddy_id = ?1)", a, b)
	return err
}
