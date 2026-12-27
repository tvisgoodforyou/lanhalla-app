package server

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// chatTables is part of the migrations: never change it once released.
//
// from_id in chat_members is the last message from before someone joined. They
// never see that message or anything older.
const chatTables = `
CREATE TABLE files (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  player_id INTEGER REFERENCES players(id),
  hash TEXT NOT NULL,
  type TEXT NOT NULL CHECK (type IN ('image/jpeg','image/gif')),
  width INTEGER NOT NULL,
  height INTEGER NOT NULL,
  size INTEGER NOT NULL,
  data BLOB NOT NULL,
  created INTEGER NOT NULL,
  sent INTEGER NOT NULL DEFAULT 0,
  UNIQUE (player_id, hash)
);
CREATE TABLE chats (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL CHECK (kind IN ('direct','group')),
  name TEXT NOT NULL DEFAULT '',
  direct_key TEXT UNIQUE,
  owner_id INTEGER REFERENCES players(id)
);
CREATE TABLE chat_members (
  chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  from_id INTEGER NOT NULL DEFAULT 0,
  read_id INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (chat_id, player_id)
);
CREATE INDEX chat_members_player ON chat_members(player_id);
CREATE TABLE messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  kind TEXT NOT NULL CHECK (kind IN ('message','created','added','removed','left','renamed')),
  text TEXT NOT NULL DEFAULT '',
  about_id INTEGER REFERENCES players(id),
  file_id INTEGER REFERENCES files(id),
  reply_id INTEGER REFERENCES messages(id) ON DELETE SET NULL,
  created TEXT NOT NULL,
  edited INTEGER NOT NULL DEFAULT 0,
  deleted INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX messages_chat ON messages(chat_id, id);
CREATE INDEX messages_file ON messages(file_id);
CREATE INDEX messages_reply ON messages(reply_id);
CREATE TABLE reactions (
  message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  emoji TEXT NOT NULL,
  PRIMARY KEY (message_id, player_id)
);
CREATE TABLE blocks (
  player_id INTEGER NOT NULL REFERENCES players(id),
  blocked_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (player_id, blocked_id)
);
CREATE TABLE reports (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id INTEGER REFERENCES messages(id) ON DELETE SET NULL,
  reporter_id INTEGER NOT NULL REFERENCES players(id),
  author_id INTEGER NOT NULL REFERENCES players(id),
  text TEXT NOT NULL,
  file_id INTEGER REFERENCES files(id),
  created TEXT NOT NULL,
  UNIQUE (message_id, reporter_id)
);
`

const (
	maxChatText     = 2000
	maxOwnGroups    = 30
	chatPage        = 50
	maxChatMessages = 1000
	editTime        = 15 * time.Minute
	maxPlayerFiles  = 150 << 20
	maxAllFiles     = 5 << 30
	fileGrace       = time.Hour // for a picture that is uploaded but not sent yet
)

type reaction struct {
	PlayerID int64  `json:"playerId"`
	Emoji    string `json:"emoji"`
}

type chatFile struct {
	ID     int64 `json:"id"`
	Width  int   `json:"width"`
	Height int   `json:"height"`
	Gif    bool  `json:"gif"`
	// The length of a voice message, and 0 for a picture.
	Seconds int `json:"seconds,omitempty"`
}

type quote struct {
	ID       int64  `json:"id"`
	PlayerID int64  `json:"playerId"`
	Text     string `json:"text"`
	File     bool   `json:"file"`
	Gif      bool   `json:"gif"`
	Voice    bool   `json:"voice,omitempty"`
	Deleted  bool   `json:"deleted"`
}

type message struct {
	ID        int64      `json:"id"`
	PlayerID  int64      `json:"playerId"`
	Kind      string     `json:"kind"`
	Text      string     `json:"text"`
	AboutID   int64      `json:"aboutId,omitempty"`
	Created   string     `json:"created"`
	Edited    bool       `json:"edited"`
	Deleted   bool       `json:"deleted"`
	File      *chatFile  `json:"file"`
	Reply     *quote     `json:"reply"`
	Reactions []reaction `json:"reactions"`
}

type member struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	ReadID int64  `json:"readId"`
}

