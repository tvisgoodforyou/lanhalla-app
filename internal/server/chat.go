package server

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// chatRoutes adds the chat. Players only reach chats they are in. The
// organiser only sees messages that a player has reported.
func (a *App) chatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/chats", a.player(a.chatList))
	mux.HandleFunc("POST /api/chats/direct", a.player(a.chatDirect))
	mux.HandleFunc("POST /api/chats/group", a.player(a.chatGroup))
	mux.HandleFunc("GET /api/chats/{id}", a.player(a.chatOpen))
	mux.HandleFunc("POST /api/chats/{id}/messages", a.player(a.chatSend))
	mux.HandleFunc("POST /api/chats/{id}/read", a.player(a.chatRead))
	mux.HandleFunc("PUT /api/chats/{id}/name", a.player(a.chatRename))
	mux.HandleFunc("POST /api/chats/{id}/members", a.player(a.chatAdd))
	mux.HandleFunc("DELETE /api/chats/{id}/members/{player}", a.player(a.chatRemove))
	mux.HandleFunc("PUT /api/messages/{id}", a.player(a.messageEdit))
	mux.HandleFunc("DELETE /api/messages/{id}", a.player(a.messageDelete))
	mux.HandleFunc("PUT /api/messages/{id}/reaction", a.player(a.messageReact))
	mux.HandleFunc("POST /api/messages/{id}/report", a.player(a.messageReport))
	mux.HandleFunc("PUT /api/blocks/{id}", a.player(a.block))
	mux.HandleFunc("PUT /api/buddies/{id}", a.player(a.buddy))
	mux.HandleFunc("POST /api/files", a.player(a.fileUpload))
	mux.HandleFunc("GET /api/files/{id}", a.player(a.fileShow))
	mux.HandleFunc("GET /api/gifs", a.player(a.gifs))

	mux.HandleFunc("GET /api/admin/reports", a.admin(a.reports))
	mux.HandleFunc("GET /api/admin/reports/{id}/file", a.admin(a.reportFile))
	mux.HandleFunc("DELETE /api/admin/reports/{id}", a.admin(a.reportClose))
	mux.HandleFunc("DELETE /api/admin/reports/{id}/message", a.admin(a.reportDeleteMessage))
}

type person struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Clan  string `json:"clan,omitempty"`
	Photo int64  `json:"photo,omitempty"`
}

