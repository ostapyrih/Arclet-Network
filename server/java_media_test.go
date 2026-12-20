package main

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func javaMediaFixture(tag byte) []byte {
	// J2PK v1 with one raw AJ2I block, deterministic suite ID and valid CRC.
	p := make([]byte, 128+4+104)
	copy(p, "J2PK")
	le.PutUint32(p[4:], 1)
	le.PutUint32(p[8:], uint32(len(p)))
	le.PutUint32(p[12:], 1)
	copy(p[16:], "AJSL")
	le.PutUint32(p[20:], 1)
	le.PutUint32(p[24:], 104)
	copy(p[32:], "Private Java")
	le.PutUint32(p[116:], 1)
	p[127] = tag
	le.PutUint32(p[128:], 104)
	copy(p[132:], "AJ2I")
	le.PutUint32(p[136:], 1)
	le.PutUint32(p[140:], 104)
	le.PutUint32(p[28:], crc32.ChecksumIEEE(p[132:]))
	return p
}

func TestPrivateJavaMediaHTTP(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable migrated PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	type user struct {
		id            int64
		cookie, token string
	}
	account := func() user {
		t.Helper()
		u := user{cookie: secret(32), token: secret(32)}
		if err := db.QueryRow("INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", "JM"+secret(7)).Scan(&u.id); err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(u.cookie), u.id)
		return u
	}
	owner, guest, outsider := account(), account(), account()
	device := secret(32)
	d := digest(device)
	var console int64
	if err := db.QueryRow("INSERT INTO consoles(device,owner_id) VALUES($1,$2) RETURNING number", d, owner.id).Scan(&console); err != nil {
		t.Fatal(err)
	}
	defer func() {
		exec("DELETE FROM commands WHERE device=$1", d)
		exec("DELETE FROM sessions WHERE account_id IN ($1,$2,$3)", owner.id, guest.id, outsider.id)
		exec("DELETE FROM profile_links WHERE device=$1", d)
		exec("DELETE FROM consoles WHERE device=$1", d)
		exec("DELETE FROM accounts WHERE id IN ($1,$2,$3)", owner.id, guest.id, outsider.id)
	}()
	for i, u := range []user{owner, guest} {
		exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,$2,$3)", d, i, u.id)
		exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,$2,$3,$4,now()+interval '1 hour')", digest(u.token), u.id, d, i)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/id/{op}", identity(db, nil))
	mux.HandleFunc("GET /api/v1/id/java-cover", javaCoverHTTP(db))
	requestHTTP := func(method, path, content, cookie string, body []byte, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/id/"+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", content)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d != %d (%s)", path, rec.Code, want, rec.Body)
		}
		return rec
	}
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 12, 10))); err != nil {
		t.Fatal(err)
	}
	cover := append(imageBytes.Bytes(), []byte("PRIVATE_METADATA")...)
	icon := bytes.Repeat([]byte{0x9a}, 256)
	pkg, raw := javaMediaFixture(1), javaMediaFixture(2)
	game, legacy := suite(pkg), suite(raw)
	if game == "" || legacy == "" || game == legacy {
		t.Fatal("invalid J2P fixture")
	}
	upload := func(cookie string, pkg, icon, cover []byte, want int) {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		for _, f := range []struct {
			name string
			data []byte
		}{{"package", pkg}, {"icon", icon}, {"cover", cover}} {
			if f.data != nil {
				part, err := writer.CreateFormFile(f.name, f.name+".bin")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = part.Write(f.data); err != nil {
					t.Fatal(err)
				}
			}
		}
		writer.Close()
		requestHTTP(http.MethodPost, fmt.Sprintf("import?console=%d", console), writer.FormDataContentType(), cookie, body.Bytes(), want)
	}
	var oversized bytes.Buffer
	if err := png.Encode(&oversized, image.NewGray(image.Rect(0, 0, 513, 10))); err != nil {
		t.Fatal(err)
	}
	upload(owner.cookie, pkg, icon, oversized.Bytes(), 422)
	upload(owner.cookie, pkg, icon[:255], cover, 422)
	upload(owner.cookie, pkg[:24], icon, cover, 409)
	upload(guest.cookie, pkg, icon, cover, 401)
	upload(outsider.cookie, pkg, icon, cover, 401)
	upload(owner.cookie, pkg, icon, cover, 200)
	coverPath := fmt.Sprintf("java-cover?console=%d&game=%s", console, game)
	requestHTTP(http.MethodGet, coverPath, "", owner.cookie, nil, 404)
	type obj = map[string]any
	fw := func(u user, op string, slot int, f obj, want int) []byte {
		t.Helper()
		f["device"], f["token"], f["slot"] = device, u.token, slot
		body, _ := json.Marshal(f)
		return requestHTTP(http.MethodPost, op, "application/json", "", body, want).Body.Bytes()
	}
	games := map[string]int{}
	syncResponse := func(u user, slot int, cap bool, f obj) json.RawMessage {
		t.Helper()
		f["games"] = games
		path := "sync?java=1"
		if cap {
			path += "&javaicon=1"
		}
		b := fw(u, path, slot, f, 200)
		var out struct{ Command json.RawMessage }
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out.Command
	}
	if cmd := syncResponse(guest, 1, true, obj{}); string(cmd) != "{}" {
		t.Fatalf("guest saw owner import: %s", cmd)
	}
	old := syncResponse(owner, 0, false, obj{})
	if !bytes.Contains(old, []byte(game)) || bytes.Contains(old, []byte(`"icon"`)) {
		t.Fatalf("legacy protocol changed: %s", old)
	}
	var command struct {
		ID              int64
		Game, Icon      string
		Format, Runtime string
	}
	cur := syncResponse(owner, 0, true, obj{})
	if err := json.Unmarshal(cur, &command); err != nil || command.ID < 1 || command.Game != game || command.Format != "j2p" || command.Runtime != "j2me" ||
		command.Icon != base64.StdEncoding.EncodeToString(icon) || bytes.Contains(cur, []byte("cover")) {
		t.Fatalf("bad icon wire: %s (%v)", cur, err)
	}
	if b := fw(owner, "package", 0, obj{"job": command.ID}, 200); !bytes.Equal(b, pkg) {
		t.Fatal("firmware package was modified")
	}
	games[game] = 1
	_ = syncResponse(owner, 0, true, obj{"job": command.ID, "outcome": "done"})
	for _, cookie := range []string{guest.cookie, outsider.cookie} {
		requestHTTP(http.MethodGet, coverPath, "", cookie, nil, 404)
	}
	requestHTTP(http.MethodGet, coverPath, "", "", nil, 401)
	got := requestHTTP(http.MethodGet, coverPath, "", owner.cookie, nil, 200)
	meta, format, err := image.DecodeConfig(bytes.NewReader(got.Body.Bytes()))
	if err != nil || got.Header().Get("Content-Type") != "image/jpeg" || format != "jpeg" || meta.Width != 12 || meta.Height != 10 ||
		bytes.Contains(got.Body.Bytes(), []byte("PRIVATE_METADATA")) {
		t.Fatal("cover not sanitized")
	}
	devices := func(u user) []byte {
		return requestHTTP(http.MethodPost, "devices", "application/json", u.cookie, []byte("{}"), 200).Body.Bytes()
	}
	if data := devices(owner); !bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(icon))) || !bytes.Contains(data, []byte(`"cover":true`)) {
		t.Fatalf("owner artwork missing: %s", data)
	}
	if data := devices(guest); bytes.Contains(data, []byte("java_media")) {
		t.Fatalf("guest artwork leaked: %s", data)
	}
	var empty bool
	if err := db.QueryRow("SELECT package IS NULL AND java_icon IS NULL AND java_cover IS NULL FROM commands WHERE id=$1", command.ID).Scan(&empty); err != nil || !empty {
		t.Fatalf("terminal job retained media: %v", err)
	}
	requestHTTP(http.MethodPost, fmt.Sprintf("import?console=%d", console), "application/octet-stream", guest.cookie, raw, 200)
	var plain struct {
		ID    int64
		State string
	}
	data := devices(guest)
	if !bytes.Contains(data, []byte(legacy)) || !strings.Contains(string(data), `"state":"pending"`) {
		t.Fatalf("guest raw import no longer pending: %s", data)
	}
	if err := db.QueryRow("SELECT id,state FROM commands WHERE device=$1 AND game=$2", d, legacy).Scan(&plain.ID, &plain.State); err != nil || plain.State != "pending" {
		t.Fatal("guest raw import transition")
	}
	body, _ := json.Marshal(obj{"console": console, "job": plain.ID})
	requestHTTP(http.MethodPost, "accept", "application/json", owner.cookie, body, 200)
	if cmd := syncResponse(owner, 0, true, obj{}); !bytes.Contains(cmd, []byte(legacy)) || bytes.Contains(cmd, []byte(`"icon"`)) {
		t.Fatalf("plain guest import no longer works: %s", cmd)
	}
	if b := fw(owner, "package", 0, obj{"job": plain.ID}, 200); !bytes.Equal(b, raw) {
		t.Fatal("plain J2P bytes changed")
	}
	// A persisted mismatched pair cannot be treated as Java. Test a rolling
	// deploy afterward: both labels absent preserves the strict legacy path.
	if _, err := db.Exec("UPDATE commands SET import_format=NULL WHERE id=$1", plain.ID); err == nil {
		t.Fatal("partial pair accepted by schema")
	}
	exec("UPDATE commands SET import_runtime='wrong' WHERE id=$1", plain.ID)
	fw(owner, "package", 0, obj{"job": plain.ID}, 401)
	if cmd := syncResponse(owner, 0, true, obj{}); string(cmd) != "{}" {
		t.Fatalf("mismatched runtime claimed: %s", cmd)
	}
	exec("UPDATE commands SET import_format=NULL,import_runtime=NULL WHERE id=$1", plain.ID)
	if cmd := syncResponse(owner, 0, true, obj{}); !bytes.Contains(cmd, []byte(legacy)) ||
		bytes.Contains(cmd, []byte(`"format"`)) || bytes.Contains(cmd, []byte(`"runtime"`)) {
		t.Fatalf("untyped legacy job changed: %s", cmd)
	}
	exec("UPDATE commands SET package=$2 WHERE id=$1", plain.ID, raw[:32])
	fw(owner, "package", 0, obj{"job": plain.ID}, 409)
	exec("UPDATE commands SET package=$2 WHERE id=$1", plain.ID, raw)
	if b := fw(owner, "package", 0, obj{"job": plain.ID}, 200); !bytes.Equal(b, raw) {
		t.Fatal("validated legacy payload changed")
	}
	games[legacy] = 1
	_ = syncResponse(owner, 0, true, obj{"job": plain.ID, "outcome": "done"})
	// A temporary guest inventory snapshot may hide artwork, but must not
	// permanently delete the owner's stored media.
	games = map[string]int{}
	_ = syncResponse(guest, 1, true, obj{})
	games = map[string]int{game: 1, legacy: 1}
	_ = syncResponse(owner, 0, true, obj{})
	requestHTTP(http.MethodGet, coverPath, "", owner.cookie, nil, 200)

	games = map[string]int{}
	_ = syncResponse(owner, 0, true, obj{})
	requestHTTP(http.MethodGet, coverPath, "", owner.cookie, nil, 404)
	if err := db.QueryRow("SELECT NOT EXISTS(SELECT FROM java_private_media WHERE device=$1)", d).Scan(&empty); err != nil || !empty {
		t.Fatalf("removed build retained media: %v", err)
	}
}
