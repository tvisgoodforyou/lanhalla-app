package server

import (
	"cmp"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
)

const (
	maxExpenses  = 500
	maxCostCents = 1_000_000 // 10 000 euros, for one cost
)

var currencies = map[string]bool{"EUR": true, "GBP": true, "CHF": true, "USD": true}

// All amounts are whole cents, so that nothing gets lost in rounding.
const costTables = `
ALTER TABLE org ADD COLUMN currency TEXT NOT NULL DEFAULT 'EUR';
CREATE TABLE expenses (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  title TEXT NOT NULL,
  cents INTEGER NOT NULL CHECK (cents > 0),
  player_id INTEGER NOT NULL REFERENCES players(id), -- who paid
  equal INTEGER NOT NULL,
  created TEXT NOT NULL,
  food_id INTEGER UNIQUE REFERENCES food_rounds(id) ON DELETE SET NULL
);
CREATE TABLE expense_shares (
  expense_id INTEGER NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  cents INTEGER NOT NULL CHECK (cents >= 0),
  PRIMARY KEY (expense_id, player_id)
);
CREATE TABLE repayments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  from_id INTEGER NOT NULL REFERENCES players(id),
  to_id INTEGER NOT NULL REFERENCES players(id),
  cents INTEGER NOT NULL CHECK (cents > 0),
  created TEXT NOT NULL
);
`

type share struct {
	ID    int64 `json:"id"` // the player
	Cents int64 `json:"cents"`
}

type expense struct {
	ID      int64   `json:"id"`
	Edition int64   `json:"edition"`
	Title   string  `json:"title"`
	Cents   int64   `json:"cents"`
	Payer   int64   `json:"payer"`
	Equal   bool    `json:"equal"`
	Created string  `json:"created"`
	Mine    bool    `json:"mine"` // the viewer may change and delete it
	Shares  []share `json:"shares"`
}

// debt is money that still has to go from one player to another. A repayment
// is the same, with an ID, for money that was received.
type debt struct {
	ID      int64 `json:"id,omitempty"`
	Edition int64 `json:"edition"`
	From    int64 `json:"from"`
	To      int64 `json:"to"`
	Cents   int64 `json:"cents"`
}

func (a *App) costRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/costs", a.asPlayer(a.listCosts))
	mux.HandleFunc("POST /api/costs", a.asPlayer(a.addCost))
	mux.HandleFunc("PUT /api/costs/{id}", a.asPlayer(a.changeCost))
	mux.HandleFunc("DELETE /api/costs/{id}", a.asPlayer(a.deleteCost))
	mux.HandleFunc("POST /api/costs/paid", a.asPlayer(a.addRepayment))
	mux.HandleFunc("DELETE /api/costs/paid/{id}", a.asPlayer(a.deleteRepayment))
	mux.HandleFunc("GET /api/admin/costs", a.asAdmin(a.listCosts))
	mux.HandleFunc("POST /api/admin/costs", a.asAdmin(a.addCost))
	mux.HandleFunc("PUT /api/admin/costs/{id}", a.asAdmin(a.changeCost))
	mux.HandleFunc("DELETE /api/admin/costs/{id}", a.asAdmin(a.deleteCost))
	mux.HandleFunc("POST /api/admin/costs/paid", a.asAdmin(a.addRepayment))
	mux.HandleFunc("DELETE /api/admin/costs/paid/{id}", a.asAdmin(a.deleteRepayment))
	mux.HandleFunc("PUT /api/admin/costs/currency", a.admin(a.saveCurrency))
}

// splitEqually divides an amount to the cent. The first ones on the list pay
// the cents that are left over.
func splitEqually(cents int64, ids []int64) []share {
	n := int64(len(ids))
	out := make([]share, 0, n)
	for i, id := range ids {
		c := cents / n
		if int64(i) < cents%n {
			c++
		}
		out = append(out, share{id, c})
	}
	return out
}

