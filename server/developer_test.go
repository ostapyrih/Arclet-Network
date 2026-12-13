package main

import "testing"

func TestInspectDeveloperPackage(t *testing.T) {
	const header = 28
	const manifest = 256
	const table = header + manifest
	const body = table + 2*32
	blob := make([]byte, body+4+8+72)
	copy(blob, "ACL0")
	le.PutUint16(blob[6:], header)
	le.PutUint32(blob[8:], header)
	le.PutUint32(blob[12:], manifest)
	le.PutUint32(blob[16:], table)
	le.PutUint32(blob[20:], 2)
	copy(blob[header:], "ARCM")
	le.PutUint16(blob[header+6:], manifest)
	le.PutUint32(blob[header+8:], 0x010203)
	copy(blob[header+48:], "a-game")
	blob[table] = 2
	le.PutUint32(blob[table+8:], body)
	le.PutUint32(blob[table+12:], 4)
	blob[table+32] = 128
	le.PutUint32(blob[table+40:], body+4)
	le.PutUint32(blob[table+44:], 8)
	copy(blob[body+4:], "\x00asm\x01\x00\x00\x00")
	copy(blob[body+12:], "ARSG")

	pkg, err := inspectDeveloperPackage("a-game", blob)
	if err != nil || pkg.version != 0x010203 || pkg.arches != "ESP32-S3 + WASM" {
		t.Fatalf("valid package rejected: %#v %v", pkg, err)
	}
	if _, err := inspectDeveloperPackage("other-game", blob); err == nil {
		t.Fatal("accepted a package for another Game ID")
	}
	if _, err := inspectDeveloperPackage("a-game", blob[:body+9]); err == nil {
		t.Fatal("accepted truncated WASM")
	}
	le.PutUint32(blob[table-4:], 1)
	if _, err := inspectDeveloperPackage("a-game", blob); err == nil {
		t.Fatal("accepted a privileged system application")
	}
}
