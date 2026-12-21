package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAchievementBuildDeclarationBindsPackage(t *testing.T) {
	hash := strings.Repeat("a", 128)
	makeDoc := func(entries string) []byte {
		return []byte(fmt.Sprintf(`{"schema":1,"game":"sample","version":257,"sha512":%q,"achievements":%s}`, hash, entries))
	}
	good := makeDoc(`[{"id":"open_chests","title":"Open chests","goal":10}]`)
	blob := []byte("synthetic signed .arc bytes")
	var prefix [4]byte
	le.PutUint32(prefix[:], uint32(len(good)))
	body := append(append(prefix[:], good...), blob...)
	meta, binary, err := readAchievementBuild(bytes.NewReader(body), int64(len(body)), 1024)
	if err != nil || !bytes.Equal(binary, blob) || !bytes.Equal(meta, good) {
		t.Fatal(err)
	}
	if _, err = validateReleaseDeclaration(meta, "sample", hash, 257); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		g, h string
		v    int
	}{
		{"different", hash, 257}, {"sample", strings.Repeat("b", 128), 257}, {"sample", hash, 258},
	} {
		if _, err = validateReleaseDeclaration(meta, item.g, item.h, item.v); err == nil {
			t.Fatal("mismatched declaration accepted")
		}
	}
	if _, _, err = readAchievementBuild(bytes.NewReader(body[:8]), 8, 1024); err == nil {
		t.Fatal("truncated declaration accepted")
	}
	for _, bad := range []string{"null", `[{"id":"a","title":"A","goal":1},{"id":"a","title":"A","goal":1}]`,
		`[{"id":"b","title":"B","goal":1},{"id":"a","title":"A","goal":1}]`, `[{"id":"a","title":"A","goal":0}]`} {
		if _, err = validateReleaseDeclaration(makeDoc(bad), "sample", hash, 257); err == nil {
			t.Fatal("invalid entries accepted", bad)
		}
	}
}

func achievementCatalogFixture(t *testing.T, game, digest string, id int64, unsigned bool) achievementCatalogReader {
	t.Helper()
	f := newSignedCatalogFixture(t, 0, 0)
	root := f.root
	rev := strings.Repeat("a", 64)
	index := fmt.Sprintf(`{"format":1,"revision":%q,"max_game_package_bytes":134217728,"date":"2026-12-20","pages":1,"total":1}`, rev)
	page := fmt.Sprintf(`{"format":1,"revision":%q,"page":1,"games":[{"id":%q,"version":"0.1.1","size":100}]}`, rev, game)
	detail := fmt.Sprintf(`{"format":1,"revision":%q,"game":{"id":%q,"version":"0.1.1","size":100,"url":"https://ostapyrih.github.io/Arclet-Store/games/fixture.arc","build_sha512":%q,"sha512":%q,"review_id":%d}}`, rev, game, digest, strings.Repeat("c", 128), id)
	docs := map[string]string{"v1/index.json": index, "v1/" + rev + "/pages/1.json": page, "v1/" + rev + "/games/" + game + ".json": detail}
	return func(ctx context.Context, g string) (catalogGame, error) {
		return verifiedAchievementCatalog(ctx, g, root, func(_ context.Context, path string, limit int) ([]byte, error) {
			name := strings.TrimSuffix(path, ".sig")
			data, ok := docs[name]
			if !ok {
				return nil, errStoreNotFound
			}
			if name == path {
				return []byte(data), nil
			}
			suffix := f.certificate([]byte(data))
			if unsigned && strings.Contains(name, "/games/") {
				suffix[4] ^= 1
			}
			return suffix, nil
		})
	}
}

func TestAchievementReleasePublisherHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable migrated PostgreSQL")
	}
	t.Setenv("ARCLET_ENV", "production")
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
	account := func() (id int64, token, nick string) {
		t.Helper()
		nick, token = "AP"+secret(6), secret(32)
		if e := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); e != nil {
			t.Fatal(e)
		}
		do("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(token), id)
		return
	}
	owner, ownerToken, _ := account()
	player, playerToken, nick := account()
	game := "bind-" + secret(4)
	packageBytes := compatibilityFixture(true, func(b []byte) {
		clear(b[76:104])
		copy(b[76:104], game)
		le.PutUint32(b[36:], 257)
	})
	buildHash := fmt.Sprintf("%x", sha512.Sum512(packageBytes))
	do("INSERT INTO developer_projects(game,owner_id,title,sdk_manifest) VALUES($1,$2,'Fixture','{}')", game, owner)
	defer func() {
		do("DELETE FROM developer_achievement_publications WHERE project=$1", game)
		do("DELETE FROM developer_submissions WHERE project=$1", game)
		do("DELETE FROM developer_builds WHERE project=$1", game)
		do("DELETE FROM developer_projects WHERE game=$1", game)
		do("DELETE FROM achievements WHERE game=$1", game)
		do("DELETE FROM sessions WHERE account_id IN ($1,$2)", owner, player)
		do("DELETE FROM accounts WHERE id IN ($1,$2)", owner, player)
	}()
	do("INSERT INTO developer_cli_tokens(digest,account_id) VALUES($1,$2)", digest(ownerToken), owner)
	defer do("DELETE FROM developer_cli_tokens WHERE account_id=$1", owner)
	storageCalls := 0
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		storageCalls++
		if r.Method == "GET" && r.URL.Path == "/" {
			w.Write([]byte(`{"private":true}`))
			return
		}
		if r.Method == "PUT" && r.URL.Path == "/contents/builds/"+game+"/"+buildHash+".arc" {
			var object struct{ Content []byte }
			if e := json.NewDecoder(r.Body).Decode(&object); e != nil || !bytes.Equal(object.Content, packageBytes) {
				t.Error("wrong bytes reached storage", e)
			}
			w.WriteHeader(http.StatusCreated)
			return
		}
		t.Errorf("unexpected storage request %s %s", r.Method, r.URL.Path)
	}))
	defer store.Close()
	t.Setenv("ARCLET_TEST_SIGNING_SEED", strings.Repeat("32", 32))
	upload := developerBuildsWithStore(db, make(chan struct{}, 1), githubBuilds{api: store.URL, token: "synthetic", client: store.Client()})
	send := func(token, hash, decl string, want int) {
		t.Helper()
		document := []byte(fmt.Sprintf(`{"schema":1,"game":%q,"version":257,"sha512":%q,"achievements":%s}`, game, hash, decl))
		var frame [4]byte
		le.PutUint32(frame[:], uint32(len(document)))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/developer/builds/"+game, bytes.NewReader(append(append(frame[:], document...), packageBytes...)))
		req.SetPathValue("game", game)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", awardBuildContent)
		w := httptest.NewRecorder()
		upload.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("upload wanted %d: %d %s", want, w.Code, w.Body.String())
		}
	}
	const decl = `[{"id":"first","goal":1,"title":"First launch"},{"id":"surprise","goal":8,"title":"Surprise"}]`
	send(playerToken, buildHash, decl, 401)
	send(ownerToken, strings.Repeat("f", 128), decl, 422)
	if storageCalls != 0 {
		t.Fatal("unbound sidecar reached storage")
	}
	send(ownerToken, buildHash, decl, 200)
	send(ownerToken, buildHash, decl, 200)
	send(ownerToken, buildHash, "[]", 409)
	var inspected bool
	if err := db.QueryRow("SELECT package_inspection IS NOT NULL AND compatibility->>'sdk_version'=$3 FROM developer_builds WHERE project=$1 AND sha512=$2", game, buildHash, currentGameSDK).Scan(&inspected); err != nil || !inspected {
		t.Fatal("package inspection lost on framed upload", err)
	}
	var id int64
	if err = db.QueryRow(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
  VALUES($1,$2,'','','','','{}','published') RETURNING id`, game, buildHash).Scan(&id); err != nil {
		t.Fatal(err)
	}
	do("UPDATE developer_projects SET sdk_manifest='{\"achievements\":[{\"id\":\"other\",\"title\":\"Changed\",\"goal\":1}]}' WHERE game=$1", game)
	do(`INSERT INTO developer_achievement_drafts(project,code,name_en,name_uk,description_en,description_uk,secret,goal,icon,revision)
  VALUES($1,'surprise','Hidden cave','Схована печера','Spoiler','Спойлер',true,8,$2,2)`, game, pngFixture(t, 12, 12))
	do(`INSERT INTO achievements(account_id,game,code,title,goal,progress) VALUES
  ($1,$2,'surprise','Old spoiler',8,7),($1,$2,'first','First',1,1),($1,$2,'retired','Retired badge',1,1)`, player, game)

	route := http.NewServeMux()
	catalogOK := achievementCatalogFixture(t, game, buildHash, id, false)
	fetch := catalogOK
	base := "/api/v1/developer/achievement-publication/"
	publish := achievementPublication(db, func(ctx context.Context, game string) (catalogGame, error) { return fetch(ctx, game) })
	route.HandleFunc("GET "+base+"{game}", publish)
	route.HandleFunc("POST "+base+"{game}", publish)
	route.HandleFunc("GET "+base+"{game}/{code}/icon", publish)
	view := "/api/v1/id/game-achievements/"
	route.HandleFunc("GET "+view+"{game}", playerAchievementPresentation(db))
	route.HandleFunc("GET "+view+"{game}/{code}/icon", playerAchievementPresentation(db))
	route.Handle("POST /api/v1/id/{op}", identity(db, nil))
	device := secret(32)
	txn, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	var pair result
	if e = issue(t.Context(), txn, request{Device: device, Slot: 1}, player, &pair); e != nil {
		txn.Rollback()
		t.Fatal(e)
	}
	if e = txn.Commit(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		do("DELETE FROM sessions WHERE device=$1", digest(device))
		do("DELETE FROM profile_links WHERE device=$1", digest(device))
		do("DELETE FROM consoles WHERE device=$1", digest(device))
	}()
	call := func(method, path, token string, body any, code int) *httptest.ResponseRecorder {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		route.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, code, w.Body.String())
		}
		return w
	}
	path := base + game
	r := call("GET", path, ownerToken, nil, 200)
	if !strings.Contains(r.Body.String(), "First launch") || strings.Contains(r.Body.String(), "Changed") {
		t.Fatal("SDK draft replaced review snapshot")
	}
	intent := achievementPublishIntent{Digest: buildHash, ReviewID: id, DraftRevisions: map[string]int64{"surprise": 2}}
	call("POST", path, playerToken, intent, 404)
	t.Setenv("ARCLET_ENV", "development")
	call("POST", path, ownerToken, intent, 409)
	t.Setenv("ARCLET_ENV", "production")
	fetch = achievementCatalogFixture(t, game, strings.Repeat("b", 128), id, false)
	call("POST", path, ownerToken, intent, 409)
	fetch = achievementCatalogFixture(t, game, buildHash, id+1, false)
	call("POST", path, ownerToken, intent, 409)
	fetch = achievementCatalogFixture(t, game, buildHash, id, true)
	call("POST", path, ownerToken, intent, 503)
	fetch = catalogOK
	do("UPDATE developer_achievement_drafts SET goal=9 WHERE project=$1 AND code='surprise'", game)
	stale := achievementPublishIntent{Digest: buildHash, ReviewID: id, DraftRevisions: map[string]int64{}}
	if !strings.Contains(call("POST", path, ownerToken, stale, 409).Body.String(), "different goal") {
		t.Fatal("mismatched secret draft must not become public")
	}
	do("UPDATE developer_achievement_drafts SET goal=8 WHERE project=$1 AND code='surprise'", game)
	intent.DraftRevisions["surprise"] = 1
	call("POST", path, ownerToken, intent, 409)
	intent.DraftRevisions["surprise"] = 2
	call("POST", path, ownerToken, intent, 200)
	call("POST", path, ownerToken, intent, 409)
	noOp := intent
	noOp.Revision = 1
	do("UPDATE developer_achievement_drafts SET revision=3 WHERE project=$1 AND code='surprise'", game)
	noOp.DraftRevisions = map[string]int64{"surprise": 3}
	if w := call("POST", path, ownerToken, noOp, 409); !strings.Contains(w.Body.String(), "No changes to publish") {
		t.Fatal(w.Body.String())
	}
	if w := call("GET", path, ownerToken, nil, 200); !strings.Contains(w.Body.String(), `"can_publish":false`) {
		t.Fatal(w.Body.String())
	}

	adminView := call("GET", path, ownerToken, nil, 200)
	for _, expected := range []string{"Hidden cave", "description_en", "Spoiler", "has_icon"} {
		if !strings.Contains(adminView.Body.String(), expected) {
			t.Fatal("published metadata missing from owner response", adminView.Body.String())
		}
	}
	call("GET", path, playerToken, nil, 404)
	call("GET", path+"/surprise/icon", playerToken, nil, 404)
	icon := call("GET", path+"/surprise/icon", ownerToken, nil, 200)
	if icon.Header().Get("Content-Type") != "image/png" || !strings.Contains(icon.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("published icon is not marked private PNG")
	}
	call("GET", path+"/first/icon", ownerToken, nil, 404)
	r = call("GET", view+game, playerToken, nil, 200)
	for _, s := range []string{"surprise", "Hidden cave", "Spoiler", "progress\": 7", "has_icon\": true"} {
		if strings.Contains(r.Body.String(), s) {
			t.Fatal("locked secret leaked", r.Body.String())
		}
	}
	if !strings.Contains(r.Body.String(), `"earned":1`) || !strings.Contains(r.Body.String(), `"total":2`) || !strings.Contains(r.Body.String(), "secret") || !strings.Contains(r.Body.String(), "Retired badge") {
		t.Fatal("wrong progress view", r.Body.String())
	}
	call("GET", view+game+"/surprise/icon", playerToken, nil, 404)
	art := func(kind, token string, slot, want int) result {
		path := "/api/v1/id/award-art"
		r := call("POST", path, "", map[string]any{"device": device, "slot": slot, "token": token, "game": game, "code": "surprise", "operation": kind}, want)
		var out result
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if x := art("mono", pair.Token, 1, 200); x.Code != "hidden" || x.Value != "" {
		t.Fatal("locked secret leaked device artwork")
	}
	art("mono", pair.Token, 0, 401)
	art("mono", playerToken, 1, 401)
	profile := func(want bool) {
		t.Helper()
		var raw []byte
		var older bool
		if err := db.QueryRow(profileActivitySQL, player).Scan(&raw, &older); err != nil {
			t.Fatal(err)
		}
		var rows []struct {
			Total  int `json:"declared_count"`
			Earned int `json:"declared_earned"`
		}
		if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 || rows[0].Total != 2 || (rows[0].Earned == 2) != want || strings.Contains(string(raw), "Old spoiler") != want {
			t.Fatal("wrong private activity", string(raw), err)
		}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		var out result
		if err := listAwards(context.Background(), tx, player, 0, true, &out); err != nil {
			t.Fatal(err)
		}
		js, _ := json.Marshal(out)
		if strings.Contains(string(js), "Old spoiler") != want {
			t.Fatal("archive visibility", string(js))
		}
	}
	profile(false)
	do("UPDATE achievements SET goal=7 WHERE account_id=$1 AND game=$2 AND code='surprise'", player, game)
	profile(false)
	if strings.Contains(call("GET", view+game, playerToken, nil, 200).Body.String(), "Old spoiler") {
		t.Fatal("different goal disclosed a locked secret")
	}
	do("UPDATE achievements SET goal=8,progress=8 WHERE account_id=$1 AND game=$2 AND code='surprise'", player, game)
	profile(true)
	for kind, size := range map[string]int{"mono": 64, "color": 1024} {
		if x := art(kind, pair.Token, 1, 200); x.Code != "visible" || len(x.Value) != size {
			t.Fatal("wrong compact artwork", kind, len(x.Value))
		}
	}
	r = call("GET", view+game, playerToken, nil, 200)
	if !strings.Contains(r.Body.String(), "Hidden cave") {
		t.Fatal(r.Body.String())
	}
	if !strings.Contains(call("GET", view+game+"/surprise/icon", playerToken, nil, 200).Header().Get("Cache-Control"), "no-store") {
		t.Fatal("private icon may be cached")
	}
	do("SELECT profile_apply_history_baseline($1,$2,$3,'surprise')", player, nick, game)
	r = call("GET", view+game, playerToken, nil, 200)
	if strings.Contains(r.Body.String(), "Hidden cave") {
		t.Fatal("baseline-hidden award leaked", r.Body.String())
	}
	call("GET", view+game+"/surprise/icon", playerToken, nil, 404)
	profile(false)
	if x := art("color", pair.Token, 1, 200); x.Code != "hidden" || x.Value != "" {
		t.Fatal("baseline-hidden artwork leaked")
	}
	// A listing-only review must not retire the same released binary.
	do(`INSERT INTO developer_submissions(project,listing_only,title,description,title_en,description_en,assets,status)
  VALUES($1,true,'','','','','{}','published')`, game)
	call("GET", view+game, playerToken, nil, 200)
	// A fresh binary may not enter Store review with incomplete appearance;
	// signed reconciliation must use the review snapshot, not later edits.
	var next int64
	if err := db.QueryRow(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
      VALUES($1,$2,'','','','','{}','approved') RETURNING id`, game, buildHash).Scan(&next); err != nil {
		t.Fatal(err)
	}
	freeze := func() error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = freezeAchievementReview(t.Context(), tx, next, game); err != nil {
			return err
		}
		return tx.Commit()
	}
	for _, field := range []string{"missing icon", "missing description"} {
		if field == "missing description" {
			do(`INSERT INTO developer_achievement_drafts(project,code,name_en,name_uk,description_en,description_uk,secret,goal,icon,revision)
              VALUES($1,'first','First','Перше','','',false,1,$2,1)`, game, pngFixture(t, 12, 12))
		} else {
			do(`INSERT INTO developer_achievement_drafts(project,code,name_en,name_uk,description_en,description_uk,secret,goal,revision)
              VALUES($1,'first','First','Перше','Description','Опис',false,1,1)`, game)
		}
		var gate *achievementReviewIncomplete
		if err := freeze(); !errors.As(err, &gate) || gate.codes != "first" {
			t.Fatalf("%s: %v", field, err)
		}
		do("DELETE FROM developer_achievement_drafts WHERE project=$1 AND code='first'", game)
	}
	do(`INSERT INTO developer_achievement_drafts(project,code,name_en,name_uk,description_en,description_uk,secret,goal,icon,revision)
     VALUES($1,'first','First','Перше','Frozen description','',false,1,$2,1)`, game, pngFixture(t, 12, 12))
	if err := freeze(); err != nil {
		t.Fatal(err)
	}
	do("UPDATE developer_achievement_drafts SET description_en='Later draft' WHERE project=$1 AND code='first'", game)
	do("UPDATE developer_submissions SET workflow_run=$2,dispatch_at=now() WHERE id=$1", next, next)
	if err := markFixturePublication(t.Context(), db, catalogGame{ID: game, BuildHash: buildHash, ReviewID: next, Version: "0.1.1"}); err != nil {
		t.Fatal(err)
	}
	var desc string
	var mono, color int
	if err := db.QueryRow(`SELECT description_en,octet_length(icon_mono),octet_length(icon_color) FROM developer_published_achievement_presentation
      WHERE project=$1 AND code='first'`, game).Scan(&desc, &mono, &color); err != nil || desc != "Frozen description" || mono != 32 || color != 512 {
		t.Fatal(desc, mono, color, err)
	}

}