// settle works out who still owes whom. Two players are only ever compared with
// each other, so nobody has to pay someone they shared nothing with. Every
// edition keeps its own debts, so that an old one never changes any more.
func settle(expenses []expense, paid []debt) []debt {
	type pair struct{ edition, low, high int64 }
	owed := map[pair]int64{} // what low owes high
	add := func(edition, from, to, cents int64) {
		if from < to {
			owed[pair{edition, from, to}] += cents
		} else if to < from {
			owed[pair{edition, to, from}] -= cents
		}
	}
	for _, e := range expenses {
		for _, s := range e.Shares {
			add(e.Edition, s.ID, e.Payer, s.Cents)
		}
	}
	for _, p := range paid {
		add(p.Edition, p.To, p.From, p.Cents)
	}
	out := []debt{}
	for p, cents := range owed {
		if cents > 0 {
			out = append(out, debt{Edition: p.edition, From: p.low, To: p.high, Cents: cents})
		} else if cents < 0 {
			out = append(out, debt{Edition: p.edition, From: p.high, To: p.low, Cents: -cents})
		}
	}
	slices.SortFunc(out, func(a, b debt) int {
		return cmp.Or(cmp.Compare(b.Edition, a.Edition), cmp.Compare(b.Cents, a.Cents), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return out
}

// costs gives the costs, the open debts and the repayments. What is still open
// from an earlier edition stays visible, with the costs it comes from. A player
// sees only what they are part of; viewer 0 is the organiser.
func (s *Store) costs(viewer int64) (list []expense, open, paid []debt, err error) {
	active := map[int64]bool{}
	if list, err = query(s, func(r *sql.Rows, x *expense) error {
		var now bool
		x.Shares = []share{}
		err := r.Scan(&x.ID, &x.Edition, &x.Title, &x.Cents, &x.Payer, &x.Equal, &x.Created, &now)
		active[x.Edition] = now
		x.Mine = now && (viewer == 0 || x.Payer == viewer)
		return err
	}, `SELECT x.id, x.edition_id, x.title, x.cents, x.player_id, x.equal, x.created, e.active
		FROM expenses x JOIN editions e ON e.id = x.edition_id ORDER BY x.id DESC`); err != nil {
		return
	}
	at := map[int64]int{}
	for i := range list {
		at[list[i].ID] = i
	}
	type part struct {
		expense int64
		share
	}
	parts, err := query(s, func(r *sql.Rows, p *part) error { return r.Scan(&p.expense, &p.ID, &p.Cents) },
		"SELECT expense_id, player_id, cents FROM expense_shares ORDER BY rowid")
	if err != nil {
		return
	}
	for _, p := range parts {
		x := &list[at[p.expense]]
		x.Shares = append(x.Shares, p.share)
	}
	if paid, err = query(s, func(r *sql.Rows, p *debt) error { return r.Scan(&p.ID, &p.Edition, &p.From, &p.To, &p.Cents) },
		"SELECT id, edition_id, from_id, to_id, cents FROM repayments ORDER BY id DESC"); err != nil {
		return
	}
	open = settle(list, paid)
	if viewer != 0 {
		other := func(d debt) bool { return d.From != viewer && d.To != viewer }
		open, paid = slices.DeleteFunc(open, other), slices.DeleteFunc(paid, other)
	}
	list = slices.DeleteFunc(list, func(x expense) bool {
		if !active[x.Edition] && !slices.ContainsFunc(open, func(d debt) bool { return d.Edition == x.Edition }) {
			return true
		}
		return viewer != 0 && x.Payer != viewer && !slices.ContainsFunc(x.Shares, func(s share) bool { return s.ID == viewer })
	})
	return
}

// The page warns with this before an edition is deleted.
func init() { openDebtsOf = (*Store).openDebts }

// openDebts counts the debts that are still open in one edition.
func (s *Store) openDebts(edition int64) (n int, err error) {
	_, open, _, err := s.costs(0)
	for _, d := range open {
		if d.Edition == edition {
			n++
		}
	}
	return
}

type costSummary struct {
	Currency string `json:"currency"`
	Owe      int64  `json:"owe"`
	Get      int64  `json:"get"`
}

// costSummary is the short version for the front page of a player.
func (s *Store) costSummary(viewer int64) (c costSummary, err error) {
	if err = s.db.QueryRow("SELECT currency FROM org").Scan(&c.Currency); err != nil {
		return
	}
	_, open, _, err := s.costs(viewer)
	for _, d := range open {
		if d.From == viewer {
			c.Owe += d.Cents
		} else {
			c.Get += d.Cents
		}
	}
	return
}

func (a *App) listCosts(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	list, open, paid, err := a.store.costs(who)
	if err != nil {
		return err
	}
	people, err := a.store.participants(e.ID)
	if err != nil {
		return err
	}
	all, err := a.store.players(true)
	if err != nil {
		return err
	}
	editions, err := a.store.editions()
	if err != nil {
		return err
	}
	names := map[int64]string{}
	for _, x := range editions {
		names[x.ID] = x.Name
	}
	// Others are only there for the costs that still name them.
	used := map[int64]bool{}
	for _, x := range list {
		used[x.Payer] = true
		for _, s := range x.Shares {
			used[s.ID] = true
		}
	}
	for _, d := range slices.Concat(open, paid) {
		used[d.From], used[d.To] = true, true
	}
	type person struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Deleted bool   `json:"deleted"`
		Here    bool   `json:"here"` // takes part in this edition
	}
	out := []person{}
	for _, p := range all {
		here := slices.ContainsFunc(people, func(x player) bool { return x.ID == p.ID })
		if here || used[p.ID] {
			out = append(out, person{p.ID, p.Name, p.Deleted, here})
		}
	}
	var currency string
	if err := a.store.db.QueryRow("SELECT currency FROM org").Scan(&currency); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"me": who, "currency": currency, "edition": e.ID, "editions": names, "people": out, "costs": list, "open": open, "paid": paid})
}

