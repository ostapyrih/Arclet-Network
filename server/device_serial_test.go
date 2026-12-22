package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const serialTestMAC = "246f28a1b2c3"
const serialTestOutput = "ARC-KFXQ-E3TM-J061"

func TestDeviceSerial(t *testing.T) {
	key, _ := hex.DecodeString(strings.Repeat("26", 32))
	for _, mac := range []string{serialTestMAC, strings.ToUpper(serialTestMAC)} {
		if got := deviceSerial(key, mac); got != serialTestOutput {
			t.Fatalf("want %q, got %q", serialTestOutput, got)
		}
	}
	for _, mac := range []string{"", "000000000000", "ffffffffffff", "256f28a1b2c3", "246f28a1b2c", "246f28a1b2c31", "24:6f:28:a1:b2:c3", "246f28z1b2c3"} {
		if got := deviceSerial(key, mac); got != "" {
			t.Fatalf("invalid input produced serial %q", got)
		}
	}
	for _, value := range []string{"", "short", strings.Repeat("zz", 32)} {
		t.Setenv("ARCLET_DEVICE_SERIAL_KEY", value)
		if got := deviceSerial(serialKey(), serialTestMAC); got != "" {
			t.Fatalf("invalid configuration produced serial %q", got)
		}
	}
}

