// Command apa serves the APA Session Tracker backed by a SQLite database.
package main

import (
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed web
var webFS embed.FS

const schema = `
CREATE TABLE IF NOT EXISTS settings (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	team    TEXT    NOT NULL DEFAULT 'My APA team',
	session TEXT    NOT NULL DEFAULT '',
	start   TEXT    NOT NULL DEFAULT '',
	weeks   INTEGER NOT NULL DEFAULT 16,
	dues    REAL    NOT NULL DEFAULT 10,
	rule    TEXT    NOT NULL DEFAULT 'played' CHECK (rule IN ('played','every')),
	sample  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS players (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT    NOT NULL,
	pos  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS marks (
	player_id INTEGER NOT NULL REFERENCES players(id) ON DELETE CASCADE,
	week      INTEGER NOT NULL,
	played    INTEGER NOT NULL DEFAULT 0,
	paid      INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (player_id, week)
);
-- Extra money a player handed over on a match night, credited toward future dues.
CREATE TABLE IF NOT EXISTS credits (
	player_id INTEGER NOT NULL REFERENCES players(id) ON DELETE CASCADE,
	week      INTEGER NOT NULL,
	amount    REAL    NOT NULL,
	PRIMARY KEY (player_id, week)
);
-- Extra charge added to every player who played that week (forfeit / ghost fee).
CREATE TABLE IF NOT EXISTS week_extras (
	week   INTEGER PRIMARY KEY,
	amount REAL    NOT NULL DEFAULT 0,
	note   TEXT    NOT NULL DEFAULT ''
);
`

type Player struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// State mirrors the JSON shape the original single-file page kept inline.
// Marks are keyed "<playerID>_<week>" with bit 1 = played, bit 2 = paid.
type State struct {
	Team    string         `json:"team"`
	Session string         `json:"session"`
	Start   string         `json:"start"`
	Weeks   int            `json:"weeks"`
	Dues    float64        `json:"dues"`
	Rule    string         `json:"rule"`
	Players []Player       `json:"players"`
	Marks   map[string]int `json:"marks"`
	// Credits are extra payments keyed like Marks ("<playerID>_<week>" = the
	// night it was paid); they count toward the player's future dues.
	Credits map[string]float64 `json:"credits"`
	Extras  map[int]Extra      `json:"extras"`
	Sample  bool               `json:"sample"`
	Version string             `json:"version"`
	Commit  string             `json:"commit"`
	// Editable is false for visitors who haven't signed in when a password is
	// set; they get a read-only view.
	Editable bool `json:"editable"`
}

// Set at build time with -ldflags "-X main.version=... -X main.commit=...".
var version, commit string

// initBuildInfo fills in anything -ldflags didn't, using the VCS stamp
// `go build` records when run inside the git checkout.
func initBuildInfo() {
	if version == "" {
		version = "dev"
	}
	if commit != "" {
		return
	}
	commit = "unknown"
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	dirty := false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if dirty && commit != "unknown" {
		commit += "-dirty"
	}
}

// Extra is an additional per-player charge for one week, owed by everyone
// who played that week (e.g. a forfeit or ghost fee).
type Extra struct {
	Amount float64 `json:"amount"`
	Note   string  `json:"note"`
}

// user/pass guard changes when pass is set; anyone can still read.
type app struct {
	db         *sql.DB
	user, pass string
}

func main() {
	addr := flag.String("addr", envOr("APA_ADDR", ":8080"), "listen address")
	dbPath := flag.String("db", envOr("APA_DB", "apa.db"), "SQLite database file")
	flag.Parse()
	initBuildInfo()
	log.Printf("apa %s (%s)", version, commit)

	db, err := openDB(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	a := &app{db: db, user: envOr("APA_USER", "captain"), pass: os.Getenv("APA_PASSWORD")}
	web, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(web)))
	mux.HandleFunc("/api/", a.api)
	mux.HandleFunc("/login", a.login)

	if a.pass != "" {
		log.Print("password set: read-only until signed in")
	}
	log.Printf("listening on %s (db %s)", *addr, *dbPath)
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// canEdit reports whether r may change data: always when no password is set,
// otherwise only with the right basic-auth credentials.
func (a *app) canEdit(r *http.Request) bool {
	if a.pass == "" {
		return true
	}
	u, p, ok := r.BasicAuth()
	return ok && subtle.ConstantTimeCompare([]byte(u), []byte(a.user)) == 1 &&
		subtle.ConstantTimeCompare([]byte(p), []byte(a.pass)) == 1
}

// login asks the browser for the password, then sends it back to the page.
// The browser keeps sending those credentials with every later request to the
// site, which is what lets the page make changes.
func (a *app) login(w http.ResponseWriter, r *http.Request) {
	if a.canEdit(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="APA tracker", charset="UTF-8"`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	fmt.Fprint(w, `<!DOCTYPE html><meta name="viewport" content="width=device-width,initial-scale=1"><title>Sign in</title>`+
		`<p style="font:16px system-ui;margin:2em">Not signed in. <a href="/login">Try again</a> or <a href="/">go back to the read-only view</a>.</p>`)
}

func openDB(path string) (*sql.DB, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite has one writer; serialise everything.
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		if err := seed(db); err != nil {
			return nil, err
		}
	}
	return db, nil
}

// seed loads the sample team the original page shipped with.
func seed(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO settings (id, team, session, weeks, dues, rule, sample)
		VALUES (1, 'Rack Attack', 'Spring session', 16, 10, 'played', 1)`); err != nil {
		return err
	}
	names := []string{"Maria Lopez", "Dave Chen", "Tony Russo", "Keisha Brown", "Sam Patel", "Jen Walsh", "Rick Ortiz"}
	for i, nm := range names {
		if _, err := tx.Exec(`INSERT INTO players (id, name, pos) VALUES (?, ?, ?)`, i+1, nm, i); err != nil {
			return err
		}
	}
	marks := map[[2]int]int{
		{1, 1}: 3, {2, 1}: 3, {3, 1}: 1, {4, 1}: 3, {5, 1}: 3,
		{1, 2}: 3, {3, 2}: 3, {5, 2}: 1, {6, 2}: 3, {7, 2}: 3,
	}
	for k, v := range marks {
		if _, err := tx.Exec(`INSERT INTO marks (player_id, week, played, paid) VALUES (?, ?, ?, ?)`,
			k[0], k[1], v&1, (v>>1)&1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *app) load() (*State, error) {
	s := &State{Players: []Player{}, Marks: map[string]int{}, Credits: map[string]float64{}, Extras: map[int]Extra{}, Version: version, Commit: commit}
	var sample int
	err := a.db.QueryRow(`SELECT team, session, start, weeks, dues, rule, sample FROM settings WHERE id = 1`).
		Scan(&s.Team, &s.Session, &s.Start, &s.Weeks, &s.Dues, &s.Rule, &sample)
	if err != nil {
		return nil, err
	}
	s.Sample = sample != 0

	rows, err := a.db.Query(`SELECT id, name FROM players ORDER BY pos, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			rows.Close()
			return nil, err
		}
		s.Players = append(s.Players, p)
	}
	rows.Close()

	rows, err = a.db.Query(`SELECT player_id, week, played, paid FROM marks WHERE played OR paid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int64
		var wk, pl, pd int
		if err := rows.Scan(&pid, &wk, &pl, &pd); err != nil {
			return nil, err
		}
		s.Marks[strconv.FormatInt(pid, 10)+"_"+strconv.Itoa(wk)] = pl | pd<<1
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	cr, err := a.db.Query(`SELECT player_id, week, amount FROM credits`)
	if err != nil {
		return nil, err
	}
	for cr.Next() {
		var pid int64
		var wk int
		var amt float64
		if err := cr.Scan(&pid, &wk, &amt); err != nil {
			cr.Close()
			return nil, err
		}
		s.Credits[strconv.FormatInt(pid, 10)+"_"+strconv.Itoa(wk)] = amt
	}
	cr.Close()
	if err := cr.Err(); err != nil {
		return nil, err
	}

	ex, err := a.db.Query(`SELECT week, amount, note FROM week_extras WHERE amount > 0`)
	if err != nil {
		return nil, err
	}
	defer ex.Close()
	for ex.Next() {
		var wk int
		var e Extra
		if err := ex.Scan(&wk, &e.Amount, &e.Note); err != nil {
			return nil, err
		}
		s.Extras[wk] = e
	}
	return s, ex.Err()
}

// httpError carries a status code back to the client.
type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func bad(msg string) error      { return &httpError{http.StatusBadRequest, msg} }
func notFound(msg string) error { return &httpError{http.StatusNotFound, msg} }

func (a *app) api(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/"), "/"), "/")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

	editable := a.canEdit(r)
	if r.Method != http.MethodGet && !editable {
		// No WWW-Authenticate challenge: the page sends people to /login instead
		// of having the browser pop up a password prompt mid-click.
		http.Error(w, "sign in to make changes", http.StatusUnauthorized)
		return
	}

	var err error
	switch {
	case r.Method == http.MethodGet && match(parts, "state"):
		// read only
	case r.Method == http.MethodPut && match(parts, "settings"):
		err = a.mutate(func(tx *sql.Tx) error { return updateSettings(tx, r) })
	case r.Method == http.MethodPost && match(parts, "players"):
		err = a.mutate(func(tx *sql.Tx) error { return addPlayer(tx, r) })
	case r.Method == http.MethodPatch && match(parts, "players", "*"):
		err = a.mutate(func(tx *sql.Tx) error { return renamePlayer(tx, r, parts[1]) })
	case r.Method == http.MethodDelete && match(parts, "players", "*"):
		err = a.mutate(func(tx *sql.Tx) error { return deletePlayer(tx, parts[1]) })
	case r.Method == http.MethodPut && match(parts, "marks", "*", "*"):
		err = a.mutate(func(tx *sql.Tx) error { return setMark(tx, r, parts[1], parts[2]) })
	case r.Method == http.MethodDelete && match(parts, "marks"):
		err = a.mutate(func(tx *sql.Tx) error { _, e := tx.Exec(`DELETE FROM marks; DELETE FROM credits`); return e })
	case r.Method == http.MethodPut && match(parts, "credits", "*", "*"):
		err = a.mutate(func(tx *sql.Tx) error { return setCredit(tx, r, parts[1], parts[2]) })
	case r.Method == http.MethodPost && match(parts, "weeks", "*", "pay-all"):
		err = a.mutate(func(tx *sql.Tx) error { return payAll(tx, parts[1]) })
	case r.Method == http.MethodPut && match(parts, "weeks", "*", "extra"):
		err = a.mutate(func(tx *sql.Tx) error { return setExtra(tx, r, parts[1]) })
	case r.Method == http.MethodDelete && match(parts, "weeks", "*"):
		err = a.mutate(func(tx *sql.Tx) error { return clearWeek(tx, parts[1]) })
	default:
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	if err != nil {
		var he *httpError
		if errors.As(err, &he) {
			http.Error(w, he.msg, he.code)
		} else {
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		return
	}
	s, err := a.load()
	if err != nil {
		log.Printf("load: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.Editable = editable
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(s)
}

func match(parts []string, pattern ...string) bool {
	if len(parts) != len(pattern) {
		return false
	}
	for i, p := range pattern {
		if p != "*" && p != parts[i] {
			return false
		}
	}
	return true
}

// mutate runs fn in a transaction and clears the sample flag: any edit
// means the captain has started using real data.
func (a *app) mutate(fn func(*sql.Tx) error) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE settings SET sample = 0 WHERE id = 1`); err != nil {
		return err
	}
	return tx.Commit()
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return bad("invalid JSON body")
	}
	return nil
}

func parseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, bad("invalid id")
	}
	return id, nil
}

func parseWeek(tx *sql.Tx, s string) (int, error) {
	wk, err := strconv.Atoi(s)
	if err != nil || wk < 1 {
		return 0, bad("invalid week")
	}
	var weeks int
	if err := tx.QueryRow(`SELECT weeks FROM settings WHERE id = 1`).Scan(&weeks); err != nil {
		return 0, err
	}
	if wk > weeks {
		return 0, bad("week out of range")
	}
	return wk, nil
}

func cleanName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", bad("name is required")
	}
	if len(s) > 100 {
		return "", bad("name too long")
	}
	return s, nil
}

func updateSettings(tx *sql.Tx, r *http.Request) error {
	var in struct {
		Team    *string  `json:"team"`
		Session *string  `json:"session"`
		Start   *string  `json:"start"`
		Weeks   *int     `json:"weeks"`
		Dues    *float64 `json:"dues"`
		Rule    *string  `json:"rule"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	set := func(col string, v any) error {
		_, err := tx.Exec(`UPDATE settings SET `+col+` = ? WHERE id = 1`, v)
		return err
	}
	if in.Team != nil {
		if len(*in.Team) > 100 {
			return bad("team name too long")
		}
		if err := set("team", strings.TrimSpace(*in.Team)); err != nil {
			return err
		}
	}
	if in.Session != nil {
		if len(*in.Session) > 100 {
			return bad("session name too long")
		}
		if err := set("session", strings.TrimSpace(*in.Session)); err != nil {
			return err
		}
	}
	if in.Start != nil {
		if *in.Start != "" {
			if _, err := time.Parse("2006-01-02", *in.Start); err != nil {
				return bad("start must be YYYY-MM-DD")
			}
		}
		if err := set("start", *in.Start); err != nil {
			return err
		}
	}
	if in.Weeks != nil {
		if *in.Weeks < 1 || *in.Weeks > 30 {
			return bad("weeks must be 1–30")
		}
		if err := set("weeks", *in.Weeks); err != nil {
			return err
		}
	}
	if in.Dues != nil {
		if *in.Dues < 0 || *in.Dues > 10000 {
			return bad("invalid dues")
		}
		if err := set("dues", *in.Dues); err != nil {
			return err
		}
	}
	if in.Rule != nil {
		if *in.Rule != "played" && *in.Rule != "every" {
			return bad("rule must be played or every")
		}
		if err := set("rule", *in.Rule); err != nil {
			return err
		}
	}
	return nil
}

func addPlayer(tx *sql.Tx, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO players (name, pos) VALUES (?, (SELECT COALESCE(MAX(pos), -1) + 1 FROM players))`, name)
	return err
}

func renamePlayer(tx *sql.Tx, r *http.Request, idStr string) error {
	id, err := parseID(idStr)
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE players SET name = ? WHERE id = ?`, name, id)
	return mustAffect(res, err, "player not found")
}

func deletePlayer(tx *sql.Tx, idStr string) error {
	id, err := parseID(idStr)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM players WHERE id = ?`, id)
	return mustAffect(res, err, "player not found")
}

func setMark(tx *sql.Tx, r *http.Request, pidStr, wkStr string) error {
	pid, err := parseID(pidStr)
	if err != nil {
		return err
	}
	wk, err := parseWeek(tx, wkStr)
	if err != nil {
		return err
	}
	var in struct {
		Played bool `json:"played"`
		Paid   bool `json:"paid"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM players WHERE id = ?`, pid).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return notFound("player not found")
	}
	if !in.Played && !in.Paid {
		_, err = tx.Exec(`DELETE FROM marks WHERE player_id = ? AND week = ?`, pid, wk)
		return err
	}
	_, err = tx.Exec(`INSERT INTO marks (player_id, week, played, paid) VALUES (?, ?, ?, ?)
		ON CONFLICT (player_id, week) DO UPDATE SET played = excluded.played, paid = excluded.paid`,
		pid, wk, in.Played, in.Paid)
	return err
}

func payAll(tx *sql.Tx, wkStr string) error {
	wk, err := parseWeek(tx, wkStr)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE marks SET paid = 1 WHERE week = ? AND played = 1`, wk)
	return err
}

func clearWeek(tx *sql.Tx, wkStr string) error {
	wk, err := parseWeek(tx, wkStr)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM marks WHERE week = ?`, wk); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM credits WHERE week = ?`, wk)
	return err
}

// setCredit records extra money a player paid on a given night, beyond that
// week's dues; it is credited against whatever they owe later. 0 removes it.
func setCredit(tx *sql.Tx, r *http.Request, pidStr, wkStr string) error {
	pid, err := parseID(pidStr)
	if err != nil {
		return err
	}
	wk, err := parseWeek(tx, wkStr)
	if err != nil {
		return err
	}
	var in struct {
		Amount float64 `json:"amount"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Amount < 0 || in.Amount > 10000 {
		return bad("invalid amount")
	}
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM players WHERE id = ?`, pid).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return notFound("player not found")
	}
	if in.Amount == 0 {
		_, err = tx.Exec(`DELETE FROM credits WHERE player_id = ? AND week = ?`, pid, wk)
		return err
	}
	_, err = tx.Exec(`INSERT INTO credits (player_id, week, amount) VALUES (?, ?, ?)
		ON CONFLICT (player_id, week) DO UPDATE SET amount = excluded.amount`, pid, wk, in.Amount)
	return err
}

func setExtra(tx *sql.Tx, r *http.Request, wkStr string) error {
	wk, err := parseWeek(tx, wkStr)
	if err != nil {
		return err
	}
	var in Extra
	if err := decode(r, &in); err != nil {
		return err
	}
	in.Note = strings.TrimSpace(in.Note)
	if in.Amount < 0 || in.Amount > 10000 {
		return bad("invalid amount")
	}
	if len(in.Note) > 100 {
		return bad("note too long")
	}
	if in.Amount == 0 { // no amount means no charge, whatever the note says
		_, err = tx.Exec(`DELETE FROM week_extras WHERE week = ?`, wk)
		return err
	}
	_, err = tx.Exec(`INSERT INTO week_extras (week, amount, note) VALUES (?, ?, ?)
		ON CONFLICT (week) DO UPDATE SET amount = excluded.amount, note = excluded.note`,
		wk, in.Amount, in.Note)
	return err
}

func mustAffect(res sql.Result, err error, msg string) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound(msg)
	}
	return nil
}
