package server

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxQuizQuestions = 200
	maxQuizText      = 160
	maxQuizOption    = 60
	quizPoints       = 100 // for a right answer
	quizBonus        = 50  // at most, on top of that, for a quick one
)

// quizTables is part of the migrations: never change it once released.
//
// A question is open until closes, by the clock of the server. So it also closes
// when nobody is looking, and after a restart.
const quizTables = `
CREATE TABLE quizzes (
  edition_id INTEGER PRIMARY KEY REFERENCES editions(id),
  state TEXT NOT NULL CHECK (state IN ('on','done')),
  question_id INTEGER NOT NULL DEFAULT 0, -- the last question that was shown; 0 before the first
  number INTEGER NOT NULL DEFAULT 0,      -- how many questions this quiz had so far
  opened INTEGER NOT NULL DEFAULT 0,      -- in milliseconds since 1970
  closes INTEGER NOT NULL DEFAULT 0,
  standing INTEGER NOT NULL DEFAULT 0     -- 1: show the standing instead of the answer
);
CREATE TABLE quiz_questions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  text TEXT NOT NULL,
  options TEXT NOT NULL, -- a JSON list
  answer INTEGER NOT NULL,
  asked INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE quiz_answers (
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  question_id INTEGER NOT NULL, -- can be deleted already: the points still count
  player_id INTEGER NOT NULL REFERENCES players(id),
  choice INTEGER NOT NULL,
  points INTEGER NOT NULL, -- a secret until the question closes
  PRIMARY KEY (question_id, player_id)
);
`

type quizQuestion struct {
	ID      int64    `json:"id"`
	Text    string   `json:"text"`
	Options []string `json:"options"`
	Answer  int      `json:"answer"`
	Asked   bool     `json:"asked"`
}

type quizRow struct {
	Pos    int    `json:"pos"`
	Player player `json:"player"`
	Points int    `json:"points"`
	Right  int    `json:"right"`
}

type quizState struct {
	state          string
	question       int64
	number         int
	opened, closes int64
	standing       bool
}

func (q quizState) open(now int64) bool {
	return q.state == "on" && q.question != 0 && now < q.closes
}

// quizNow is what everyone may see of the quiz at this moment. While a question
// is open, nothing in here tells what the right answer is.
type quizNow struct {
	Phase    string    `json:"phase"`   // "" (no quiz), wait, question, answer, standing or done
	Current  int64     `json:"current"` // the last question that was shown; 0 before the first
	Number   int       `json:"number"`
	Of       int       `json:"of"`
	Question *quizOpen `json:"question"`
	Answered int       `json:"answered"`
	Mine     *int      `json:"mine"` // the choice of the viewer
	Standing []quizRow `json:"standing"`
}

type quizOpen struct {
	ID      int64    `json:"id"`
	Text    string   `json:"text"`
	Options []string `json:"options"`
	Left    int64    `json:"left"`  // milliseconds; the clock of a phone can be wrong
	Total   int64    `json:"total"` // milliseconds
	// Only once the question is closed.
	Answer *int  `json:"answer,omitempty"`
	Counts []int `json:"counts,omitempty"`
	Points *int  `json:"points,omitempty"` // of the viewer
}

func (a *App) quizRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/quiz", a.player(a.quizPage))
	mux.HandleFunc("PUT /api/quiz/answer", a.player(a.quizAnswer))
	mux.HandleFunc("GET /api/admin/quiz", a.admin(a.quizAdmin))
	mux.HandleFunc("PUT /api/admin/quiz", a.admin(a.quizMove))
	mux.HandleFunc("POST /api/admin/quiz/ready", a.admin(a.quizReady))
	mux.HandleFunc("POST /api/admin/quiz/again", a.admin(a.quizAgain))
	mux.HandleFunc("POST /api/admin/quiz/questions", a.admin(a.addQuizQuestion))
	mux.HandleFunc("PUT /api/admin/quiz/questions/{id}", a.admin(a.saveQuizQuestion))
	mux.HandleFunc("DELETE /api/admin/quiz/questions/{id}", a.admin(a.deleteQuizQuestion))
}

func scanQuizQuestion(r *sql.Rows, q *quizQuestion) error {
	var options string
	if err := r.Scan(&q.ID, &q.Text, &options, &q.Answer, &q.Asked); err != nil {
		return err
	}
	return json.Unmarshal([]byte(options), &q.Options)
}

func quizQuestions(q queryer, edition int64) ([]quizQuestion, error) {
	return list(q, scanQuizQuestion, "SELECT id, text, options, answer, asked FROM quiz_questions WHERE edition_id = ? ORDER BY id", edition)
}

