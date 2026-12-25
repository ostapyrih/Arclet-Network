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
	"path/filepath"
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
	run(`INSERT INTO arclet_game_cloud.cd_collections(environment,game,name,kind,schema_version,access_rules)
 VALUES('development',$1,'storage','files',1,$2::jsonb)`, game, rules)
	exp := time.Now().Add(time.Minute)
	dir := t.TempDir()
	blobs, e := clouddata.OpenBlobs(dir)
	if e != nil {
		t.Fatal(e)
	}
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
	}, func(_ context.Context, r io.Reader) error { _, err := io.Copy(io.Discard, r); return err }, blobs)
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
	// Contents that an earlier version kept in the database move to the directory.
	stored := func() []string {
		t.Helper()
		found, e := filepath.Glob(filepath.Join(dir, "*", rev))
		if e != nil {
			t.Fatal(e)
		}
		return found
	}
	if len(stored()) != 1 {
		t.Fatal("contents are not in the directory")
	}
	if e = os.Remove(stored()[0]); e != nil {
		t.Fatal(e)
	}
	requestFile("GET", "files-fixture", "", nil, 422)
	run("INSERT INTO arclet_game_cloud.cd_local_blocks(revision,ordinal,payload) VALUES($1,1,'lo'),($1,0,'hel')", rev)
	if e = blobs.Import(t.Context(), db); e != nil {
		t.Fatal(e)
	}
	if got := requestFile("GET", "files-fixture", "", nil, 200).Body.String(); got != "hello" {
		t.Fatal(got)
	}
	// Cleanup keeps files with a row and moves the others to the trash.
	old := time.Now().Add(-48 * time.Hour)
	sweep := func(want string) {
		t.Helper()
		if e := os.Chtimes(stored()[0], old, old); e != nil {
			t.Fatal(e)
		}
		if e := blobs.Sweep(t.Context(), db); e != nil {
			t.Fatal(e)
		}
		if got := stored(); len(got) != 1 || (filepath.Base(filepath.Dir(got[0])) == "trash") != (want == "trash") {
			t.Fatal(want, got)
		}
	}
	sweep("kept")
	requestFile("DELETE", "files-fixture", rev, nil, 204)
	sweep("trash")
	requestFile("GET", "files-fixture", "", nil, 404)
}