type costInput struct {
	Title  string  `json:"title"`
	Cents  int64   `json:"cents"`
	Payer  int64   `json:"payer"` // only the organiser can name someone else
	Equal  bool    `json:"equal"`
	Shares []share `json:"shares"` // the amounts count only when not equal
	Food   int64   `json:"food"`   // the food order this pays for, or 0
}

func (a *App) readCost(w http.ResponseWriter, r *http.Request, who int64) (in costInput, err error) {
	if err = readJSON(w, r, &in); err != nil {
		return
	}
	if in.Title, err = cleanText(in.Title, 60, true); err != nil {
		return
	}
	if who != 0 {
		in.Payer = who
	}
	if in.Cents < 1 || in.Cents > maxCostCents || in.Payer < 1 || in.Food < 0 {
		return in, bad("cost_amount")
	}
	ids, others, sum := []int64{}, false, int64(0)
	for _, s := range in.Shares {
		if slices.Contains(ids, s.ID) {
			return in, bad("bad_request")
		}
		if !in.Equal && (s.Cents < 1 || s.Cents > in.Cents) {
			return in, bad("cost_sum")
		}
		ids = append(ids, s.ID)
		others = others || s.ID != in.Payer
		sum += s.Cents
	}
	if !others {
		return in, bad("cost_who")
	}
	if in.Equal {
		if in.Cents < int64(len(ids)) {
			return in, bad("cost_amount")
		}
		in.Shares = splitEqually(in.Cents, ids)
	} else if sum != in.Cents {
		return in, bad("cost_sum")
	}
	if !a.toolPosts.take(strconv.FormatInt(who, 10)) {
		return in, fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	return in, nil
}

// saveShares replaces who pays which part. Only those who take part in this
// edition can be chosen. Someone who has left stays on a cost they were on.
func saveShares(tx *sql.Tx, id int64, in costInput) error {
	known := `SELECT COUNT(*) FROM players p WHERE p.id = ? AND (
		EXISTS (SELECT 1 FROM edition_players ep JOIN editions e ON e.id = ep.edition_id WHERE ep.player_id = p.id AND e.active = 1 AND p.deleted = 0)
		OR EXISTS (SELECT 1 FROM expense_shares s WHERE s.player_id = p.id AND s.expense_id = ?)
		OR EXISTS (SELECT 1 FROM expenses e WHERE e.player_id = p.id AND e.id = ?))`
	for _, s := range append(slices.Clone(in.Shares), share{ID: in.Payer}) {
		var n int
		if err := tx.QueryRow(known, s.ID, id, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fail(http.StatusConflict, "player_gone")
		}
	}
	if _, err := tx.Exec("DELETE FROM expense_shares WHERE expense_id = ?", id); err != nil {
		return err
	}
	for _, s := range in.Shares {
		if _, err := tx.Exec("INSERT INTO expense_shares (expense_id, player_id, cents) VALUES (?,?,?)", id, s.ID, s.Cents); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) addCost(w http.ResponseWriter, r *http.Request, who int64) error {
	in, err := a.readCost(w, r, who)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var total int
		if err := tx.QueryRow("SELECT COUNT(*) FROM expenses WHERE edition_id = ?", e.ID).Scan(&total); err != nil {
			return err
		}
		if total >= maxExpenses {
			return fail(http.StatusConflict, "too_many_items")
		}
		if in.Food != 0 {
			var known, used bool
			if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM food_rounds WHERE id = ? AND edition_id = ?), EXISTS (SELECT 1 FROM expenses WHERE food_id = ?)",
				in.Food, e.ID, in.Food).Scan(&known, &used); err != nil {
				return err
			}
			if !known {
				return errNotFound
			}
			if used {
				return fail(http.StatusConflict, "cost_food_twice")
			}
		}
		// Look at the people first: saveShares also accepts the payer a cost has.
		var here bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM edition_players ep JOIN players p ON p.id = ep.player_id WHERE ep.edition_id = ? AND p.id = ? AND p.deleted = 0)", e.ID, in.Payer).Scan(&here); err != nil {
			return err
		}
		if !here {
			return fail(http.StatusConflict, "player_gone")
		}
		res, err := tx.Exec("INSERT INTO expenses (edition_id, title, cents, player_id, equal, created, food_id) VALUES (?,?,?,?,?,?,?)",
			e.ID, in.Title, in.Cents, in.Payer, in.Equal, now(), orNull(in.Food))
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return saveShares(tx, id, in)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// ownCost runs a change on a cost for the one who paid it, or for the organiser.
func (a *App) ownCost(w http.ResponseWriter, r *http.Request, who int64, change func(tx *sql.Tx, id int64) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var by int64
		var part bool
		err := tx.QueryRow(`SELECT x.player_id, EXISTS (SELECT 1 FROM expense_shares s WHERE s.expense_id = x.id AND s.player_id = ?)
			FROM expenses x JOIN editions e ON e.id = x.edition_id WHERE x.id = ? AND e.active = 1`, who, id).Scan(&by, &part)
		if err == sql.ErrNoRows || (err == nil && who != 0 && by != who && !part) {
			return errNotFound // also when it exists but the player cannot see it
		}
		if err != nil {
			return err
		}
		if who != 0 && by != who {
			return fail(http.StatusForbidden, "cost_not_yours")
		}
		return change(tx, id)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) changeCost(w http.ResponseWriter, r *http.Request, who int64) error {
	in, err := a.readCost(w, r, who)
	if err != nil {
		return err
	}
	return a.ownCost(w, r, who, func(tx *sql.Tx, id int64) error {
		if err := saveShares(tx, id, in); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE expenses SET title = ?, cents = ?, player_id = ?, equal = ? WHERE id = ?", in.Title, in.Cents, in.Payer, in.Equal, id)
		return err
	})
}

