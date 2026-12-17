package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Called only from the opt-in paired-device fixture with a disposable DB.
// No bridge to the other environment, even for an account with the same ID.
func cloudDevFixture(t *testing.T, auth http.Handler, db, control *sql.DB, origin string, signer ed25519.PrivateKey, now time.Time, game, hash string, v int) (http.Handler, devCredentialConfig) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	install := func(d *sql.DB) error {
		tx, e := d.Begin()
		if e != nil {
			return e
		}
		defer tx.Rollback()
		for _, path := range []string{"internal/clouddata/local.sql", "../schema/development_cloud_data.sql"} {
			raw, e := os.ReadFile(path)
			must(e)
			if _, e = tx.Exec(string(raw)); e != nil {
				return e
			}
		}
		return tx.Commit()
	}
	if install(control) == nil {
		t.Fatal("cloud schema accepted control DB")
	}
	var clean bool
	must(control.QueryRow("SELECT to_regnamespace('arclet_cloud_data') IS NULL").Scan(&clean))
	if !clean {
		t.Fatal("control schema changed")
	}
	key := devTrustedKey{Public: signer.Public().(ed25519.PublicKey), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	cfg := devCredentialConfig{DB: db, Issuer: origin, Audience: origin, Keys: map[string]devTrustedKey{"Fixture_Live": key}, Authority: devSQLAuthority{DB: db}, singleDevOrigin: true}
	// Only small, valid PNGs in this test policy. Not a general content scanner.
	inspect := func(ctx context.Context, r io.Reader) error {
		raw, e := io.ReadAll(r)
		if e != nil {
			return e
		}
		c, e := png.DecodeConfig(bytes.NewReader(raw))
		if e != nil || c.Width > 64 || c.Height > 64 {
			return errDenied
		}
		if _, e = png.Decode(bytes.NewReader(raw)); e != nil {
			return errDenied
		}
		// Simulate a real permission change during quarantine of the second image.
		if c.Width == 2 {
			_, e = db.ExecContext(ctx, "UPDATE arclet_cloud_data.dev_access SET can_files=false")
		}
		return e
	}
	blocked := func(c devCredentialConfig) {
		t.Helper()
		if h, e := developmentCloudHandler(t.Context(), c, inspect); e == nil || h != nil {
			t.Fatal("incomplete configuration accepted")
		}
	}
	t.Setenv(devFilesFlag, "1")
	t.Setenv(devCloudFlag, "1")
	blocked(cfg)
	must(install(db))
	t.Setenv(devFilesFlag, "0")
	t.Setenv(devCloudFlag, "0")
	blocked(cfg)
	t.Setenv(devFilesFlag, "1")
	t.Setenv(devCloudFlag, "1")
	t.Setenv("ARCLET_ENV", "production")
	blocked(cfg)
	t.Setenv("ARCLET_ENV", "development")
	other := cfg
	other.Authority = devSQLAuthority{DB: control}
	blocked(other)
	other = cfg
	other.Authority = &syntheticRights{}
	blocked(other)
	_, err := db.Exec(`INSERT INTO arclet_cloud_data.cd_collections(environment,game,name,kind,schema_version,owner_limit,byte_limit,item_limit)
 VALUES ('development',$1,'inventory','database',1,1,4096,2),
 ('development',$1,'images','files',1,1,4096,2)`, game)
	must(err)
	// Right project and digest, wrong version: grant no access.
	_, err = db.Exec(`INSERT INTO arclet_cloud_data.dev_access(game,version,sha512,can_database,can_files)
 VALUES($1,$2,$3,true,true)`, game, v+1, hash)
	must(err)
	api, err := developmentCloudHandler(t.Context(), cfg, inspect)
	must(err)
	mux := http.NewServeMux()
	mux.Handle("/", auth)
	mux.Handle("/api/v1/cloud-data/", api)
	return mux, cfg
}