func (a *App) chatList(w http.ResponseWriter, r *http.Request, p *player) error {
	chats, err := a.store.chatsOf(p.ID, 0)
	if err != nil {
		return err
	}
	// Someone who opens a chat with you and says nothing does not show up.
	chats = slices.DeleteFunc(chats, func(c chat) bool { return c.Kind == "direct" && c.Last == nil })
	slices.SortFunc(chats, func(x, y chat) int { return int(lastID(y) - lastID(x)) })
	people, err := query(a.store, func(r *sql.Rows, x *person) error { return r.Scan(&x.ID, &x.Name, &x.Clan, &x.Photo) },
		"SELECT id, name, clan, photo_version FROM players WHERE deleted = 0 AND id <> ? ORDER BY name_key", p.ID)
	if err != nil {
		return err
	}
	blocked, err := query(a.store, func(r *sql.Rows, id *int64) error { return r.Scan(id) }, "SELECT blocked_id FROM blocks WHERE player_id = ?", p.ID)
	if err != nil {
		return err
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	var buddies *buddyList // nothing when the organisation turned this part off
	if !o.off("buddies") {
		if buddies, err = a.store.buddiesOf(p.ID); err != nil {
			return err
		}
	}
	statuses, err := a.store.statuses()
	if err != nil {
		return err
	}
	secure := "" // where recording a voice message works, for someone who is not there
	if !isOutside(r) {
		secure = a.outsideURL()
	}
	return writeJSON(w, http.StatusOK, map[string]any{"me": person{p.ID, p.Name, p.Clan, p.Photo}, "chats": chats, "people": people, "blocked": blocked, "secure": secure, "statuses": statuses, "buddies": buddies})
}

func lastID(c chat) int64 {
	if c.Last == nil {
		return 0
	}
	return c.Last.ID
}

func (a *App) chatDirect(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Player int64 `json:"player"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Player == p.ID {
		return bad("bad_request")
	}
	key := fmt.Sprintf("%d:%d", min(p.ID, in.Player), max(p.ID, in.Player))
	var id int64
	err := a.store.tx(func(tx *sql.Tx) error {
		var ok bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM players WHERE id = ? AND deleted = 0)", in.Player).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errNotFound
		}
		err := tx.QueryRow("SELECT id FROM chats WHERE direct_key = ?", key).Scan(&id)
		if err != sql.ErrNoRows {
			return err
		}
		res, err := tx.Exec("INSERT INTO chats (kind, direct_key) VALUES ('direct', ?)", key)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		_, err = tx.Exec("INSERT INTO chat_members (chat_id, player_id) VALUES (?,?), (?,?)", id, p.ID, id, in.Player)
		return err
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (a *App) chatGroup(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Name    string  `json:"name"`
		Players []int64 `json:"players"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, true)
	if err != nil {
		return err
	}
	if len(in.Players) < 1 || len(in.Players) > maxPlayers {
		return bad("chat_pick_someone")
	}
	var id int64
	err = a.store.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM chats WHERE owner_id = ?", p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxOwnGroups {
			return fail(http.StatusConflict, "too_many_items")
		}
		res, err := tx.Exec("INSERT INTO chats (kind, name, owner_id) VALUES ('group', ?, ?)", name, p.ID)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		for _, x := range append([]int64{p.ID}, in.Players...) {
			if err := addMember(tx, id, p.ID, x); err != nil {
				return err
			}
		}
		return addNote(tx, id, p.ID, "created", name, 0)
	})
	if err != nil {
		return err
	}
	if err := a.tellChat(id); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (a *App) chatOpen(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.store.chatOf(id, p.ID)
	if err != nil {
		return err
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	ms, more, err := a.store.messagesOf(id, p.ID, before, from)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"chat": c, "messages": ms, "more": more})
}

func (a *App) chatSend(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Text  string `json:"text"`
		File  int64  `json:"file"`
		Reply int64  `json:"reply"`
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanMessage(in.Text)
	if err != nil {
		return err
	}
	if text == "" && in.File == 0 {
		return bad("chat_empty")
	}
	c, err := a.store.chatOf(id, p.ID)
	if err != nil {
		return err
	}
	if !a.chatPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	var file, reply any
	if in.File != 0 {
		if _, err := a.store.visibleFile(in.File, p.ID); err != nil {
			return err
		}
		file = in.File
	}
	if in.Reply != 0 {
		_, from, err := a.store.visibleMessage(in.Reply, p.ID)
		if err != nil {
			return err
		}
		if from != id {
			return errNotFound // a quote may not carry text into another chat
		}
		reply = in.Reply
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if c.Kind == "direct" {
			for _, m := range c.Members {
				if b, err := blockedEither(tx, p.ID, m.ID); err != nil {
					return err
				} else if b {
					return fail(http.StatusForbidden, "chat_closed")
				}
			}
		}
		// Checked again here, because someone can be removed in the meantime.
		res, err := tx.Exec(`INSERT INTO messages (chat_id, player_id, kind, text, file_id, reply_id, created)
			SELECT chat_id, player_id, 'message', ?, ?, ?, ? FROM chat_members WHERE chat_id = ? AND player_id = ?`, text, file, reply, now(), id, p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		if file == nil {
			return nil
		}
		_, err = tx.Exec("UPDATE files SET sent = 1 WHERE id = ?", file)
		return err
	})
	if err != nil {
		return err
	}
	a.pushChat(id)
	return a.chatDone(w, id)
}

