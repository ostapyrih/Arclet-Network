package clouddata

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Only our newly initialized cluster, with a loopback-only random port and a fresh SCRAM password.
func disposable(t *testing.T) *sql.DB {
	t.Helper()
	if os.Getenv("ARCLET_ISOLATED_SERVICES") != "1" {
		t.Skip("opt in to disposable PostgreSQL")
	}
	for _, v := range os.Environ() {
		if key, _, _ := strings.Cut(v, "="); strings.HasPrefix(key, "PG") {
			t.Setenv(key, "")
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(root, 0700))
	dir := filepath.Join(root, "cluster")
	pg := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		if b, e := cmd.CombinedOutput(); e != nil {
			log, _ := os.ReadFile(filepath.Join(root, "db.log"))
			t.Log(string(log))
			t.Fatalf("%s failed: %v: %s", name, e, b)
		}
	}
	pw := rand.Text()
	pwfile := filepath.Join(root, "tmp-pass")
	must(t, os.WriteFile(pwfile, []byte(pw+"\n"), 0600))
	pg("initdb", "-D", dir, "--no-locale", "-E", "UTF8", "-A", "scram-sha-256", "--pwfile="+pwfile, "-U", "cd_fixture")
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	must(t, l.Close())
	pg("pg_ctl", "-D", dir, "-l", filepath.Join(root, "db.log"), "-o", "-h 127.0.0.1 -k '' -p "+port, "-w", "start")
	t.Cleanup(func() { pg("pg_ctl", "-D", dir, "-m", "fast", "-w", "stop") })
	db, err := sql.Open("postgres", "host=127.0.0.1 port="+port+" dbname=postgres user=cd_fixture sslmode=disable password="+pw)
	must(t, err)
	t.Cleanup(func() { db.Close() })
	var check string
	must(t, db.QueryRow("SHOW data_directory").Scan(&check))
	if check != dir {
		t.Fatal("not our local cluster")
	}
	schema, err := os.ReadFile("local.sql")
	must(t, err)
	_, err = db.Exec(string(schema))
	must(t, err)
	_, err = db.Exec(`INSERT INTO arclet_cloud_data.cd_collections(environment,game,name,kind,schema_version,read_acl,write_acl,owner_limit,byte_limit,item_limit)
 SELECT e,g,n,k,1,r,w,lim,b,cap FROM (VALUES('development'),('production')) env(e)
 CROSS JOIN (VALUES('garden'),('pond')) projects(g)
 CROSS JOIN (VALUES ('inventory','database','owner','owner',32,65536,64),('card','database','public','owner',2,128,3),
 ('credits','database','owner','server',2,128,2),('ledger','database','server','server',2,128,2),
 ('images','files','owner','owner',2,1048576,3), ('gallery','files','public','owner',2,32,4))
 cfg(n,k,r,w,lim,b,cap)`)
	must(t, err)
	return db
}

// One directory for all clients of a test, like one server.
var blobDirs sync.Map