func checkDevelopmentCloudData(t *testing.T, srv *httptest.Server, cfg devCredentialConfig, session, lease string) func(string, int) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db := cfg.DB
	exec := func(q string) { t.Helper(); _, err := db.Exec(q); must(err) }
	const doc = "database/inventory/slot1"
	const file = "files/images/thumbnail"
	send := func(token, path, rev string, body []byte, want int) ([]byte, string) {
		t.Helper()
		method := "GET"
		if rev != "" {
			method = "PUT"
		}
		r, err := http.NewRequestWithContext(t.Context(), method, srv.URL+"/api/v1/cloud-data/"+path, bytes.NewReader(body))
		must(err)
		r.Header.Set("Authorization", "Bearer "+token)
		if rev != "" {
			r.Header.Set("Arclet-Schema", "1")
			r.Header.Set("Arclet-Revision", rev)
			r.Header.Set("Content-Type", "application/json")
			if strings.HasPrefix(path, "files/") {
				r.Header.Set("Content-Type", "application/octet-stream")
				r.Header.Set("Arclet-SHA256", fmt.Sprintf("%x", sha256.Sum256(body)))
			}
		}
		res, err := srv.Client().Do(r)
		must(err)
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		must(err)
		if res.StatusCode != want {
			t.Fatalf("Cloud Data %s %s: got %d expected %d", method, path, res.StatusCode, want)
		}
		return got, res.Header.Get("Arclet-Revision")
	}
	send(session, doc, "", nil, 403)
	send(lease, doc, "", nil, 403)
	exec("UPDATE arclet_cloud_data.dev_access SET version=version-1,can_files=false")
	send(lease, file, "", nil, 403)
	send(lease, doc, "0", []byte(`{"qty":5}`), 204)
	send(lease, doc, "0", []byte("{}"), 409)
	quota := func(code string) {
		t.Helper()
		got, _ := send(lease, "database/inventory/slot2", "0", []byte("{}"), 429)
		if !strings.Contains(string(got), code) {
			t.Fatalf("expected %s, got %s", code, got)
		}
	}
	quota("quota_owner")
	exec("UPDATE arclet_cloud_data.cd_collections SET item_limit=1 WHERE kind='database'")
	quota("quota_items")
	exec("UPDATE arclet_cloud_data.cd_collections SET byte_limit=10 WHERE kind='database'")
	quota("quota_bytes")
	exec("UPDATE arclet_cloud_data.cd_collections SET byte_limit=4096, item_limit=2 WHERE kind='database'")
	// A concurrent editor cannot revoke any row between the final check and commit.
	tx, err := db.BeginTx(t.Context(), nil)
	must(err)
	defer tx.Rollback()
	_, err = cfg.verifyDevCloudLaunch(t.Context(), tx, lease)
	must(err)
	for _, table := range []string{"development_service_credentials", "development_service_bindings", "sessions", "profile_links", "developer_projects", "developer_testers", "developer_builds", "development_modules", "session_policy", "arclet_cloud_data.dev_access"} {
		_, err = db.Exec("SELECT FROM " + table + " FOR UPDATE NOWAIT")
		state, ok := err.(interface{ SQLState() string })
		if !ok || state.SQLState() != "55P03" {
			t.Fatalf("missing shared revocation lock for %s: %v", table, err)
		}
	}
	must(tx.Rollback())
	t.Log("verified conflicting mutations blocked on all ten required Development authorization tables through commit")
	exec("UPDATE arclet_cloud_data.dev_access SET can_database=false,can_files=true")
	send(lease, doc, "", nil, 403)
	send(lease, file, "0", []byte("not an image"), 422)
	pngBytes := func(w int) []byte {
		var b bytes.Buffer
		must(png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, 1))))
		return b.Bytes()
	}
	original := pngBytes(1)
	_, rev := send(lease, file, "0", original, 204)
	if rev == "" {
		t.Fatal("missing file revision")
	}
	send(lease, file, rev, pngBytes(2), 403)
	exec("UPDATE arclet_cloud_data.dev_access SET can_database=true,can_files=true")
	check := func(token string, want int) {
		t.Helper()
		data, _ := send(token, doc, "", nil, want)
		raw, seen := send(token, file, "", nil, want)
		if want == 200 && (string(data) != `{"qty": 5}` || !bytes.Equal(raw, original) || seen != rev) {
			t.Fatal("data mismatch")
		}
	}
	check(lease, 200)
	t.Setenv(devFilesFlag, "0")
	t.Setenv(devCloudFlag, "0")
	check(lease, 403)
	t.Setenv(devFilesFlag, "1")
	t.Setenv(devCloudFlag, "1")
	t.Setenv("ARCLET_ENV", "production")
	check(lease, 403)
	t.Setenv("ARCLET_ENV", "development")
	pin := os.Getenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY")
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", secret(32))
	check(lease, 403)
	t.Setenv("ARCLET_DEVELOPMENT_TEST_PUBLIC_KEY", pin)
	check(lease, 200)
	t.Log("Cloud Data: a paired Dev tester used real delegate/exchange over TLS; project+digest+version and Database/Files checked independently, stale revision, quota and invalid content rejected, revocation during upload preserved original; no legacy or Store fallback")
	return check
}