func quizStateOf(q interface {
	QueryRow(string, ...any) *sql.Row
}, edition int64) (s quizState, err error) {
	err = q.QueryRow("SELECT state, question_id, number, opened, closes, standing FROM quizzes WHERE edition_id = ?", edition).
		Scan(&s.state, &s.question, &s.number, &s.opened, &s.closes, &s.standing)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}

// quiz reads everything at one moment, so that a question cannot close halfway.
func (s *Store) quiz(edition, viewer int64) (*quizNow, error) {
	out := &quizNow{Standing: []quizRow{}}
	err := s.tx(func(tx *sql.Tx) error {
		st, err := quizStateOf(tx, edition)
		if err != nil || st.state == "" {
			return err
		}
		now := time.Now().UnixMilli()
		open := st.open(now)
		switch {
		case st.state == "done":
			out.Phase = "done"
		case st.question == 0:
			out.Phase = "wait"
		case open:
			out.Phase = "question"
		case st.standing:
			out.Phase = "standing"
		default:
			out.Phase = "answer"
		}
		out.Current, out.Number = st.question, st.number
		if err := tx.QueryRow("SELECT ? + COUNT(*) FROM quiz_questions WHERE edition_id = ? AND asked = 0", st.number, edition).Scan(&out.Of); err != nil {
			return err
		}
		hidden := int64(0)
		if open {
			hidden = st.question // its points would tell who is right
		}
		if out.Standing, err = quizStanding(tx, edition, hidden); err != nil {
			return err
		}
		if out.Phase != "question" && out.Phase != "answer" {
			return nil
		}
		found, err := list(tx, scanQuizQuestion, "SELECT id, text, options, answer, asked FROM quiz_questions WHERE id = ?", st.question)
		if err != nil || len(found) == 0 {
			return err
		}
		q := found[0]
		view := &quizOpen{ID: q.ID, Text: q.Text, Options: q.Options, Left: max(0, st.closes-now), Total: st.closes - st.opened}
		out.Question = view
		type given struct {
			player         int64
			choice, points int
		}
		answers, err := list(tx, func(r *sql.Rows, x *given) error { return r.Scan(&x.player, &x.choice, &x.points) },
			"SELECT player_id, choice, points FROM quiz_answers WHERE question_id = ?", q.ID)
		if err != nil {
			return err
		}
		out.Answered = len(answers)
		counts := make([]int, len(q.Options))
		for _, x := range answers {
			counts[x.choice]++
			if x.player == viewer {
				out.Mine = &x.choice
				if !open {
					view.Points = &x.points
				}
			}
		}
		if !open {
			view.Answer, view.Counts = &q.Answer, counts
		}
		return nil
	})
	return out, err
}

// quizStanding counts the points of everyone who takes part and gave an answer.
// Whoever has the same points shares the place.
func quizStanding(tx *sql.Tx, edition, hidden int64) ([]quizRow, error) {
	rows, err := list(tx, func(r *sql.Rows, x *quizRow) error {
		return r.Scan(&x.Player.ID, &x.Player.Name, &x.Player.Clan, &x.Player.Photo, &x.Points, &x.Right)
	}, `SELECT p.id, p.name, p.clan, p.photo_version, SUM(q.points), SUM(q.points > 0) FROM quiz_answers q
		JOIN players p ON p.id = q.player_id JOIN edition_players ep ON ep.edition_id = q.edition_id AND ep.player_id = p.id
		WHERE q.edition_id = ? AND q.question_id <> ? AND p.deleted = 0
		GROUP BY p.id ORDER BY SUM(q.points) DESC, p.name_key, p.id`, edition, hidden)
	for i := range rows {
		rows[i].Pos = i + 1
		if i > 0 && rows[i].Points == rows[i-1].Points {
			rows[i].Pos = rows[i-1].Pos
		}
	}
	return rows, err
}

// screenQuiz is the quiz for the big screen, or nothing when none runs.
func (s *Store) screenQuiz(edition int64) (*quizNow, error) {
	q, err := s.quiz(edition, 0)
	if err != nil || q.Phase == "" {
		return nil, err
	}
	for i := range q.Standing {
		q.Standing[i].Player.Photo = 0 // photos are not on the big screen
	}
	return q, nil
}

// quizRuns tells the first page of a player that there is a quiz.
func (s *Store) quizRuns(edition int64) (bool, error) {
	st, err := quizStateOf(s.db, edition)
	return st.state == "on", err
}

func (a *App) quizPage(w http.ResponseWriter, _ *http.Request, p *player) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	q, err := a.store.quiz(e.ID, p.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, q)
}

