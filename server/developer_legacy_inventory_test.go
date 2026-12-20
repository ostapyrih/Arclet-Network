package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"

	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLegacyBuildInventoryOnlyAcceptsReadOnlyArguments(t *testing.T) {
	for _, args := range [][]string{{"--apply"}, {"--limit", "0"}, {"--limit", "26"}, {"--after", "invalid!"}, {"unexpected"}} {
		if err := legacyBuildInventoryCommand(t.Context(), nil, io.Discard, io.Discard, args); err == nil {
			t.Fatalf("accepted malformed or mutating command: %v", args)
		}
	}
	if err := legacyBuildInventoryCommand(t.Context(), nil, io.Discard, io.Discard, []string{"--help"}); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyBuildInventoryCLI(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_STORAGE") != "1" {
		t.Skip("requires disposable local PostgreSQL")
	}
	db, dsn := isolatedLoopbackDSN(t)
	execSQL := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	if known := (githubBuilds{}).nativeUploadMaxBytes(); known != legacyBuildFloor {
		t.Fatalf("test expected current provider to match exclusive lower legacy bound: %d", known)
	}
	const size = legacyBuildFloor + 1
	h := sha512.New()
	buf := bytes.Repeat([]byte{'a'}, largeBuildChunk)
	for remaining := size; remaining > 0; remaining -= min(remaining, largeBuildChunk) {
		h.Write(buf[:min(remaining, largeBuildChunk)])
	}
	digest := hex.EncodeToString(h.Sum(nil))
	execSQL(`INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES('archive_owner','a','b','c')`)
	for _, game := range []string{"a-valid", "b-partial", "c-damaged", "d-missing", "e-small-archive", "f-working-normal", "g-bad-hash"} {
		execSQL(`INSERT INTO developer_projects(game,owner_id,title) SELECT $1,id,$1 FROM accounts WHERE nick='archive_owner'`, game)
		count, hash := size, digest
		if game == "e-small-archive" || game == "f-working-normal" {
			count = 1
		}
		if game == "g-bad-hash" {
			hash = strings.Repeat("Z", 128)
		}
		execSQL(`INSERT INTO developer_builds(project,sha512,bytes,version,architectures)
 VALUES($1,$2,$3,1,'xtensa')`, game, hash, count)
	}
	for _, game := range []string{"a-valid", "b-partial", "c-damaged"} {
		execSQL(`INSERT INTO developer_large_build_chunks(project,sha512,part,data)
 SELECT $1,$2,i,convert_to(repeat(CASE WHEN $1='c-damaged' AND i=400 THEN 'b' ELSE 'a' END,
   LEAST($4::int,$3::int-i*$4::int)), 'UTF8')
 FROM generate_series(0,($3::int-1)/$4::int) i
 WHERE $1!='b-partial' OR i!=2`, game, digest, size, largeBuildChunk)
	}
	execSQL(`INSERT INTO developer_large_build_chunks(project,sha512,part,data)
 VALUES('e-small-archive',$1,0,'a')`, digest)
	execSQL(`INSERT INTO developer_submissions(project,sha512,title,description,title_en,description_en,assets,status)
 VALUES('a-valid',$1,'test','','','','{}','approved')`, digest)

	binary := filepath.Join(t.TempDir(), "arclet")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build packaged entry point: %v: %s", err, output)
	}
	var calls atomic.Int32
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(500)
	}))
	defer github.Close()
	run := func(args ...string) legacyBuildInventoryPage {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"legacy-builds-inventory"}, args...)...)
		cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "HTTPS_PROXY=" + github.URL,
			"DEVELOPER_BUILD_REPO=fixture/never-used", "DEVELOPER_BUILD_TOKEN=fixture"}
		for _, field := range strings.Fields(dsn) {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				t.Fatal("unexpected disposable DSN format")
			}
			if key == "dbname" {
				key = "database"
			}
			cmd.Env = append(cmd.Env, "PG"+strings.ToUpper(key)+"="+value)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("inventory failed: %v: %s", err, out)
		}
		var page legacyBuildInventoryPage
		if err := json.Unmarshal(out, &page); err != nil {
			t.Fatalf("malformed inventory: %v: %s", err, out)
		}
		if page.Mode != "dry-run" || page.Provider != "github-contents" || page.ProviderMaxBytes != githubFileLimit || page.HistoryMinBytes != size {
			t.Fatalf("unexpected report header: %+v", page)
		}
		return page
	}
	page := run("--limit", "2")
	if len(page.Items) != 2 || page.NextCursor == "" || page.Items[0].Game != "a-valid" || page.Items[0].Hash != digest ||
		page.Items[0].Bytes != size || page.Items[0].Status != "verified_over_provider_limit" || page.Items[1].Status != "corrupt_legacy_chunks" {
		t.Fatalf("unexpected first report page: %+v", page)
	}
	page = run("--limit", "3", "--after", page.NextCursor)
	if len(page.Items) != 3 || page.NextCursor == "" || page.Items[0].Game != "c-damaged" || page.Items[0].Status != "corrupt_legacy_chunks" ||
		page.Items[1].Status != "missing_legacy_chunks" || page.Items[2].Status != "invalid_legacy_metadata" {
		t.Fatalf("unexpected continuation report: %+v", page)
	}
	page = run("--after", page.NextCursor)
	if len(page.Items) != 1 || page.NextCursor != "" || page.Items[0].Game != "g-bad-hash" || page.Items[0].Status != "invalid_legacy_metadata" {
		t.Fatalf("unexpected last report page: %+v", page)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("read-only inventory attempted %d outgoing requests", n)
	}
	var metadata, parts int
	var status string
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM developer_builds),
 (SELECT count(*) FROM developer_large_build_chunks), (SELECT status FROM developer_submissions)`).Scan(&metadata, &parts, &status); err != nil {
		t.Fatal(err)
	}
	if metadata != 7 || parts != 3*((size-1)/largeBuildChunk+1) || status != "approved" {
		t.Fatalf("inventory modified live state: %d builds, %d parts, review %q", metadata, parts, status)
	}
}
