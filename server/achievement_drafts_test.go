package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAchievementDraftInput(t *testing.T) {
	got, err := declarationsForDrafts([]byte("[{\"id\":\"first\",\"title\":\"First\"}]"))
	if err != nil || len(got) != 1 || got[0].Goal != 1 {
		t.Fatalf("unexpected defaults: %+v %v", got, err)
	}
	d := awardDraftEdit{Code: "first", NameEN: " First ", Goal: 1, DescriptionUK: "Рядок\nДругий"}
	if !d.validate() || d.NameEN != "First" {
		t.Fatal("valid draft rejected")
	}
	d.NameUK = strings.Repeat("ж", 49)
	if d.validate() {
		t.Fatal("96-byte name limit not enforced")
	}
	d.NameUK = ""
	d.DescriptionEN = "nul\x00inside"
	if d.validate() {
		t.Fatal("control character accepted")
	}
	if _, err := normalizeAwardIcon(pngFixture(t, 32, 31)); err == nil {
		t.Fatal("non-square icon accepted")
	}
	if _, err := normalizeAwardIcon(pngFixture(t, 257, 257)); err == nil {
		t.Fatal("oversized dimensions accepted")
	}
	if _, err := normalizeAwardIcon([]byte("<svg/>")); err == nil {
		t.Fatal("non-raster icon accepted")
	}
	if _, err := normalizeAwardIcon(pngFixture(t, 32, 32)); err != nil {
		t.Fatal(err)
	}
}

func pngFixture(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAchievementDraftHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable migrated PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	do := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	makeAccount := func() (int64, string, string) {
		t.Helper()
		var id int64
		nick, token := "AD"+secret(6), secret(32)
		err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		do("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(token), id)
		return id, token, nick
	}
	owner, ownerToken, nick := makeAccount()
	peer, peerToken, _ := makeAccount()
	game := "award-" + strings.ToLower(secret(4))
	const declarations = `{"achievements":[{"id":"known","title":"SDK name","goal":5}]}`
	do("INSERT INTO developer_projects(game,owner_id,title,sdk_manifest) VALUES($1,$2,'Fixture',$3)", game, owner, declarations)
	do("INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES($1,$2,'known','Legacy name',5,5)", owner, game)
	do("SELECT profile_apply_history_baseline($1,$2,$3,'known')", owner, nick, game)
	defer func() {
		do("DELETE FROM developer_projects WHERE game=$1", game)
		do("DELETE FROM achievements WHERE game=$1", game)
		do("DELETE FROM sessions WHERE account_id IN ($1,$2)", owner, peer)
		do("DELETE FROM accounts WHERE id IN ($1,$2)", owner, peer)
	}()
	mux := http.NewServeMux()
	h := achievementDrafts(db)
	base := "/api/v1/developer/achievement-drafts/"
	mux.HandleFunc("GET "+base+"{game}", h)
	mux.HandleFunc("POST "+base+"{game}", h)
	mux.HandleFunc("GET "+base+"{game}/{code}/icon", h)
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil))
	call := func(method, path, token, origin string, payload any, code int) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if payload != nil {
			raw, _ = json.Marshal(payload)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		if origin != "" {
			r.Header.Set("Sec-Fetch-Site", origin)
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d want %d, %s", method, path, w.Code, code, w.Body.String())
		}
		return w
	}
	path := base + game
	call("GET", path, "", "", nil, 401)
	call("GET", path, peerToken, "", nil, 404)
	r := call("GET", path, ownerToken, "", nil, 200)
	if !strings.Contains(r.Body.String(), "SDK name") || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(r.Body.String())
	}
	d := awardDraftEdit{Code: "known", NameEN: "A secret!", NameUK: "Таємниця", Goal: 5, Secret: true, Icon: pngFixture(t, 16, 16)}
	call("POST", path, peerToken, "", d, 404)
	call("POST", path, ownerToken, "cross-site", d, 403)
	call("POST", path, ownerToken, "", map[string]string{"publish": "now"}, 400)
	d.Goal = 6
	call("POST", path, ownerToken, "", d, 409)
	d.Goal = 5
	r = call("POST", path, ownerToken, "", d, 200)
	var saved awardDraft
	if err := json.Unmarshal(r.Body.Bytes(), &saved); err != nil || saved.Revision != 1 || !saved.HasIcon || !saved.Secret {
		t.Fatal(r.Body.String())
	}
	call("POST", path, ownerToken, "", d, 409)
	icon := path + "/known/icon"
	call("GET", icon, peerToken, "", nil, 404)
	r = call("GET", icon, ownerToken, "", nil, 200)
	if r.Header().Get("Content-Type") != "image/png" {
		t.Fatal("expected same-origin PNG")
	}
	d.Icon = nil
	d.Revision = 1
	d.NameUK += "!"
	r = call("POST", path, ownerToken, "", d, 200)
	if !strings.Contains(r.Body.String(), "\"has_icon\":true") {
		t.Fatal("unchanged icon lost")
	}
	d.Revision = 2
	d.RemoveIcon = true
	call("POST", path, ownerToken, "", d, 200)
	call("GET", icon, ownerToken, "", nil, 404)
	do("UPDATE developer_projects SET sdk_manifest='{}' WHERE game=$1", game)
	call("GET", path, ownerToken, "", nil, 200)
	d.Revision = 3
	call("POST", path, ownerToken, "", d, 409)
	var title string
	var goal, progress, visible int
	err = db.QueryRow("SELECT title,goal,progress FROM achievements WHERE account_id=$1 AND game=$2 AND code='known'", owner, game).Scan(&title, &goal, &progress)
	if err != nil || title != "Legacy name" || goal != 5 || progress != 5 {
		t.Fatal(fmt.Sprint("earned record changed: ", err, title, goal, progress))
	}
	if err = db.QueryRow("SELECT count(*) FROM profile_visible_awards WHERE account_id=$1 AND game=$2", owner, game).Scan(&visible); err != nil || visible != 0 {
		t.Fatal("hidden baseline award leaked", err, visible)
	}
	r = call("POST", "/api/v1/id/profile-activity", ownerToken, "", map[string]string{}, 200)
	if strings.Contains(r.Body.String(), d.NameEN) || strings.Contains(r.Body.String(), "Legacy name") {
		t.Fatal("draft or hidden historical entry leaked to profile")
	}
}