// quizAnswer keeps the choice of a player. Until the question closes, another
// choice can take its place; the time of the last one counts. The answer to this
// request does not say if it was right. It does not wake up all other pages:
// everyone answers at the same time. The big screen and the organiser look by
// themselves how many there are.
func (a *App) quizAnswer(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Question int64 `json:"question"`
		Choice   int   `json:"choice"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := needPlayer(tx, p.ID); err != nil {
			return err
		}
		st, err := quizStateOf(tx, e.ID)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		if !st.open(now) || st.question != in.Question {
			return fail(http.StatusConflict, "quiz_closed")
		}
		var options string
		var answer int
		if err := tx.QueryRow("SELECT options, answer FROM quiz_questions WHERE id = ?", st.question).Scan(&options, &answer); err != nil {
			return err
		}
		var names []string
		if err := json.Unmarshal([]byte(options), &names); err != nil {
			return err
		}
		if in.Choice < 0 || in.Choice >= len(names) {
			return bad("bad_request")
		}
		points := 0
		if in.Choice == answer {
			points = quizScore(st.closes-now, st.closes-st.opened)
		}
		// Tapping the same answer again does not cost any time.
		_, err = tx.Exec(`INSERT INTO quiz_answers (edition_id, question_id, player_id, choice, points) VALUES (?,?,?,?,?)
			ON CONFLICT (question_id, player_id) DO UPDATE SET choice = excluded.choice, points = excluded.points WHERE choice <> excluded.choice`,
			e.ID, st.question, p.ID, in.Choice, points)
		return err
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// quizScore gives the points for a right answer with so much time left.
func quizScore(left, total int64) int {
	return quizPoints + int(math.Round(quizBonus*float64(min(left, total))/float64(max(total, 1))))
}

// ---------- the organiser ----------

func (a *App) quizAdmin(w http.ResponseWriter, _ *http.Request) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	now, err := a.store.quiz(e.ID, 0)
	if err != nil {
		return err
	}
	questions, err := quizQuestions(a.store.db, e.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"quiz": now, "questions": questions})
}

// quizMove takes the quiz one step further. Question is the one that the page
// showed, so that a second click cannot skip a question.
func (a *App) quizMove(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Do       string `json:"do"` // start, next, close, standing or stop
		Question int64  `json:"question"`
		Seconds  int64  `json:"seconds"` // for next
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !slices.Contains([]string{"start", "next", "close", "standing", "stop"}, in.Do) || (in.Do == "next" && (in.Seconds < 5 || in.Seconds > 120)) {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		st, err := quizStateOf(tx, e.ID)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		open := st.open(now)
		if (in.Do == "start") == (st.state == "on") || (in.Do != "start" && in.Question != st.question) {
			return errChanged
		}
		var next int64
		if in.Do == "start" || in.Do == "next" {
			err := tx.QueryRow("SELECT id FROM quiz_questions WHERE edition_id = ? AND asked = 0 ORDER BY id LIMIT 1", e.ID).Scan(&next)
			if err == sql.ErrNoRows {
				return fail(http.StatusConflict, "quiz_none")
			}
			if err != nil {
				return err
			}
		}
		switch in.Do {
		case "start":
			if _, err := tx.Exec("DELETE FROM quiz_answers WHERE edition_id = ?", e.ID); err != nil {
				return err
			}
			_, err = tx.Exec("INSERT OR REPLACE INTO quizzes (edition_id, state) VALUES (?, 'on')", e.ID)
		case "next":
			if open {
				return errChanged
			}
			if _, err := tx.Exec("UPDATE quiz_questions SET asked = 1 WHERE id = ?", next); err != nil {
				return err
			}
			_, err = tx.Exec("UPDATE quizzes SET question_id = ?, number = number + 1, opened = ?, closes = ?, standing = 0 WHERE edition_id = ?",
				next, now, now+in.Seconds*1000, e.ID)
		case "close":
			if !open {
				return errChanged
			}
			_, err = tx.Exec("UPDATE quizzes SET closes = ? WHERE edition_id = ?", now, e.ID)
		case "standing":
			if open || st.question == 0 {
				return errChanged
			}
			_, err = tx.Exec("UPDATE quizzes SET standing = 1 WHERE edition_id = ?", e.ID)
		case "stop":
			_, err = tx.Exec("UPDATE quizzes SET state = 'done' WHERE edition_id = ?", e.ID)
		}
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// quizAgain lets questions that were asked before come back in the next quiz.
func (a *App) quizAgain(w http.ResponseWriter, _ *http.Request) error {
	return a.changeQuiz(w, func(tx *sql.Tx, edition int64, st quizState) error {
		if st.state == "on" {
			return errChanged
		}
		_, err := tx.Exec("UPDATE quiz_questions SET asked = 0 WHERE edition_id = ?", edition)
		return err
	})
}

// changeQuiz runs one change on the questions of the active edition.
func (a *App) changeQuiz(w http.ResponseWriter, change func(tx *sql.Tx, edition int64, st quizState) error) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		st, err := quizStateOf(tx, e.ID)
		if err != nil {
			return err
		}
		return change(tx, e.ID, st)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

type quizInput struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
	Answer  int      `json:"answer"`
}

func (in *quizInput) clean() (err error) {
	if in.Text, err = cleanText(in.Text, maxQuizText, true); err != nil {
		return err
	}
	if len(in.Options) < 2 || len(in.Options) > 4 || in.Answer < 0 || in.Answer >= len(in.Options) {
		return bad("bad_request")
	}
	for i, x := range in.Options {
		if in.Options[i], err = cleanText(x, maxQuizOption, true); err != nil {
			return err
		}
		if slices.ContainsFunc(in.Options[:i], func(y string) bool { return strings.EqualFold(in.Options[i], y) }) {
			return bad("quiz_same")
		}
	}
	return nil
}

func addQuiz(tx *sql.Tx, edition int64, in []quizInput) error {
	have, err := quizQuestions(tx, edition)
	if err != nil {
		return err
	}
	for _, x := range in {
		if slices.ContainsFunc(have, func(q quizQuestion) bool { return strings.EqualFold(q.Text, x.Text) }) {
			if len(in) == 1 {
				return fail(http.StatusConflict, "quiz_double")
			}
			continue // so that adding the ready-made ones twice does no harm
		}
		if len(have) >= maxQuizQuestions {
			return fail(http.StatusConflict, "too_many_items")
		}
		options, err := json.Marshal(x.Options)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO quiz_questions (edition_id, text, options, answer) VALUES (?,?,?,?)", edition, x.Text, string(options), x.Answer); err != nil {
			return err
		}
		have = append(have, quizQuestion{Text: x.Text})
	}
	return nil
}

func (a *App) addQuizQuestion(w http.ResponseWriter, r *http.Request) error {
	var in quizInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.clean(); err != nil {
		return err
	}
	return a.changeQuiz(w, func(tx *sql.Tx, edition int64, _ quizState) error { return addQuiz(tx, edition, []quizInput{in}) })
}

// saveQuizQuestion changes a question, but not one that was already on in the
// quiz that runs: people gave their answer to the words that they saw.
func (a *App) saveQuizQuestion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in quizInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.clean(); err != nil {
		return err
	}
	options, err := json.Marshal(in.Options)
	if err != nil {
		return err
	}
	return a.changeQuiz(w, func(tx *sql.Tx, edition int64, st quizState) error {
		have, err := quizQuestions(tx, edition)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(have, func(q quizQuestion) bool { return q.ID != id && strings.EqualFold(q.Text, in.Text) }) {
			return fail(http.StatusConflict, "quiz_double")
		}
		return oneChanged(tx.Exec("UPDATE quiz_questions SET text = ?, options = ?, answer = ? WHERE id = ? AND edition_id = ? AND NOT (asked = 1 AND ?)",
			in.Text, string(options), in.Answer, id, edition, st.state == "on"))
	})
}

func (a *App) deleteQuizQuestion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	return a.changeQuiz(w, func(tx *sql.Tx, edition int64, st quizState) error {
		return oneChanged(tx.Exec("DELETE FROM quiz_questions WHERE id = ? AND edition_id = ? AND NOT (asked = 1 AND ?)", id, edition, st.state == "on"))
	})
}

// quiz.json holds the ready-made questions, with the answers. So it is not in
// the folder static, where every phone could read it.
//
//go:embed quiz.json
var quizJSON []byte

type readyQuestion struct {
	Text    [5]string   `json:"text"`
	Options [][5]string `json:"options"`
	Answer  int         `json:"answer"`
}

// readyQuiz gives the ready-made questions in one language.
func readyQuiz(lang string) ([]quizInput, error) {
	var all []readyQuestion
	if err := json.Unmarshal(quizJSON, &all); err != nil {
		return nil, err
	}
	n := max(0, slices.Index([]string{"nl", "en", "fr", "de", "es"}, lang))
	out := []quizInput{}
	for _, q := range all {
		x := quizInput{Text: q.Text[n], Answer: q.Answer}
		for _, o := range q.Options {
			x.Options = append(x.Options, o[n])
		}
		out = append(out, x)
	}
	return out, nil
}

func (a *App) quizReady(w http.ResponseWriter, _ *http.Request) error {
	o, err := a.store.org()
	if err != nil {
		return err
	}
	in, err := readyQuiz(o.Lang)
	if err != nil {
		return err
	}
	return a.changeQuiz(w, func(tx *sql.Tx, edition int64, _ quizState) error { return addQuiz(tx, edition, in) })
}

func deleteQuizOf(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("DELETE FROM quiz_answers WHERE player_id = ?", id)
	return err
}