type chat struct {
	ID      int64    `json:"id"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	OwnerID int64    `json:"ownerId"`
	Members []member `json:"members"`
	Last    *message `json:"last"`
	Unread  int      `json:"unread"`
}

// sees is the one rule for which messages a player may see. It needs the
// message as m and the membership of that player as cm. Every query that gives
// out messages, pictures or quotes uses it.
const sees = ` cm.chat_id = m.chat_id AND m.id > cm.from_id
	AND NOT EXISTS (SELECT 1 FROM blocks b WHERE b.player_id = cm.player_id AND b.blocked_id = m.player_id) `

const messageColumns = `SELECT m.id, m.player_id, m.kind, m.text, COALESCE(m.about_id, 0), m.created, m.edited, m.deleted,
	COALESCE(f.id, 0), COALESCE(f.width, 0), COALESCE(f.height, 0), COALESCE(f.type, ''), COALESCE(f.seconds, 0), COALESCE(m.reply_id, 0)
	FROM messages m JOIN chat_members cm ON ` + sees + ` LEFT JOIN files f ON f.id = m.file_id WHERE cm.player_id = ? `

func scanMessage(r *sql.Rows, m *message) error {
	var f chatFile
	var typ string
	var reply int64
	if err := r.Scan(&m.ID, &m.PlayerID, &m.Kind, &m.Text, &m.AboutID, &m.Created, &m.Edited, &m.Deleted,
		&f.ID, &f.Width, &f.Height, &typ, &f.Seconds, &reply); err != nil {
		return err
	}
	if f.ID != 0 {
		f.Gif = typ == "image/gif"
		m.File = &f
	}
	if reply != 0 {
		m.Reply = &quote{ID: reply}
	}
	m.Reactions = []reaction{}
	return nil
}

// chatOf returns a chat, but only to someone who is in it.
func (s *Store) chatOf(id, player int64) (*chat, error) {
	cs, err := s.chatsOf(player, id)
	if err != nil {
		return nil, err
	}
	if len(cs) == 0 {
		return nil, errNotFound // also when the chat exists but belongs to others
	}
	return &cs[0], nil
}

// chatsOf lists the chats of a player, or only the given one.
func (s *Store) chatsOf(player, only int64) ([]chat, error) {
	chats, err := query(s, func(r *sql.Rows, c *chat) error {
		c.Members = []member{}
		return r.Scan(&c.ID, &c.Kind, &c.Name, &c.OwnerID, &c.Unread)
	}, `SELECT c.id, c.kind, c.name, COALESCE(c.owner_id, 0),
		(SELECT COUNT(*) FROM messages m WHERE `+sees+` AND m.id > cm.read_id AND m.player_id <> cm.player_id AND m.kind = 'message' AND m.deleted = 0)
		FROM chats c JOIN chat_members cm ON cm.chat_id = c.id WHERE cm.player_id = ? AND (? = 0 OR c.id = ?)`, player, only, only)
	if err != nil {
		return nil, err
	}
	at := map[int64]int{}
	for i, c := range chats {
		at[c.ID] = i
	}
	type link struct {
		chat int64
		member
	}
	links, err := query(s, func(r *sql.Rows, l *link) error { return r.Scan(&l.chat, &l.ID, &l.Name, &l.ReadID) },
		`SELECT x.chat_id, p.id, p.name, x.read_id FROM chat_members x JOIN players p ON p.id = x.player_id
		JOIN chat_members me ON me.chat_id = x.chat_id WHERE me.player_id = ? AND (? = 0 OR x.chat_id = ?) ORDER BY p.name_key`, player, only, only)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		c := &chats[at[l.chat]]
		c.Members = append(c.Members, l.member)
	}
	type last struct {
		chat int64
		message
	}
	lasts, err := query(s, func(r *sql.Rows, l *last) error {
		var file int64
		var seconds int
		var typ string
		if err := r.Scan(&l.chat, &l.ID, &l.PlayerID, &l.Kind, &l.Text, &l.AboutID, &l.Created, &l.Deleted, &file, &typ, &seconds); err != nil {
			return err
		}
		if file != 0 {
			l.File = &chatFile{ID: file, Gif: typ == "image/gif", Seconds: seconds}
		}
		return nil
	}, `SELECT m.chat_id, m.id, m.player_id, m.kind, substr(m.text, 1, 100), COALESCE(m.about_id, 0), m.created, m.deleted, COALESCE(f.id, 0), COALESCE(f.type, ''), COALESCE(f.seconds, 0)
		FROM messages m LEFT JOIN files f ON f.id = m.file_id WHERE m.id IN (
			SELECT MAX(m.id) FROM messages m JOIN chat_members cm ON `+sees+` WHERE cm.player_id = ? AND (? = 0 OR m.chat_id = ?) GROUP BY m.chat_id)`,
		player, only, only)
	if err != nil {
		return nil, err
	}
	for i := range lasts {
		chats[at[lasts[i].chat]].Last = &lasts[i].message
	}
	return chats, nil
}

// messagesOf returns part of a chat as one player may see it, oldest first:
// the page before a message, or everything from a message on.
func (s *Store) messagesOf(chat, player, before, from int64) ([]message, bool, error) {
	q, args := messageColumns+" AND m.chat_id = ?", []any{player, chat}
	limit := chatPage
	switch {
	case before > 0:
		q, args = q+" AND m.id < ?", append(args, before)
	case from > 0:
		q, args = q+" AND m.id >= ?", append(args, from)
		limit = maxChatMessages
	}
	ms, err := query(s, scanMessage, q+" ORDER BY m.id DESC LIMIT ?", append(args, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	more := len(ms) > limit
	if more {
		ms = ms[:limit]
	} else if from > 0 {
		// Nothing was cut off, but there may still be older messages.
		err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM messages m JOIN chat_members cm ON "+sees+" WHERE cm.player_id = ? AND m.chat_id = ? AND m.id < ?)",
			player, chat, from).Scan(&more)
		if err != nil {
			return nil, false, err
		}
	}
	slices.Reverse(ms)
	return ms, more, s.fillMessages(ms, player)
}

// fillMessages adds the reactions and the quoted messages.
func (s *Store) fillMessages(ms []message, player int64) error {
	if len(ms) == 0 {
		return nil
	}
	at := map[int64]int{}
	args := []any{player}
	for i, m := range ms {
		at[m.ID] = i
	}
	first, last := ms[0].ID, ms[len(ms)-1].ID
	type row struct {
		message int64
		reaction
	}
	rs, err := query(s, func(r *sql.Rows, x *row) error { return r.Scan(&x.message, &x.PlayerID, &x.Emoji) },
		`SELECT r.message_id, r.player_id, r.emoji FROM reactions r JOIN messages m ON m.id = r.message_id JOIN chat_members cm ON `+sees+`
		WHERE cm.player_id = ? AND r.message_id BETWEEN ? AND ?
		AND NOT EXISTS (SELECT 1 FROM blocks b WHERE b.player_id = cm.player_id AND b.blocked_id = r.player_id) ORDER BY r.rowid`, player, first, last)
	if err != nil {
		return err
	}
	for _, x := range rs {
		if i, ok := at[x.message]; ok {
			ms[i].Reactions = append(ms[i].Reactions, x.reaction)
		}
	}
	for _, m := range ms {
		if m.Reply != nil {
			args = append(args, m.Reply.ID)
		}
	}
	if len(args) == 1 {
		return nil
	}
	quotes := map[int64]*quote{}
	qs, err := query(s, scanMessage, messageColumns+" AND m.id IN (?"+strings.Repeat(",?", len(args)-2)+")", args...)
	if err != nil {
		return err
	}
	for _, m := range qs {
		text := m.Text
		if r := []rune(text); len(r) > 120 {
			text = string(r[:120]) + "…"
		}
		quotes[m.ID] = &quote{ID: m.ID, PlayerID: m.PlayerID, Text: text, File: m.File != nil, Gif: m.File != nil && m.File.Gif, Voice: m.File != nil && m.File.Seconds > 0, Deleted: m.Deleted}
	}
	for i := range ms {
		if ms[i].Reply != nil {
			ms[i].Reply = quotes[ms[i].Reply.ID] // nothing when this player may not see it
		}
	}
	return nil
}

// visibleMessage finds a message that this player may see.
func (s *Store) visibleMessage(id, player int64) (*message, int64, error) {
	ms, err := query(s, scanMessage, messageColumns+" AND m.id = ?", player, id)
	if err != nil {
		return nil, 0, err
	}
	if len(ms) == 0 || ms[0].Kind != "message" {
		return nil, 0, errNotFound
	}
	var chat int64
	err = s.db.QueryRow("SELECT chat_id FROM messages WHERE id = ?", id).Scan(&chat)
	return &ms[0], chat, err
}

func (s *Store) memberIDs(chat int64) ([]int64, error) {
	return query(s, func(r *sql.Rows, id *int64) error { return r.Scan(id) }, "SELECT player_id FROM chat_members WHERE chat_id = ?", chat)
}

// addNote writes a line such as "Noor added Tank" in a group.
func addNote(tx *sql.Tx, chat, by int64, kind, text string, about int64) error {
	var a any
	if about != 0 {
		a = about
	}
	_, err := tx.Exec("INSERT INTO messages (chat_id, player_id, kind, text, about_id, created) VALUES (?,?,?,?,?,?)", chat, by, kind, text, a, now())
	return err
}

// blockedEither is true when one of the two has blocked the other.
func blockedEither(tx *sql.Tx, a, b int64) (yes bool, err error) {
	err = tx.QueryRow("SELECT EXISTS (SELECT 1 FROM blocks WHERE (player_id = ? AND blocked_id = ?) OR (player_id = ? AND blocked_id = ?))", a, b, b, a).Scan(&yes)
	return
}

// addMember lets someone into a group, without what was said before.
func addMember(tx *sql.Tx, chat, by, id int64) error {
	var ok bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM players WHERE id = ? AND deleted = 0)", id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errNotFound
	}
	if b, err := blockedEither(tx, by, id); err != nil {
		return err
	} else if b {
		return fail(http.StatusConflict, "chat_cannot_add")
	}
	_, err := tx.Exec(`INSERT INTO chat_members (chat_id, player_id, from_id, read_id)
		SELECT ?, ?, n, n FROM (SELECT COALESCE(MAX(id), 0) n FROM messages WHERE chat_id = ?) WHERE true ON CONFLICT DO NOTHING`, chat, id, chat)
	return err
}

// dropMember takes someone out of a group. The next member becomes the owner
// when the owner goes, and an empty group disappears.
func dropMember(tx *sql.Tx, chat, id int64) error {
	if _, err := tx.Exec("DELETE FROM chat_members WHERE chat_id = ? AND player_id = ?", chat, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE chats SET owner_id = (SELECT player_id FROM chat_members WHERE chat_id = chats.id ORDER BY rowid LIMIT 1)
		WHERE id = ? AND owner_id = ?`, chat, id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM chats WHERE id = ? AND NOT EXISTS (SELECT 1 FROM chat_members WHERE chat_id = chats.id)", chat); err != nil {
		return err
	}
	return cleanFiles(tx)
}

