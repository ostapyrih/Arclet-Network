package main

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A temporary private loopback-only DB, never a DSN from the environment.
func isolatedLoopbackBuildDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _ := isolatedLoopbackDSN(t)
	return db
}

func isolatedLoopbackDSN(t *testing.T) (*sql.DB, string) {
	t.Helper()
	return isolatedLoopbackDSNWithMigrations(t, "../migrations")
}

func isolatedLoopbackDSNWithMigrations(t *testing.T, migrations string) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	portLease, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(portLease.Addr().String())
	portLease.Close()
	if err != nil {
		t.Fatal(err)
	}
	const user = "arclet_storage_fixture"
	pg := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		if b, e := cmd.CombinedOutput(); e != nil {
			log, _ := os.ReadFile(filepath.Join(dir, "fixture.log"))
			t.Fatalf("%s: %v: %s %s", name, e, b, log)
		}
	}
	pw := secret(32)
	pf := filepath.Join(t.TempDir(), "pg-pass")
	if err := os.WriteFile(pf, []byte(pw+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pg("initdb", "-D", dir, "--no-locale", "-E", "UTF8", "-A", "scram-sha-256", "--pwfile="+pf, "-U", user)
	pg("pg_ctl", "-D", dir, "-l", filepath.Join(dir, "fixture.log"), "-o", "-h 127.0.0.1 -p "+port+" -k ''", "-w", "start")
	t.Cleanup(func() { pg("pg_ctl", "-D", dir, "-m", "fast", "-w", "stop") })
	dsn := "host=127.0.0.1 port=" + port + " user=" + user + " password=" + pw + " dbname=postgres sslmode=disable"
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var actual string
	if err = db.QueryRow("SHOW data_directory").Scan(&actual); err != nil || actual != dir {
		t.Fatal("not our isolated local database", err)
	}
	if err = migrateFrom(context.Background(), db, migrations); err != nil {
		t.Fatal(err)
	}
	return db, dsn
}

func TestConsoleStorageCompanionHTTP(t *testing.T) {
	if os.Getenv("ARCLET_ISOLATED_STORAGE") != "1" {
		t.Skip("requires local PostgreSQL and python3")
	}
	db := isolatedLoopbackBuildDB(t)
	// Companion requires only identity endpoints, not externally connected services.
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil, nil))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	test := exec.Command("python3", "../tests/companion.py")
	test.Env = append(os.Environ(), "API_PORT="+u.Port())
	if b, e := test.CombinedOutput(); e != nil {
		t.Fatalf("real companion HTTP fixture: %v: %s", e, b)
	}
}