func TestPrivateDeviceSerial(t *testing.T) {
	dsn := os.Getenv("ARCLET_LISTING_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARCLET_LISTING_TEST_DSN to a disposable migrated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	account := func(nick string) int64 {
		t.Helper()
		var id int64
		if err := tx.QueryRowContext(ctx, "INSERT INTO accounts(nick,salt,password_hash,recovery_hash) VALUES($1,'','','') RETURNING id", nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	owner, guest := account("SerialTestOwner"), account("SerialTestGuest")
	link := func(installation string, uid int64, slot int) string {
		t.Helper()
		token := secret(32)
		exec("INSERT INTO profile_links(device,slot,account_id) VALUES($1,$2,$3)", digest(installation), slot, uid)
		exec("INSERT INTO sessions(digest,account_id,device,slot,expires) VALUES($1,$2,$3,$4,now()+interval '1 hour')", digest(token), uid, digest(installation), slot)
		return token
	}
	installation := secret(32)
	exec("INSERT INTO consoles(device,owner_id) VALUES ($1,$2)", digest(installation), owner)
	ownerToken, guestToken := link(installation, owner, 0), link(installation, guest, 1)
	call := func(op string, in request) result {
		t.Helper()
		var out result
		if err := action(ctx, tx, op, in, &out); err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(bytes.ToLower(payload), []byte(serialTestMAC)) {
			t.Fatal("wire response leaked raw factory MAC")
		}
		return out
	}
	sync := func(installation, token string, slot int, op, mac string) result {
		t.Helper()
		return call("sync", request{Device: installation, Token: token, Slot: slot, Action: op, FactoryMAC: mac, Games: map[string]int64{}})
	}
	webSession := func(uid int64) string {
		t.Helper()
		token := secret(32)
		exec("INSERT INTO sessions(digest,account_id,expires) VALUES($1,$2,now()+interval '1 hour')", digest(token), uid)
		return token
	}
	webOwner, webGuest := webSession(owner), webSession(guest)
	checkDevices := func(token string, expected ...string) {
		t.Helper()
		out := call("devices", request{Token: token})
		var devices []map[string]any
		if err := json.Unmarshal(out.Devices, &devices); err != nil || len(devices) != len(expected) {
			t.Fatalf("bad device list (%v): %s", err, out.Devices)
		}
		for i, serial := range expected {
			got, present := devices[i]["serial"]
			if (serial != "" && got != serial) || (serial == "" && present) {
				t.Fatalf("want serial %q; got %v (key present=%v)", serial, got, present)
			}
		}
	}

	// The exact emulator target can only mark a linked console via its owner.
	checkEmulator := func(token string, want bool) {
		t.Helper()
		out := call("devices", request{Token: token})
		var devices []struct {
			Emulator *bool `json:"emulator"`
		}
		if err := json.Unmarshal(out.Devices, &devices); err != nil || len(devices) != 1 {
			t.Fatalf("bad device list (%v): %s", err, out.Devices)
		}
		got := devices[0].Emulator
		if (want && (got == nil || !*got)) || (!want && got != nil) {
			t.Fatalf("unexpected emulator metadata: %s", out.Devices)
		}
	}
	checkEmulator(webOwner, false)
	call("sync", request{Device: installation, Token: guestToken, Slot: 1, Board: "studio-s3", Games: map[string]int64{}})
	call("sync", request{Device: installation, Token: ownerToken, Slot: 0, Board: "kodeck", Games: map[string]int64{}})
	checkEmulator(webOwner, false)
	call("sync", request{Device: installation, Token: ownerToken, Slot: 0, Board: "studio-s3", Games: map[string]int64{}})
	checkEmulator(webOwner, true)
	checkEmulator(webGuest, true)

	// Only the owner's session on the console reports developer mode; only the owner's
	// site session revokes it, and turning the mode off and on does not undo that.
	checkDeveloper := func(want string) {
		t.Helper()
		var devices []struct{ Developer string }
		if out := call("devices", request{Token: webOwner}); json.Unmarshal(out.Devices, &devices) != nil || devices[0].Developer != want {
			t.Fatalf("want developer %q: %s", want, out.Devices)
		}
	}
	report := func(token string, slot int, on bool) {
		t.Helper()
		call("sync", request{Device: installation, Token: token, Slot: slot, DevMode: on, Games: map[string]int64{}})
	}
	var number int64
	if err := tx.QueryRowContext(ctx, "SELECT number FROM consoles WHERE device=$1", digest(installation)).Scan(&number); err != nil {
		t.Fatal(err)
	}
	refused := func(in request) {
		t.Helper()
		if err := action(ctx, tx, "console-developer", in, &result{}); err != errDenied {
			t.Fatalf("console-developer was not refused: %v", err)
		}
	}
	report(guestToken, 1, true)
	checkDeveloper("")
	report(ownerToken, 0, true)
	checkDeveloper("allowed")
	refused(request{Token: webGuest, Console: number, Action: "revoke"})
	refused(request{Token: ownerToken, Device: installation, Action: "allow"})
	call("console-developer", request{Token: webOwner, Console: number, Action: "revoke"})
	checkDeveloper("revoked")
	report(guestToken, 1, false)
	checkDeveloper("revoked")
	report(ownerToken, 0, false)
	checkDeveloper("")
	report(ownerToken, 0, true)
	checkDeveloper("revoked")
	call("console-developer", request{Token: webOwner, Console: number, Action: "allow"})
	checkDeveloper("allowed")

	t.Setenv("ARCLET_DEVICE_SERIAL_KEY", "")
	if sync(installation, ownerToken, 0, "home", serialTestMAC).NeedsFactorySerial {
		t.Fatal("disabled deployment requested a factory MAC")
	}
	checkDevices(webOwner, "")
	t.Setenv("ARCLET_DEVICE_SERIAL_KEY", strings.Repeat("26", 32))
	if sync(installation, guestToken, 1, "home", serialTestMAC).NeedsFactorySerial || sync(installation, ownerToken, 0, "", serialTestMAC).NeedsFactorySerial {
		t.Fatal("guest or background sync requested factory MAC")
	}
	checkDevices(webOwner, "")
	if !sync(installation, ownerToken, 0, "home", "").NeedsFactorySerial ||
		!sync(installation, ownerToken, 0, "home", "ffffffffffff").NeedsFactorySerial {
		t.Fatal("an owner with no valid serial should be asked on ordinary home sync")
	}
	if sync(installation, ownerToken, 0, "home", serialTestMAC).NeedsFactorySerial {
		t.Fatal("server requested a MAC after saving serial")
	}
	checkDevices(webOwner, serialTestOutput)
	checkDevices(webGuest, "")
	relink := func(mac string) (string, string) {
		t.Helper()
		relinked := secret(32)
		exec("INSERT INTO consoles(device,owner_id) VALUES ($1,$2)", digest(relinked), owner)
		token := link(relinked, owner, 0)
		sync(relinked, token, 0, "home", mac)
		return relinked, token
	}
	// The same console after a reset replaces its earlier installation and keeps the name.
	exec("UPDATE consoles SET name='Den' WHERE device=$1", digest(installation))
	exec("INSERT INTO commands(device,requester,game,operation,state) VALUES($1,$2,'snake','install','queued')", digest(installation), owner)
	gone := func(installation string) {
		t.Helper()
		var left int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM consoles WHERE device=$1)+(SELECT count(*) FROM sessions WHERE device=$1)
 +(SELECT count(*) FROM profile_links WHERE device=$1)+(SELECT count(*) FROM commands WHERE device=$1)`, digest(installation)).Scan(&left); err != nil || left != 0 {
			t.Fatalf("installation still has %d records (%v)", left, err)
		}
	}
	// Two emulators, or another owner's console, never merge.
	relink(strings.ToUpper(serialTestMAC))
	checkDevices(webOwner, serialTestOutput, serialTestOutput)
	exec("UPDATE consoles SET emulator=false WHERE owner_id=$1", owner)
	stranger := secret(32)
	exec("INSERT INTO consoles(device,owner_id) VALUES ($1,$2)", digest(stranger), guest)
	sync(stranger, link(stranger, guest, 0), 0, "home", serialTestMAC)
	checkDevices(webOwner, serialTestOutput, serialTestOutput)
	latest, latestToken := relink(serialTestMAC)
	gone(installation)
	checkDevices(webOwner, serialTestOutput)
	var name string
	if err := tx.QueryRowContext(ctx, "SELECT name FROM consoles WHERE device=$1", digest(latest)).Scan(&name); err != nil || name != "Den" {
		t.Fatalf("merged console is named %q (%v)", name, err)
	}
	// Two records that already share a serial merge on the next sync.
	twin := secret(32)
	exec("INSERT INTO consoles(device,owner_id,serial) VALUES ($1,$2,$3)", digest(twin), owner, serialTestOutput)
	link(twin, owner, 0)
	sync(latest, latestToken, 0, "", "")
	checkDevices(webOwner, serialTestOutput, serialTestOutput)
	sync(latest, latestToken, 0, "home", "")
	gone(twin)
	installation, ownerToken = latest, latestToken
	// A factory reset removes the console for every player, and may be repeated.
	call("reset", request{Device: stranger})
	call("reset", request{Device: stranger})
	gone(stranger)
	if err := action(ctx, tx, "reset", request{}, &result{}); err != errDenied {
		t.Fatalf("reset without a console: %v", err)
	}
	t.Setenv("ARCLET_DEVICE_SERIAL_KEY", strings.Repeat("27", 32))
	if sync(installation, ownerToken, 0, "home", "246f28a1b2c4").NeedsFactorySerial {
		t.Fatal("server requested replacement serial after key rotation")
	}
	checkDevices(webOwner, serialTestOutput)
	relink(serialTestMAC)
	rotated := deviceSerial(serialKey(), serialTestMAC)
	if rotated == serialTestOutput || rotated == "" {
		t.Fatal("a new installation must derive from the current key")
	}
	t.Setenv("ARCLET_DEVICE_SERIAL_KEY", "")
	checkDevices(webOwner, serialTestOutput, rotated)
}