func (a *App) chatRead(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		ID int64 `json:"id"`
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	res, err := a.store.db.Exec(`UPDATE chat_members SET read_id = ?1 WHERE chat_id = ?2 AND player_id = ?3 AND read_id < ?1
		AND EXISTS (SELECT 1 FROM messages WHERE id = ?1 AND chat_id = ?2)`, in.ID, id, p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
	return a.chatDone(w, id)
}

// ownGroup runs one change on a group. Only its owner may manage it.
func (a *App) ownGroup(w http.ResponseWriter, r *http.Request, p *player, change func(tx *sql.Tx, id int64) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.store.chatOf(id, p.ID)
	if err != nil {
		return err
	}
	before, err := a.store.memberIDs(id)
	if err != nil {
		return err
	}
	if c.Kind != "group" || c.OwnerID != p.ID {
		return fail(http.StatusForbidden, "chat_only_owner")
	}
	if err := a.store.tx(func(tx *sql.Tx) error { return change(tx, id) }); err != nil {
		return err
	}
	a.hub.chatChanged(before) // also for someone who was just removed
	return a.chatDone(w, id)
}

func (a *App) chatRename(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, true)
	if err != nil {
		return err
	}
	return a.ownGroup(w, r, p, func(tx *sql.Tx, id int64) error {
		res, err := tx.Exec("UPDATE chats SET name = ? WHERE id = ? AND name <> ?", name, id, name)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return addNote(tx, id, p.ID, "renamed", name, 0)
	})
}

func (a *App) chatAdd(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Players []int64 `json:"players"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Players) < 1 || len(in.Players) > maxPlayers {
		return bad("chat_pick_someone")
	}
	return a.ownGroup(w, r, p, func(tx *sql.Tx, id int64) error {
		for _, x := range in.Players {
			var there bool
			if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM chat_members WHERE chat_id = ? AND player_id = ?)", id, x).Scan(&there); err != nil {
				return err
			}
			if there {
				continue
			}
			if err := addMember(tx, id, p.ID, x); err != nil {
				return err
			}
			if err := addNote(tx, id, p.ID, "added", "", x); err != nil {
				return err
			}
		}
		return nil
	})
}

// chatRemove lets the owner remove someone, and lets anyone leave.
func (a *App) chatRemove(w http.ResponseWriter, r *http.Request, p *player) error {
	who, err := strconv.ParseInt(r.PathValue("player"), 10, 64)
	if err != nil {
		return errNotFound
	}
	if who != p.ID {
		return a.ownGroup(w, r, p, func(tx *sql.Tx, id int64) error {
			var there bool
			if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM chat_members WHERE chat_id = ? AND player_id = ?)", id, who).Scan(&there); err != nil {
				return err
			}
			if !there {
				return errNotFound
			}
			if err := addNote(tx, id, p.ID, "removed", "", who); err != nil {
				return err
			}
			return dropMember(tx, id, who)
		})
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := a.store.chatOf(id, p.ID)
	if err != nil {
		return err
	}
	if c.Kind != "group" {
		return bad("bad_request")
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := addNote(tx, id, p.ID, "left", "", 0); err != nil {
			return err
		}
		return dropMember(tx, id, p.ID)
	})
	if err != nil {
		return err
	}
	a.hub.chatChanged([]int64{p.ID}) // other open pages of the same player
	return a.chatDone(w, id)
}

// tellChat makes the open pages of everyone in a chat ask for the news.
func (a *App) tellChat(id int64) error {
	ids, err := a.store.memberIDs(id)
	if err != nil {
		return err
	}
	a.hub.chatChanged(ids)
	return nil
}

func (a *App) chatDone(w http.ResponseWriter, id int64) error {
	if err := a.tellChat(id); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// oneMessage runs one change on a message that this player may see.
func (a *App) oneMessage(w http.ResponseWriter, r *http.Request, p *player, own bool, change func(tx *sql.Tx, m *message) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	m, chat, err := a.store.visibleMessage(id, p.ID)
	if err != nil {
		return err
	}
	if own && m.PlayerID != p.ID {
		return fail(http.StatusForbidden, "chat_not_yours")
	}
	if m.Deleted {
		return errChanged
	}
	if err := a.store.tx(func(tx *sql.Tx) error { return change(tx, m) }); err != nil {
		return err
	}
	return a.chatDone(w, chat)
}

func (a *App) messageEdit(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanMessage(in.Text)
	if err != nil {
		return err
	}
	return a.oneMessage(w, r, p, true, func(tx *sql.Tx, m *message) error {
		if t, err := time.Parse(time.RFC3339, m.Created); err != nil || time.Since(t) > editTime {
			return fail(http.StatusConflict, "chat_edit_late")
		}
		if text == "" && m.File == nil {
			return bad("chat_empty")
		}
		_, err := tx.Exec("UPDATE messages SET text = ?, edited = 1 WHERE id = ? AND deleted = 0", text, m.ID)
		return err
	})
}

func (a *App) messageDelete(w http.ResponseWriter, r *http.Request, p *player) error {
	return a.oneMessage(w, r, p, true, func(tx *sql.Tx, m *message) error { return eraseMessage(tx, m.ID) })
}

// messageReact gives a message one emoji from this player, or takes it away.
func (a *App) messageReact(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Emoji string `json:"emoji"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Emoji != "" && !isEmoji(in.Emoji) {
		return bad("bad_request")
	}
	if !a.chatPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	return a.oneMessage(w, r, p, false, func(tx *sql.Tx, m *message) error {
		if in.Emoji == "" {
			_, err := tx.Exec("DELETE FROM reactions WHERE message_id = ? AND player_id = ?", m.ID, p.ID)
			return err
		}
		_, err := tx.Exec(`INSERT INTO reactions (message_id, player_id, emoji) VALUES (?1,?2,?3)
			ON CONFLICT DO UPDATE SET emoji = ?3`, m.ID, p.ID, in.Emoji)
		return err
	})
}