// cleanFiles erases pictures that no message or report uses any more.
func cleanFiles(tx *sql.Tx) error {
	_, err := tx.Exec(`DELETE FROM files WHERE (sent = 1 OR created < ?)
		AND NOT EXISTS (SELECT 1 FROM messages WHERE file_id = files.id) AND NOT EXISTS (SELECT 1 FROM reports WHERE file_id = files.id)`,
		time.Now().Add(-fileGrace).Unix())
	return err
}

func eraseMessage(tx *sql.Tx, id int64) error {
	if _, err := tx.Exec("UPDATE messages SET text = '', file_id = NULL, reply_id = NULL, deleted = 1 WHERE id = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM reactions WHERE message_id = ?", id); err != nil {
		return err
	}
	return cleanFiles(tx)
}

// deleteChatsOf erases everything a player said, their one-to-one chats and
// their buddies. A report stays until the organiser has handled it.
func deleteChatsOf(tx *sql.Tx, id int64) error {
	rows, err := tx.Query("SELECT c.id FROM chats c JOIN chat_members m ON m.chat_id = c.id WHERE m.player_id = ? AND c.kind = 'group'", id)
	if err != nil {
		return err
	}
	var groups []int64
	for rows.Next() {
		var g int64
		if err := rows.Scan(&g); err != nil {
			rows.Close()
			return err
		}
		groups = append(groups, g)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, g := range groups {
		if err := dropMember(tx, g, id); err != nil {
			return err
		}
	}
	for _, q := range []string{
		"DELETE FROM chats WHERE kind = 'direct' AND id IN (SELECT chat_id FROM chat_members WHERE player_id = ?1)",
		"DELETE FROM messages WHERE player_id = ?1 OR about_id = ?1",
		"DELETE FROM reactions WHERE player_id = ?1",
		"DELETE FROM blocks WHERE player_id = ?1 OR blocked_id = ?1",
		"DELETE FROM buddies WHERE player_id = ?1 OR buddy_id = ?1",
		"UPDATE files SET player_id = NULL, sent = 1 WHERE player_id = ?1",
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return cleanFiles(tx)
}

// cleanMessage keeps line breaks and emoji, and drops invisible characters
// such as direction marks.
func cleanMessage(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", bad("bad_text")
	}
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ").Replace(s)
	s = strings.TrimSpace(strings.Map(func(c rune) rune {
		emojiPart := c == '\u200d' || (c >= 0xe0020 && c <= 0xe007f)
		if c != '\n' && (unicode.IsControl(c) || (unicode.Is(unicode.Cf, c) && !emojiPart)) {
			return -1
		}
		return c
	}, s))
	if utf8.RuneCountInString(s) > maxChatText {
		return "", bad("too_long")
	}
	return s, nil
}

// isEmoji is a rough check: one short sign without letters, digits or spaces.
func isEmoji(s string) bool {
	if n := utf8.RuneCountInString(s); n < 1 || n > 12 {
		return false
	}
	for _, c := range s {
		if c < 0x200d || unicode.IsLetter(c) || unicode.IsDigit(c) || unicode.IsSpace(c) || unicode.IsControl(c) ||
			(unicode.Is(unicode.Cf, c) && c != '\u200d' && (c < 0xe0020 || c > 0xe007f)) {
			return false
		}
	}
	return true
}
