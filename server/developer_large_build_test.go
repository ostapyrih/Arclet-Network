//go:build linux

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func TestStageNativeBuildExactBounds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	f, n, digest, clean, err := stageBuild(strings.NewReader("abcd"), -1, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := sha512.Sum512([]byte("abcd"))
	if n != 4 || digest != hex.EncodeToString(want[:]) {
		t.Fatalf("bad staged metadata: %d %q", n, digest)
	}
	got, err := io.ReadAll(f)
	if err != nil || string(got) != "abcd" {
		t.Fatalf("stage content: %q, %v", got, err)
	}
	clean()
	for _, tc := range []struct {
		actual   string
		declared int64
	}{
		{"abcde", -1}, {"abc", 9}, {"abc", 4}, {"", -1},
	} {
		f, _, _, clean, err := stageBuild(strings.NewReader(tc.actual), tc.declared, 4)
		clean()
		if f != nil || err == nil {
			t.Fatalf("invalid input accepted: %+v", tc)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("stage file leaked: %v / %v", entries, err)
	}
}

func largeARCFixture(t *testing.T, path string, size int64) (nameHash string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	body := compatibilityFixture(false, nil)[:compatTestEnd]
	body[fxTable+3] = 3 // Native code plus file-backed (XIP2) resources
	const trailerSize = 200
	databytes := uint32(size - compatTestEnd - trailerSize)
	le.PutUint32(body[fxTable+16:], databytes)
	xip := make([]byte, 16)
	copy(xip, "XIP2")
	ramOffset := databytes &^ 15
	le.PutUint32(xip[4:], ramOffset) // writable data ends where it begins here
	le.PutUint32(xip[8:], ramOffset-16)
	le.PutUint32(xip[12:], ramOffset)
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{27}, 32))
	pub := key.Public().(ed25519.PublicKey)
	cert := make([]byte, 128)
	copy(cert, "ARCC")
	copy(cert[8:], pub)
	for at, data := range map[int64][]byte{
		0: append(body, xip...), size - trailerSize: cert,
		int64(largeBuildChunk): []byte("first resource sentinel"),
		size - 4096:            []byte("last resource sentinel"),
	} {
		if _, err := f.WriteAt(data, at); err != nil {
			t.Fatal(err)
		}
	}
	read, unmap, err := mapStagedBuild(f, size)
	if err != nil {
		t.Fatal(err)
	}
	defer unmap()
	sig := ed25519.Sign(key, read[:size-72])
	tail := append(append([]byte("ARSG"), pub[:4]...), sig...)
	if _, err := f.WriteAt(tail, size-72); err != nil {
		t.Fatal(err)
	}
	h := sha512.New()
	if n, err := io.Copy(h, f); n != size || err != nil {
		t.Fatalf("wrong fixture size %d: %v", n, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Build a pre-change snapshot for legacy-read tests. Production no longer
// inserts database payloads; the obsolete table remains readable only.
func seedHistoricalArchive(t *testing.T, db *sql.DB, game, path, hash string) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	blob, unmap, err := mapStagedBuild(file, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	defer unmap()
	pkg, err := inspectNewBuildUpload(game, blob)
	if err != nil {
		t.Fatal(err)
	}
	compatibility, err := json.Marshal(pkg.compatibility)
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := json.Marshal(pkg.inspection)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO developer_builds(project,sha512,version,bytes,architectures,policy,compatibility,package_inspection)
 VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb)`, game, hash, pkg.version, st.Size(), pkg.arches, pkg.policy, string(compatibility), string(inspection)); err != nil {
		t.Fatal(err)
	}
	for off, part := 0, 0; off < len(blob); off, part = off+largeBuildChunk, part+1 {
		if _, err = tx.Exec(`INSERT INTO developer_large_build_chunks(project,sha512,part,data) VALUES($1,$2,$3,$4)`, game, hash, part, blob[off:min(off+largeBuildChunk, len(blob))]); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