// messageReport gives the organiser a copy of one message, so that deleting it
// afterwards does not hide it.
func (a *App) messageReport(w http.ResponseWriter, r *http.Request, p *player) error {
	defer a.hub.changed() // the organiser's page shows the report
	return a.oneMessage(w, r, p, false, func(tx *sql.Tx, m *message) error {
		if m.PlayerID == p.ID {
			return bad("bad_request")
		}
		var file any
		if m.File != nil {
			file = m.File.ID
		}
		_, err := tx.Exec(`INSERT INTO reports (message_id, reporter_id, author_id, text, file_id, created) VALUES (?,?,?,?,?,?)
			ON CONFLICT DO NOTHING`, m.ID, p.ID, m.PlayerID, m.Text, file, now())
		return err
	})
}

func (a *App) block(w http.ResponseWriter, r *http.Request, p *player) error {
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
	err = a.store.tx(func(tx *sql.Tx) error {
		if !in.On {
			_, err := tx.Exec("DELETE FROM blocks WHERE player_id = ? AND blocked_id = ?", p.ID, id)
			return err
		}
		if _, err := tx.Exec("INSERT INTO blocks (player_id, blocked_id) SELECT ?, id FROM players WHERE id = ? AND deleted = 0 ON CONFLICT DO NOTHING", p.ID, id); err != nil {
			return err
		}
		// A request of the other player stays, but out of sight.
		_, err := tx.Exec("DELETE FROM buddies WHERE (player_id = ?1 AND buddy_id = ?2) OR (player_id = ?2 AND buddy_id = ?1 AND accepted = 1)", p.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	a.hub.chatChanged([]int64{p.ID}) // the other person is not told
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- pictures and gifs ----------

func (a *App) fileUpload(w http.ResponseWriter, r *http.Request, p *player) error {
	if !a.chatFiles.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxChatFile))
	if err != nil {
		return bad("chat_bad_file")
	}
	f, err := cleanChatFile(data)
	if err != nil {
		return bad("chat_bad_file")
	}
	var id int64
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := cleanFiles(tx); err != nil {
			return err
		}
		err := tx.QueryRow("SELECT id FROM files WHERE player_id = ? AND hash = ?", p.ID, f.hash).Scan(&id)
		if err != sql.ErrNoRows {
			return err
		}
		var mine, all int64
		if err := tx.QueryRow("SELECT COALESCE(SUM(size) FILTER (WHERE player_id = ?), 0), COALESCE(SUM(size), 0) FROM files", p.ID).Scan(&mine, &all); err != nil {
			return err
		}
		if n := int64(len(f.data)); mine+n > maxPlayerFiles || all+n > maxAllFiles {
			return fail(http.StatusConflict, "chat_full")
		}
		res, err := tx.Exec("INSERT INTO files (player_id, hash, type, width, height, seconds, size, data, created) VALUES (?,?,?,?,?,?,?,?,?)",
			p.ID, f.hash, f.typ, f.width, f.height, f.seconds, len(f.data), f.data, time.Now().Unix())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, chatFile{ID: id, Width: f.width, Height: f.height, Gif: f.typ == "image/gif", Seconds: f.seconds})
}

// visibleFiles finds pictures in the chats of a player, or their own uploads.
const visibleFiles = ` FROM files f WHERE (f.player_id = ?1 OR EXISTS (
	SELECT 1 FROM messages m JOIN chat_members cm ON ` + sees + ` WHERE cm.player_id = ?1 AND m.file_id = f.id)) `

type fileInfo struct{ typ string }

func (s *Store) visibleFile(id, player int64) (f fileInfo, err error) {
	err = s.db.QueryRow("SELECT f.type"+visibleFiles+"AND f.id = ?2", player, id).Scan(&f.typ)
	if err == sql.ErrNoRows {
		err = errNotFound
	}
	return
}

func (a *App) fileShow(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	f, err := a.store.visibleFile(id, p.ID)
	if err != nil {
		return err
	}
	// The browser may keep it for a while, but only for the same login.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Vary", "Cookie")
	return a.sendFile(w, r, id, f.typ)
}

func (a *App) sendFile(w http.ResponseWriter, r *http.Request, id int64, typ string) error {
	var data []byte
	if err := a.store.db.QueryRow("SELECT data FROM files WHERE id = ?", id).Scan(&data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", typ)
	// An iPhone asks for sound in parts.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	return nil
}

// gifs lists the latest gifs this player can see, to send them again.
func (a *App) gifs(w http.ResponseWriter, r *http.Request, p *player) error {
	fs, err := query(a.store, func(r *sql.Rows, f *chatFile) error {
		f.Gif = true
		return r.Scan(&f.ID, &f.Width, &f.Height)
	}, "SELECT MAX(f.id), f.width, f.height"+visibleFiles+"AND f.type = 'image/gif' AND f.sent = 1 GROUP BY f.hash ORDER BY 1 DESC LIMIT 24", p.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"gifs": fs})
}

// ---------- organiser ----------

type report struct {
	ID       int64  `json:"id"`
	Reporter string `json:"reporter"`
	Author   string `json:"author"`
	AuthorID int64  `json:"authorId"`
	Text     string `json:"text"`
	File     bool   `json:"file"`
	Voice    bool   `json:"voice"`
	Created  string `json:"created"`
	Gone     bool   `json:"gone"` // the message itself is already deleted
}

func (a *App) reports(w http.ResponseWriter, r *http.Request) error {
	rs, err := query(a.store, func(r *sql.Rows, x *report) error {
		return r.Scan(&x.ID, &x.Reporter, &x.Author, &x.AuthorID, &x.Text, &x.File, &x.Voice, &x.Created, &x.Gone)
	}, `SELECT r.id, a.name, b.name, b.id, r.text, r.file_id IS NOT NULL, EXISTS (SELECT 1 FROM files f WHERE f.id = r.file_id AND f.seconds > 0), r.created, COALESCE(m.deleted, 1)
		FROM reports r JOIN players a ON a.id = r.reporter_id JOIN players b ON b.id = r.author_id LEFT JOIN messages m ON m.id = r.message_id ORDER BY r.id DESC LIMIT 200`)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"reports": rs})
}

func (a *App) reportFile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var file int64
	var typ string
	err = a.store.db.QueryRow("SELECT f.id, f.type FROM reports r JOIN files f ON f.id = r.file_id WHERE r.id = ?", id).Scan(&file, &typ)
	if err == sql.ErrNoRows {
		return errNotFound
	}
	if err != nil {
		return err
	}
	return a.sendFile(w, r, file, typ)
}

func (a *App) reportClose(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("DELETE FROM reports WHERE id = ?", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		return cleanFiles(tx)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) reportDeleteMessage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var msg, chat int64
	err = a.store.db.QueryRow("SELECT m.id, m.chat_id FROM reports r JOIN messages m ON m.id = r.message_id WHERE r.id = ?", id).Scan(&msg, &chat)
	if err == sql.ErrNoRows {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if err := a.store.tx(func(tx *sql.Tx) error { return eraseMessage(tx, msg) }); err != nil {
		return err
	}
	if err := a.tellChat(chat); err != nil {
		return err
	}
	return a.done(w)
}