func testBlobs(t *testing.T) *Blobs {
	t.Helper()
	dir, ok := blobDirs.Load(t.Name())
	if !ok {
		dir = t.TempDir()
		blobDirs.Store(t.Name(), dir)
	}
	b, err := OpenBlobs(dir.(string))
	must(t, err)
	return b
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func want(t *testing.T, err, expected error) {
	t.Helper()
	if !errors.Is(err, expected) {
		t.Fatalf("got %v, want %v", err, expected)
	}
}
func scope() Scope {
	return Scope{Game: "garden", Environment: "development", AccountID: 1, Device: "synthetic", Version: 256, BuildSHA512: strings.Repeat("a", 128), Expires: time.Now().Add(time.Hour), CanDatabase: true, CanFiles: true}
}
func client(t *testing.T, db *sql.DB, a Scope) *Store {
	t.Helper()
	s, err := NewLocal(db, a.Environment, func(context.Context) (Scope, error) { return a, nil }, func(_ context.Context, r io.Reader) error { _, e := io.Copy(io.Discard, r); return e }, testBlobs(t))
	must(t, err)
	return s
}

func TestResolverBoundary(t *testing.T) {
	a := scope()
	for _, bad := range []func(*Scope){
		func(a *Scope) { a.Device = "" }, func(a *Scope) { a.Server = true }, func(a *Scope) { a.Game = "" }, func(a *Scope) { a.AccountID = 0 }, func(a *Scope) { a.Environment = "production" }, func(a *Scope) { a.BuildSHA512 = "" }, func(a *Scope) { a.Expires = time.Now() }, func(a *Scope) { a.CanDatabase = false },
	} {
		v := a
		bad(&v)
		s, err := NewLocal(&sql.DB{}, "development", func(context.Context) (Scope, error) { return v, nil }, nil, nil)
		must(t, err)
		_, err = s.authorize(t.Context(), Database)
		want(t, err, ErrDenied)
	}
}

func TestLocal(t *testing.T) {
	ctx := t.Context()
	db := disposable(t)
	a := scope()
	s := client(t, db, a)
	b := a
	b.AccountID = 2
	other := client(t, db, b)
	server := a
	server.Server = true
	server.Device = ""
	trusted := client(t, db, server)
	create := Condition{1, 0}
	doc := []byte(`{"qty":2}`)
	t.Run("Database", func(t *testing.T) {
		k := Key{Database, "inventory", "seed", 1}
		rev, e := s.Put(ctx, k, create, doc)
		must(t, e)
		_, e = s.Put(ctx, k, create, doc)
		want(t, e, ErrConflict)
		_, e = s.Put(ctx, k, Condition{2, rev}, doc)
		want(t, e, ErrConflict)
		_, _, e = other.Get(ctx, k)
		want(t, e, ErrDenied)
		_, e = other.List(ctx, k)
		want(t, e, ErrDenied)
		_, e = other.Put(ctx, k, Condition{1, rev}, doc)
		want(t, e, ErrDenied)
		// Game versions share records, but projects and deployments never do.
		for _, edit := range []func(*Scope){func(v *Scope) { v.Game = "pond" }, func(v *Scope) { v.Environment = "production"; v.BuildSHA512 = "" }} {
			v := a
			edit(&v)
			x := client(t, db, v)
			_, _, e = x.Get(ctx, k)
			want(t, e, ErrMissing)
			_, e = x.Put(ctx, k, create, []byte(`{"qty":0}`))
			must(t, e)
		}
		v := a
		v.Version++
		v.BuildSHA512 = strings.Repeat("b", 128)
		m, p, e := client(t, db, v).Get(ctx, k)
		must(t, e)
		if m.Revision != rev || m.Schema != 1 || string(p) != `{"qty": 2}` {
			t.Fatal(m, string(p))
		}
		if _, e = s.Put(ctx, k, Condition{1, rev}, []byte(`[]`)); !errors.Is(e, ErrInvalid) {
			t.Fatal(e)
		}
		_, e = s.Put(ctx, k, Condition{1, rev}, bytes.Repeat([]byte("X"), maxDocument+1))
		want(t, e, ErrInvalid)
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range 2 {
			wg.Go(func() { _, e := s.Put(ctx, k, Condition{1, rev}, doc); errs <- e })
		}
		wg.Wait()
		x, y := <-errs, <-errs
		if x != nil {
			x, y = y, x
		}
		must(t, x)
		want(t, y, ErrConflict)
		want(t, s.Delete(ctx, k, Condition{1, rev}), ErrConflict)
		m, _, e = s.Get(ctx, k)
		must(t, e)
		must(t, s.Delete(ctx, k, Condition{1, m.Revision}))
		rev2, e := s.Put(ctx, k, create, doc)
		must(t, e)
		if rev2 == m.Revision {
			t.Fatal("ABA")
		}
		for i := range 17 {
			k.Name = fmt.Sprintf("extra%02d", i)
			_, e = s.Put(ctx, k, create, doc)
			must(t, e)
		}
		k.Name = ""
		page, e := s.List(ctx, k)
		must(t, e)
		if len(page) != pageSize {
			t.Fatal(page)
		}
		k.Name = page[len(page)-1].Name
		page, e = s.List(ctx, k)
		must(t, e)
		if len(page) != 2 {
			t.Fatal(page)
		}
	})
	t.Run("Policy", func(t *testing.T) {
		k := Key{Database, "credits", "p", 1}
		_, e := s.Put(ctx, k, create, doc)
		want(t, e, ErrDenied)
		_, e = trusted.Put(ctx, k, create, doc)
		must(t, e)
		_, _, e = s.Get(ctx, k)
		must(t, e)
		k.Collection = "ledger"
		_, e = trusted.Put(ctx, k, create, doc)
		must(t, e)
		_, _, e = s.Get(ctx, k)
		want(t, e, ErrDenied)
		k.Collection = "card"
		rev, e := s.Put(ctx, k, create, doc)
		must(t, e)
		_, _, e = other.Get(ctx, k)
		must(t, e)
		want(t, other.Delete(ctx, k, Condition{1, rev}), ErrDenied)
		k.Name = "b"
		_, e = s.Put(ctx, k, create, doc)
		must(t, e)
		k.Name = "c"
		_, e = s.Put(ctx, k, create, doc)
		want(t, e, ErrQuota)
		k.Owner = 2
		_, e = other.Put(ctx, k, create, doc)
		must(t, e)
		k.Name = "d"
		_, e = other.Put(ctx, k, create, doc)
		want(t, e, ErrQuota)
	})
	t.Run("FileStorage", func(t *testing.T) {
		k := Key{Files, "images", "first", 1}
		payload := bytes.Repeat([]byte("a"), 2*blockSize+7)
		h := sha256.Sum256(payload)
		rev, e := s.Upload(ctx, k, create, len(payload), h, bytes.NewReader(payload))
		must(t, e)
		replace := Condition{1, rev}
		_, e = other.Download(ctx, k, io.Discard)
		want(t, e, ErrDenied)
		_, e = s.Upload(ctx, k, create, len(payload), h, bytes.NewReader(payload))
		want(t, e, ErrConflict)
		for _, src := range [][]byte{payload[1:], append(bytes.Clone(payload), 1), bytes.Repeat([]byte("b"), len(payload))} {
			_, e = s.Upload(ctx, k, replace, len(payload), h, bytes.NewReader(src))
			want(t, e, ErrQuarantine)
		}
		rejected := client(t, db, a)
		rejected.inspect = func(context.Context, io.Reader) error { return ErrDenied }
		_, e = rejected.Upload(ctx, k, replace, len(payload), h, bytes.NewReader(payload))
		want(t, e, ErrQuarantine)
		revoked := client(t, db, a)
		revoked.inspect = func(context.Context, io.Reader) error {
			revoked.resolve = func(context.Context) (Scope, error) { return Scope{}, ErrDenied }
			return nil
		}
		_, e = revoked.Upload(ctx, k, replace, len(payload), h, bytes.NewReader(payload))
		want(t, e, ErrDenied)
		var out boundedWriter
		m, e := s.Download(ctx, k, &out)
		must(t, e)
		if m.Revision != rev || !bytes.Equal(out.Bytes(), payload) {
			t.Fatal("old version not preserved")
		}
		v := a
		v.Environment = "production"
		_, e = client(t, db, v).Download(ctx, k, io.Discard)
		want(t, e, ErrMissing)
		_, e = s.Upload(ctx, k, replace, maxFile+1, h, bytes.NewReader(payload))
		want(t, e, ErrInvalid)
		k.Name = "second"
		_, e = s.Upload(ctx, k, create, maxFile, h, bytes.NewReader(payload))
		want(t, e, ErrQuota)
		k.Name = "first"
		rev, e = s.Upload(ctx, k, replace, 1, sha256.Sum256([]byte("a")), bytes.NewReader([]byte("a")))
		must(t, e)
		must(t, s.Delete(ctx, k, Condition{1, rev}))
		k.Collection = "gallery"
		_, e = s.Upload(ctx, k, create, 1, sha256.Sum256([]byte("a")), bytes.NewReader([]byte("a")))
		must(t, e)
		_, e = other.Download(ctx, k, io.Discard)
		must(t, e)
	})
}

type boundedWriter struct{ bytes.Buffer }

func (w *boundedWriter) Write(b []byte) (int, error) {
	if len(b) > blockSize {
		return 0, ErrQuota
	}
	return w.Buffer.Write(b)
}

func TestDocumentBounds(t *testing.T) {
	for _, d := range []string{"", "3", "null", "true", "[]", `{"value":1e65535}`, `{"value":1e-500}`, `{"a":` + strings.Repeat("[", 32) + "0" + strings.Repeat("]", 32) + "}"} {
		if validDocument([]byte(d)) {
			t.Fatal(d)
		}
	}
	if !validDocument([]byte(`{"nested":[{"string":"test","value":-1.23e2}]}`)) {
		t.Fatal("valid document rejected")
	}
}
