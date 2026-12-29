package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// startQuiz makes two questions, where B is right, and shows the first.
func startQuiz(admin *client, text string) {
	admin.t.Helper()
	for i := range 2 {
		admin.call(200, "POST", "/api/admin/quiz/questions", m{"text": fmt.Sprintf("%s %d", text, i), "options": []string{"Een", "Twee", "Drie"}, "answer": 1})
	}
	moveQuiz(admin, 200, "start")
	moveQuiz(admin, 200, "next")
}

func moveQuiz(admin *client, want int, what string) {
	admin.t.Helper()
	now := admin.call(200, "GET", "/api/admin/quiz", nil)["quiz"].(m)
	admin.call(want, "PUT", "/api/admin/quiz", m{"do": what, "question": now["current"], "seconds": 60})
}

func quizOf(c *client) m {
	c.t.Helper()
	return c.call(200, "GET", "/api/quiz", nil)
}

func answerQuiz(c *client, want, choice int) {
	c.t.Helper()
	c.call(want, "PUT", "/api/quiz/answer", m{"question": quizOf(c)["current"], "choice": choice})
}

func TestQuiz(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}

	if quizOf(noor)["phase"] != "" || tv.call(200, "GET", "/api/screen", nil)["quiz"] != nil {
		t.Error("a quiz before the start")
	}
	moveQuiz(admin, 409, "start") // without questions
	startQuiz(admin, "Vraag")
	moveQuiz(admin, 409, "start")
	moveQuiz(admin, 409, "next") // the first is still open
	moveQuiz(admin, 409, "standing")
	if noor.call(200, "GET", "/api/me", nil)["quiz"] != true {
		t.Error("the first page does not tell about the quiz")
	}

	answerQuiz(noor, 200, 0)
	answerQuiz(noor, 200, 1) // another choice is fine while it is open
	answerQuiz(tank, 200, 2)
	answerQuiz(tank, 400, 3)
	answerQuiz(tank, 400, -1)
	tank.call(409, "PUT", "/api/quiz/answer", m{"question": 2, "choice": 1}) // not shown yet

	// While the question is open, nobody gets to know what is right.
	for name, body := range map[string]string{
		"player":       noor.raw("GET", "/api/quiz", "", nil).Body.String(),
		"other player": pixel.raw("GET", "/api/quiz", "", nil).Body.String(),
		"first page":   noor.raw("GET", "/api/me", "", nil).Body.String(),
		"screen":       tv.raw("GET", "/api/screen", "", nil).Body.String(),
	} {
		for _, word := range []string{`"answer"`, `"counts"`, `"right"`, "Vraag 1"} {
			if strings.Contains(body, word) {
				t.Errorf("%s gets %s while the question is open", name, word)
			}
		}
	}
	if q := quizOf(noor); q["phase"] != "question" || q["mine"] != 1.0 || q["answered"] != 2.0 || len(q["standing"].([]any)) != 0 || q["question"].(m)["points"] != nil {
		t.Errorf("wrong while open: %v", q)
	}
	if quizOf(tank)["mine"] != 2.0 || quizOf(pixel)["mine"] != nil {
		t.Error("a player does not see their own choice")
	}

	// It closes by the clock of the server, without anyone doing something.
	if _, err := a.store.db.Exec("UPDATE quizzes SET closes = opened + 1"); err != nil {
		t.Fatal(err)
	}
	answerQuiz(pixel, 409, 1)
	answerQuiz(tank, 409, 1)
	q := quizOf(noor)
	open := q["question"].(m)
	if q["phase"] != "answer" || open["answer"] != 1.0 || fmt.Sprint(open["counts"]) != "[0 1 1]" || open["points"].(float64) < quizPoints {
		t.Errorf("wrong after closing: %v", q)
	}
	if quizOf(tank)["question"].(m)["points"] != 0.0 || quizOf(pixel)["question"].(m)["points"] != nil {
		t.Error("wrong points for others")
	}
	if first := q["standing"].([]any)[0].(m); first["player"].(m)["name"] != "Noor" || first["pos"] != 1.0 || first["right"] != 1.0 {
		t.Errorf("wrong standing: %v", first)
	}
	moveQuiz(admin, 200, "standing")
	if x := tv.call(200, "GET", "/api/screen", nil)["quiz"].(m); x["phase"] != "standing" || x["question"] != nil {
		t.Errorf("the big screen shows %v", x)
	}

	// The words of a question that was asked are fixed, and a second click on
	// the button for the next one does nothing.
	body := m{"text": "Anders", "options": []string{"Ja", "Nee"}, "answer": 0}
	admin.call(409, "PUT", "/api/admin/quiz/questions/1", body)
	admin.call(409, "DELETE", "/api/admin/quiz/questions/1", nil)
	admin.call(200, "PUT", "/api/admin/quiz", m{"do": "next", "question": 1, "seconds": 10})
	admin.call(409, "PUT", "/api/admin/quiz", m{"do": "next", "question": 1, "seconds": 10})
	if q := quizOf(noor); q["number"] != 2.0 || q["of"] != 2.0 || q["mine"] != nil {
		t.Errorf("wrong second question: %v", q)
	}
	answerQuiz(tank, 200, 1)
	if q := quizOf(tank)["standing"].([]any); q[1].(m)["points"] != 0.0 {
		t.Error("the standing tells that an answer is right")
	}
	moveQuiz(admin, 200, "close")
	moveQuiz(admin, 409, "close")
	moveQuiz(admin, 409, "next") // there are no more
	moveQuiz(admin, 200, "stop")
	moveQuiz(admin, 409, "stop")
	if q := quizOf(tank); q["phase"] != "done" || len(q["standing"].([]any)) != 2 {
		t.Errorf("wrong at the end: %v", q)
	}

	// The points stay when a question goes, and go with the player.
	admin.call(200, "DELETE", "/api/admin/quiz/questions/1", nil)
	if n := len(quizOf(tank)["standing"].([]any)); n != 2 {
		t.Errorf("%d left in the standing", n)
	}
	noor.call(200, "DELETE", "/api/me", nil)
	if n := len(quizOf(tank)["standing"].([]any)); n != 1 {
		t.Errorf("%d left after deleting an account", n)
	}
	moveQuiz(admin, 409, "start") // all were asked
	admin.call(200, "POST", "/api/admin/quiz/again", m{})
	moveQuiz(admin, 200, "start")
	if q := quizOf(tank); q["phase"] != "wait" || len(q["standing"].([]any)) != 0 {
		t.Errorf("a new quiz starts with %v", q)
	}

	// Only who takes part, and only an admin leads.
	moveQuiz(admin, 200, "next")
	admin.call(200, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[2]), m{"on": false})
	answerQuiz(pixel, 409, 1)
	tank.call(403, "GET", "/api/admin/quiz", nil)
	tank.call(403, "PUT", "/api/admin/quiz", m{"do": "close", "question": 2, "seconds": 10})
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/quiz", nil)
	at(t, h, lanAddr, lanHost).call(401, "PUT", "/api/quiz/answer", m{"question": 2, "choice": 1})
	at(t, h, pcAddr, pcHost).call(401, "GET", "/api/admin/quiz", nil)

	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"quiz"}})
	tank.call(403, "PUT", "/api/quiz/answer", m{"question": 2, "choice": 1})
	admin.call(403, "GET", "/api/admin/quiz", nil)
	if tank.call(200, "GET", "/api/me", nil)["quiz"] != nil || tv.call(200, "GET", "/api/screen", nil)["quiz"] != nil {
		t.Error("a quiz that is off still shows")
	}
}