func (a *App) deleteCost(w http.ResponseWriter, r *http.Request, who int64) error {
	return a.ownCost(w, r, who, func(tx *sql.Tx, id int64) error {
		_, err := tx.Exec("DELETE FROM expenses WHERE id = ?", id)
		return err
	})
}

// addRepayment ticks off a debt as paid. Only the one who gets the money can do
// that, or the organiser: never the one who has to pay.
func (a *App) addRepayment(w http.ResponseWriter, r *http.Request, who int64) error {
	var in struct {
		Edition int64 `json:"edition"`
		From    int64 `json:"from"`
		To      int64 `json:"to"`
		Cents   int64 `json:"cents"` // what the page showed
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if who != 0 && in.To != who {
		return fail(http.StatusForbidden, "cost_not_yours")
	}
	a.costs.Lock() // from looking at the debt until it is written down
	defer a.costs.Unlock()
	_, open, _, err := a.store.costs(who)
	if err != nil {
		return err
	}
	if !slices.Contains(open, debt{Edition: in.Edition, From: in.From, To: in.To, Cents: in.Cents}) {
		return fail(http.StatusConflict, "cost_changed")
	}
	if _, err := a.store.db.Exec("INSERT INTO repayments (edition_id, from_id, to_id, cents, created) VALUES (?,?,?,?,?)",
		in.Edition, in.From, in.To, in.Cents, now()); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) deleteRepayment(w http.ResponseWriter, r *http.Request, who int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec("DELETE FROM repayments WHERE id = ? AND (? = 0 OR to_id = ?)", id, who, who)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return a.done(w)
}

// saveCurrency changes the sign in front of the amounts, not the amounts.
func (a *App) saveCurrency(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Currency string `json:"currency"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !currencies[in.Currency] {
		return bad("bad_request")
	}
	if _, err := a.store.db.Exec("UPDATE org SET currency = ?", in.Currency); err != nil {
		return err
	}
	return a.done(w)
}
