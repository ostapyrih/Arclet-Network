package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// An ABI 1.0 package (Arclet os/abi-1.0.md): header, the 356-byte manifest at 28, one
// ESP32-S3 segment at fxTable, four bytes of code. Offsets below are into the package.
const (
	fxManifest     = 28
	fxTable        = fxManifest + abiManifestBytes
	fxCode         = fxTable + 32
	compatTestEnd  = fxCode + 4
	fxSDK          = fxManifest + 16 // 3 x u16
	fxMinOS        = fxManifest + 22 // 3 bytes
	fxFloor        = fxManifest + 25 // 3 bytes
	fxPanels       = fxManifest + 28
	fxCount        = fxManifest + abiInterfaceCountAt
	fxPermits      = fxManifest + abiPermissionsAt
	fxInterfaces   = fxManifest + abiInterfacesAt
	fxHosts        = fxManifest + abiHostsAt
	fxSegmentMinor = fxTable + 6
)

func setVersion3(b []byte, at int, major, minor, patch byte) {
	b[at], b[at+1], b[at+2] = major, minor, patch
}

// addInterface lists an interface in the manifest (required or optional, version 1.0).
func addInterface(b []byte, id uint16, required bool) {
	n := int(b[fxCount])
	if required {
		id |= abiRequired
	}
	le.PutUint16(b[fxInterfaces+4*n:], id)
	le.PutUint16(b[fxInterfaces+4*n+2:], 0x100)
	b[fxCount]++
}

func compatibilityFixture(certified bool, mutate func([]byte)) []byte {
	b := make([]byte, compatTestEnd)
	copy(b, "ACL0")
	le.PutUint16(b[4:], abiPackageFormat)
	le.PutUint16(b[6:], fxManifest)
	le.PutUint32(b[8:], fxManifest)
	le.PutUint32(b[12:], abiManifestBytes)
	le.PutUint32(b[16:], fxTable)
	le.PutUint32(b[20:], 1)
	m := b[fxManifest:]
	copy(m, "ARCM")
	le.PutUint16(m[4:], abiPackageFormat)
	le.PutUint16(m[6:], abiManifestBytes)
	le.PutUint32(m[8:], 0x010000)
	le.PutUint16(b[fxSDK+2:], 2)
	le.PutUint16(b[fxSDK+4:], 11) // SDK 0.2.11
	setVersion3(b, fxMinOS, 0, 2, 1)
	setVersion3(b, fxFloor, 0, 2, 0)
	b[fxPanels], b[fxPanels+1] = 3, 1
	le.PutUint16(m[30:], 128)
	le.PutUint16(m[32:], 64)
	addInterface(b, 1, true) // core
	addInterface(b, 3, true) // gfx
	copy(m[abiIDAt:], "test-game")
	b[fxTable] = 2 // ESP32-S3
	le.PutUint16(b[fxTable+4:], 1)
	le.PutUint32(b[fxTable+8:], fxCode)
	le.PutUint32(b[fxTable+12:], 4)
	if mutate != nil {
		mutate(b)
	}
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{27}, 32))
	pub := key.Public().(ed25519.PublicKey)
	if certified {
		cert := make([]byte, 128)
		copy(cert, "ARCC")
		copy(cert[8:], pub)
		b = append(b, cert...)
	}
	sig := ed25519.Sign(key, b)
	b = append(b, []byte("ARSG")...)
	b = append(b, pub[:4]...)
	return append(b, sig...)
}

func TestBuildCompatibilityUpload(t *testing.T) {
	fixture := compatibilityFixture(true, nil)
	pkg, err := inspectBuiltPackageForTest("test-game", fixture)
	if err != nil {
		t.Fatal(err)
	}
	c := pkg.compatibility
	if c.SDKVersion != currentGameSDK || c.MinSystem != "0.2.1" || c.Floor != "0.2.0" || len(c.Permissions) != 0 ||
		c.Manifest != hex.EncodeToString(fixture[fxManifest:fxTable]) {
		t.Fatalf("unexpected immutable report %+v", c)
	}
	if pkg.arches != "ESP32-S3" {
		t.Fatalf("arches %q", pkg.arches)
	}
	cases := []struct {
		name, want string
		blob       []byte
	}{
		{"missing signer", "signature envelope", fixture[:compatTestEnd]},
		{"trailing byte", "signature envelope", append(bytes.Clone(fixture), 0)},
		{"pre-release format", "pre-release Arclet ABI", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[4:], 0) })},
		{"pre-release ABI", "pre-release Arclet ABI", compatibilityFixture(false, func(b []byte) {
			le.PutUint16(b[fxTable+4:], 0)
			le.PutUint16(b[fxSegmentMinor:], 3)
		})},
		{"wrong current ABI", "Arclet ABI 1.1 is not 1.0", compatibilityFixture(true, func(b []byte) {
			le.PutUint16(b[fxSegmentMinor:], 1)
		})},
		{"unknown required interface", "Unsupported required Arclet interface", compatibilityFixture(true, func(b []byte) {
			addInterface(b, 17, true)
		})},
		{"minimum", "minimum Arclet OS", compatibilityFixture(false, func(b []byte) { setVersion3(b, fxMinOS, 0, 0, 0) })},
		{"minimum below floor", "minimum Arclet OS", compatibilityFixture(false, func(b []byte) { setVersion3(b, fxMinOS, 0, 1, 99) })},
		{"SDK", "pinned SDK version", compatibilityFixture(false, func(b []byte) { clear(b[fxSDK : fxSDK+6]) })},
		{"unsupported SDK", "Unsupported pinned SDK version", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[fxSDK+4:], 99) })},
		{"low floor", "compatibility floor is too low", compatibilityFixture(false, func(b []byte) {
			setVersion3(b, fxFloor, 0, 1, 54)
		})},
		{"unknown permission", "Unknown permission", compatibilityFixture(false, func(b []byte) { le.PutUint32(b[fxPermits:], 8) })},
	}
	sig := bytes.Clone(fixture)
	sig[len(sig)-1] ^= 1
	cases = append(cases, struct {
		name, want string
		blob       []byte
	}{"tampered certified signature", "signature does not match", sig})
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := inspectBuiltPackageForTest("test-game", tt.blob)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v; wanted %q", err, tt.want)
			}
		})
	}
}

func TestBuildCompatibilityPermissions(t *testing.T) {
	b := compatibilityFixture(true, func(b []byte) { le.PutUint32(b[fxPermits:], 7) })
	p, err := inspectBuiltPackageForTest("test-game", b)
	if err != nil || strings.Join(p.compatibility.Permissions, ",") != "net,cloud-database,cloud-files" ||
		!p.compatibility.permits("cloud-files") {
		t.Fatalf("%+v %v", p.compatibility, err)
	}
}

// Optional byte-for-byte cross-check for a real Arclet SDK output.
func TestSignedSDKCompatibilityFixture(t *testing.T) {
	path := os.Getenv("ARCLET_COMPAT_FIXTURE")
	if path == "" {
		t.Skip("set ARCLET_COMPAT_FIXTURE to a dev-signed SDK 0.2.0 jumper .arc")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := inspectBuiltPackageForTest("jumper", blob)
	if err != nil || pkg.compatibility == nil || pkg.compatibility.SDKVersion != currentGameSDK {
		t.Fatalf("real SDK artifact did not satisfy upload contract: %+v %v", pkg, err)
	}
}
