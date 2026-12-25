package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAdminSite(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("set ARCLET_ISOLATED_SERVICES=1 for the isolated PostgreSQL suite")
	}
	db := isolatedLoopbackBuildDB(t)
	site := identityWithBuildStorage(db, nil, nil, githubBuilds{})
	cookies := map[string]string{}
	ids := map[string]int64{}
	for _, nick := range []string{"Boss", "Second", "Reader", "Player"} {
		var id int64
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[nick], cookies[nick] = id, secret(32)
		if _, err := db.Exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(cookies[nick]), id); err != nil {
			t.Fatal(err)
		}
	}
	call := func(nick, op, body string, want int) (out result) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/id/"+op, strings.NewReader(body))
		req.SetPathValue("op", op)
		req.Header.Set("Content-Type", "application/json")
		if nick != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookies[nick]})
		}
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != want {
			t.Fatalf("%s %s %s: %d %s (%v)", nick, op, body, rec.Code, rec.Body, err)
		}
		return
	}
	adminActions := []string{"staff", "setRole", "log", "servers", "addServer", "removeServer"}
	reviewActions := []string{"queue", "changes", "approveListing", "publish", "publishListing"}

	if err := grantAdmin(t.Context(), db, "nobody-here"); !errors.Is(err, errStaffAccount) {
		t.Fatal(err)
	}
	if err := grantAdmin(t.Context(), db, "boss"); err != nil {
		t.Fatal(err)
	}
	for _, action := range append(adminActions, reviewActions...) {
		call("", "admin", `{"action":"`+action+`"}`, 401)
		call("Player", "admin", `{"action":"`+action+`","nick":"Player","text":"admin"}`, 401)
	}
	if call("Boss", "me", `{}`, 200).Role != adminRole || call("Player", "me", `{}`, 200).Role != "" {
		t.Fatal("the account does not say who is staff")
	}

	call("Boss", "admin", `{"action":"setRole","nick":"Boss","text":""}`, 409)
	call("Boss", "admin", `{"action":"setRole","nick":"Boss","text":"reviewer"}`, 409)
	call("Boss", "admin", `{"action":"setRole","nick":"Reader","text":"owner"}`, 409)
	call("Boss", "admin", `{"action":"setRole","nick":"missing","text":"reviewer"}`, 404)
	call("Boss", "admin", `{"action":"setRole","nick":"reader","text":"reviewer"}`, 200)
	call("Boss", "admin", `{"action":"setRole","nick":"reader","text":"reviewer"}`, 200) // no second entry
	call("Boss", "admin", `{"action":"setRole","nick":"Second","text":"admin"}`, 200)
	for _, action := range adminActions {
		call("Reader", "admin", `{"action":"`+action+`","nick":"Reader","text":"admin"}`, 401)
	}

	hash := strings.Repeat("a", 128)
	for _, query := range []string{
		`INSERT INTO developer_projects(game,owner_id,title,title_en,genre) VALUES('demo',(SELECT id FROM accounts WHERE nick='Player'),'','Demo','puzzle')`,
		`INSERT INTO developer_builds(project,sha512,version,bytes,architectures) VALUES('demo','` + hash + `',256,99,'ESP32')`,
		`INSERT INTO developer_submissions(project,sha512,listing_only,title,description,title_en,description_en,assets,genre)
		 VALUES('demo',NULL,true,'','','Demo','','{}','puzzle')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	var queue []struct {
		ID   int64
		Nick string
	}
	if err := json.Unmarshal(call("Reader", "admin", `{"action":"queue"}`, 200).Admin, &queue); err != nil || len(queue) != 1 || queue[0].Nick != "Player" {
		t.Fatal(queue, err)
	}
	call("Player", "developer", `{"action":"queue"}`, 401)
	call("Reader", "developer", `{"action":"queue"}`, 401) // the review queue has one address
	call("Reader", "admin", `{"action":"changes","job":1,"detail":" "}`, 409)
	call("Reader", "admin", `{"action":"changes","job":1,"detail":"Add a second screenshot"}`, 200)
	call("Reader", "admin", `{"action":"changes","job":1,"detail":"Again"}`, 409)

	var entries []struct{ Actor, Action, Target, Detail string }
	if err := json.Unmarshal(call("Second", "admin", `{"action":"log"}`, 200).Admin, &entries); err != nil {
		t.Fatal(err)
	}
	want := []struct{ Actor, Action, Target, Detail string }{
		{"Reader", "changes", "demo", "Add a second screenshot"},
		{"Boss", "setRole", "Second", "admin"},
		{"Boss", "setRole", "Reader", "reviewer"},
		{"", "setRole", "Boss", "admin"},
	}
	if len(entries) != len(want) {
		t.Fatalf("%+v", entries)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Fatalf("log %d: %+v", i, entries[i])
		}
	}

	call("Second", "admin", `{"action":"setRole","nick":"Boss","text":""}`, 200)
	call("Boss", "admin", `{"action":"staff"}`, 401)
	call("Second", "admin", `{"action":"setRole","nick":"Second","text":""}`, 409)
	var people []struct {
		Nick, Role string
		Self       bool
	}
	if err := json.Unmarshal(call("Second", "admin", `{"action":"staff"}`, 200).Admin, &people); err != nil || len(people) != 2 ||
		people[0].Nick != "Second" || !people[0].Self || people[1].Role != reviewerRole {
		t.Fatalf("%+v %v", people, err)
	}
}
