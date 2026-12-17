package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

func verifyPrimaryFilesStorage(t *testing.T, db *sql.DB, game string) {
	t.Helper()
	run := func(query string, args ...any) {
		t.Helper()
		if _, e := db.Exec(query, args...); e != nil {
			t.Fatal(e)
		}
	}
	migr, e := os.ReadFile("../migrations/048_game_cloud_files_storage.sql")
	if e != nil {
		t.Fatal(e)
	}
	run(string(migr))
	const rules = `{"version":1,"read":"isOwner","create":"isOwner","update":"isOwner","delete":"isOwner","validate":{"file":{"maxBytes":16,"contentTypes":["text/plain"]}}}`
	run(`INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit,access_rules)
 VALUES('development',$1,'storage','files',1,8,4194304,64,$2::jsonb)`, game, rules)
	exp := time.Now().Add(time.Minute)
	h, e := clouddata.NewGameCloudAPI(db, func(_ context.Context, _ *sql.Tx, token string) (clouddata.Launch, error) {
		a := clouddata.Scope{Environment: "development", Game: game, BuildSHA512: strings.Repeat("a", 128), Version: 1, AccountID: 1, Device: "fixture", Expires: exp, CanFiles: true}
		switch token {
		case "files-fixture":
		case "other-player":
			a.AccountID = 2
		case "database-fixture":
			a.CanDatabase, a.CanFiles = true, false
		default:
			return clouddata.Launch{}, clouddata.ErrDenied
		}
		return clouddata.Launch{Scope: a, Channel: "developer"}, nil
	}, func(_ context.Context, r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
	if e != nil {
		t.Fatal(e)
	}
	path := "/api/v1/cloud-data/files/storage/file1"
	requestFile := func(method, token, revision string, body []byte, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if revision != "" {
			req.Header.Set("Arclet-Schema", "1")
			req.Header.Set("Arclet-Revision", revision)
		}
		if method == http.MethodPut {
			hash := sha256.Sum256(body)
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("Arclet-Sha256", hex.EncodeToString(hash[:]))
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != code {
			t.Fatalf("%s %s: %d != %d %s", method, token, out.Code, code, out.Body.String())
		}
		return out
	}
	requestFile("PUT", "database-fixture", "0", []byte("hello"), 403)
	requestFile("PUT", "files-fixture", "0", []byte(strings.Repeat("x", 17)), 400)
	requestFile("PUT", "files-fixture", "0", []byte{0, 1, 2, 3}, 400)
	saved := requestFile("PUT", "files-fixture", "0", []byte("hello"), 204)
	rev := saved.Header().Get("Arclet-Revision")
	if rev == "" {
		t.Fatal("missing revision")
	}
	requestFile("GET", "other-player", "", nil, 404)
	loaded := requestFile("GET", "files-fixture", "", nil, 200)
	if fmt.Sprint(loaded.Body.String(), ":", loaded.Header().Get("Content-Type")) != "hello:application/octet-stream" {
		t.Fatal("wrong file payload")
	}
	requestFile("DELETE", "files-fixture", rev, nil, 204)
	requestFile("GET", "files-fixture", "", nil, 404)
}
