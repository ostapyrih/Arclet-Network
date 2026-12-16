package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"os"
	"strings"
	"testing"
)

const compatTestEnd = 320

func compatibilityFixture(certified bool, mutate func([]byte)) []byte {
	b := make([]byte, compatTestEnd+compatibilityBytes)
	copy(b, "ACL0")
	le.PutUint16(b[6:], 28)
	le.PutUint32(b[8:], 28)
	le.PutUint32(b[12:], 256)
	le.PutUint32(b[16:], 284)
	le.PutUint32(b[20:], 1)
	copy(b[28:], "ARCM")
	le.PutUint16(b[34:], 256)
	le.PutUint32(b[36:], 0x010000)
	b[40], b[41], b[42], b[43] = 1, 3, 2, 4
	le.PutUint32(b[44:], 1<<4)
	le.PutUint32(b[48:], 1<<4|1<<5)
	le.PutUint32(b[52:], 1<<0)
	le.PutUint32(b[56:], 1<<0|1<<1)
	copy(b[76:], "test-game")
	b[284] = 2
	le.PutUint16(b[290:], 1)
	le.PutUint32(b[292:], 316)
	le.PutUint32(b[296:], 4)
	copy(b[320:], "ACMP")
	le.PutUint16(b[324:], 1)
	le.PutUint16(b[326:], 60)
	le.PutUint16(b[328:], 0)
	le.PutUint16(b[330:], 1)
	le.PutUint16(b[332:], 2)
	le.PutUint16(b[336:], 1)
	le.PutUint16(b[338:], 37)
	le.PutUint16(b[342:], 1)
	le.PutUint16(b[344:], 36)
	le.PutUint16(b[346:], 1)
	if mutate != nil {
		mutate(b)
	}
	sum := sha256.Sum256(b[:348])
	copy(b[348:], sum[:])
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
	pkg, err := inspectNewBuildUpload("test-game", fixture)
	if err != nil {
		t.Fatal(err)
	}
	c := pkg.compatibility
	if c.SDKVersion != "0.1.2" || c.MinSystem != "0.1.37" || c.Floor != "0.1.36" || c.Requires.Axes != 2 || c.Uses.Axes != 4 ||
		strings.Join(c.Display, ",") != "mono,color" || strings.Join(c.Requires.Features, ",") != "audio" ||
		strings.Join(c.Uses.Features, ",") != "net" || strings.Join(c.Requires.Buttons, ",") != "a" || strings.Join(c.Uses.Buttons, ",") != "b" {
		t.Fatalf("unexpected immutable report %+v", c)
	}
	if p, err := inspectDeveloperPackage("test-game", fixture[:compatTestEnd]); err != nil || p.compatibility != nil {
		t.Fatalf("legacy read changed: %v", err)
	}
	cases := []struct {
		name, want string
		blob       []byte
	}{
		{"legacy", "Missing build compatibility", fixture[:compatTestEnd]},
		{"ACMP truncate", "Invalid build compatibility record", fixture[:compatTestEnd+4]},
		{"missing signer", "signature envelope", fixture[:compatTestEnd+60]},
		{"trailing byte", "signature envelope", append(bytes.Clone(fixture), 0)},
		{"minimum", "Missing or invalid minimum", compatibilityFixture(false, func(b []byte) { clear(b[334:340]) })},
		{"SDK", "pinned SDK version", compatibilityFixture(false, func(b []byte) { clear(b[328:334]) })},
		{"floor", "compatibility floor", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[344:], 38) })},
		{"flags", "compatibility floor", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[346:], 2) })},
		{"unsupported SDK", "Unsupported pinned SDK version", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[328:], 258) })},
		{"low floor", "compatibility floor is too low", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[344:], 35) })},
		{"ABI mismatch", "ABI does not match", compatibilityFixture(false, func(b []byte) { le.PutUint16(b[290:], 2) })},
		{"requirements", "required capabilities", compatibilityFixture(false, func(b []byte) { b[41] = 0 })},
		{"uses", "optional capabilities", compatibilityFixture(false, func(b []byte) { b[43] = 1 })},
	}
	altered := bytes.Clone(fixture)
	altered[316] ^= 1
	cases = append(cases, struct {
		name, want string
		blob       []byte
	}{"tampered payload", "does not match the package bytes", altered})
	sig := bytes.Clone(fixture)
	sig[len(sig)-1] ^= 1
	cases = append(cases, struct {
		name, want string
		blob       []byte
	}{"tampered certified signature", "signature does not match", sig})
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := inspectNewBuildUpload("test-game", tt.blob)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v; wanted %q", err, tt.want)
			}
		})
	}
	empty := compatibilityFixture(false, func(b []byte) { clear(b[42:60]); le.PutUint16(b[338:], 36); le.PutUint16(b[346:], 0) })
	if p, err := inspectNewBuildUpload("test-game", empty); err != nil || p.compatibility.Uses.Axes != 0 || p.compatibility.Uses.Features == nil || len(p.compatibility.Uses.Features) != 0 {
		t.Fatalf("valid empty optional capabilities rejected: %v", err)
	}
}

// Optional byte-for-byte cross-check for a real Arclet SDK output.
func TestSignedSDKCompatibilityFixture(t *testing.T) {
	path := os.Getenv("ARCLET_COMPAT_FIXTURE")
	if path == "" {
		t.Skip("set ARCLET_COMPAT_FIXTURE to a dev-signed SDK 0.1.2 jumper .arc")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := inspectNewBuildUpload("jumper", blob)
	if err != nil || pkg.compatibility == nil || pkg.compatibility.SDKVersion != "0.1.2" || pkg.compatibility.MinSystem != "0.1.36" || len(pkg.compatibility.Display) != 2 || pkg.arches != "ESP32, ESP32-S3" {
		t.Fatalf("real SDK artifact did not satisfy upload contract: %+v %v", pkg, err)
	}
}