func TestQuizQuestions(t *testing.T) {
	h, admin, _, codes := party(t)
	noor := login(t, h, codes[0])
	for _, x := range []m{
		{"text": "", "options": []string{"Ja", "Nee"}, "answer": 0},
		{"text": "Eén", "options": []string{"Ja"}, "answer": 0},
		{"text": "Eén", "options": []string{"1", "2", "3", "4", "5"}, "answer": 0},
		{"text": "Eén", "options": []string{"Ja", ""}, "answer": 0},
		{"text": "Eén", "options": []string{"Ja", " JA"}, "answer": 0},
		{"text": "Eén", "options": []string{"Ja", "Nee"}, "answer": 2},
		{"text": "Eén", "options": []string{"Ja", "Nee"}, "answer": -1},
		{"text": strings.Repeat("x", maxQuizText+1), "options": []string{"Ja", "Nee"}, "answer": 0},
		{"text": "Eén", "options": []string{"Ja", strings.Repeat("x", maxQuizOption+1)}, "answer": 0},
	} {
		admin.call(400, "POST", "/api/admin/quiz/questions", x)
	}
	ok := m{"text": "Eén", "options": []string{"Ja", "Nee"}, "answer": 0}
	admin.call(200, "POST", "/api/admin/quiz/questions", ok)
	admin.call(409, "POST", "/api/admin/quiz/questions", ok)
	noor.call(403, "POST", "/api/admin/quiz/questions", ok)
	noor.call(403, "POST", "/api/admin/quiz/ready", m{})

	admin.call(200, "POST", "/api/admin/quiz/ready", m{})
	admin.call(200, "POST", "/api/admin/quiz/ready", m{})
	ready, _ := readyQuiz("nl")
	if n := len(admin.call(200, "GET", "/api/admin/quiz", nil)["questions"].([]any)); n != len(ready)+1 {
		t.Errorf("%d questions", n)
	}
	// The ready-made answers must not be on a public page.
	for _, path := range []string{"/static/quiz.json", "/quiz.json"} {
		if w := noor.raw("GET", path, "", nil); w.Code != 404 {
			t.Errorf("%s gave %d", path, w.Code)
		}
	}
}

func TestReadyQuiz(t *testing.T) {
	for lang := range langs {
		all, err := readyQuiz(lang)
		if err != nil || len(all) < 20 {
			t.Fatalf("%s: %d questions, %v", lang, len(all), err)
		}
		seen := map[string]bool{}
		for _, q := range all {
			text := q.Text
			if err := q.clean(); err != nil || seen[text] || q.Text != text {
				t.Errorf("%s: %q: %v, or twice", lang, text, err)
			}
			seen[text] = true
		}
	}
}

func TestQuizScore(t *testing.T) {
	for _, c := range [][3]int64{{20000, 20000, 150}, {10000, 20000, 125}, {1, 20000, 100}, {30000, 20000, 150}, {0, 0, 100}} {
		if got := quizScore(c[0], c[1]); int64(got) != c[2] {
			t.Errorf("%v: %d", c, got)
		}
	}
}
