package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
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
	le.PutUint16(b[332:], 6)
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
	if c.SDKVersion != currentGameSDK || c.MinSystem != "0.1.37" || c.Floor != "0.1.36" || c.Requires.Axes != 2 || c.Uses.Axes != 4 ||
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
		t.Skip("set ARCLET_COMPAT_FIXTURE to a dev-signed SDK 0.1.6 jumper .arc")
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := inspectNewBuildUpload("jumper", blob)
	if err != nil || pkg.compatibility == nil || pkg.compatibility.SDKVersion != currentGameSDK || pkg.compatibility.MinSystem != "0.1.36" || len(pkg.compatibility.Display) != 2 || pkg.arches != "ESP32, ESP32-S3" {
		t.Fatalf("real SDK artifact did not satisfy upload contract: %+v %v", pkg, err)
	}
}

func TestGameSDK013UploadCompatibility(t *testing.T) {
	for _, c := range []struct {
		name, want      string
		pin, abi, floor uint16
	}{
		{"retired SDK", "require Arclet SDK 0.1.6", 2, 1, 36},
		{"frozen old SDK", "require Arclet SDK 0.1.6", 3, 1, 36},
		{"baseline payload", "", 6, 1, 36},
		{"Sessions cleanup payload", "", 9, 1, 36},
		{"Sessions cleanup wrong ABI", "ABI does not match", 9, 2, 36},
		{"Sessions cleanup low floor", "compatibility floor is too low", 9, 1, 35},
		{"mismatched ABI", "ABI does not match", 6, 2, 36},
		{"unverified floor", "compatibility floor is too low", 6, 1, 35},
		{"unknown game SDK", "Unsupported pinned SDK version", 99, 1, 36},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := compatibilityFixture(true, func(b []byte) {
				le.PutUint16(b[332:], c.pin)
				le.PutUint16(b[290:], c.abi)
				le.PutUint16(b[344:], c.floor)
			})
			p, err := inspectNewBuildUpload("test-game", b)
			if c.want != "" {
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("got %v, want %s", err, c.want)
				}
				return
			}
			if err != nil || p.compatibility == nil || p.compatibility.SDKVersion != fmt.Sprintf("0.1.%d", c.pin) || p.compatibility.Floor != "0.1.36" {
				t.Fatalf("%+v %v", p, err)
			}
		})
	}
}

func TestRetainedSDKPackageMayBeInspectedButNotUploaded(t *testing.T) {
	b := compatibilityFixture(true, func(b []byte) { le.PutUint16(b[332:], 2) })
	p, err := inspectDeveloperPackage("test-game", b)
	if err != nil || p.compatibility == nil || p.compatibility.SDKVersion != "0.1.2" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err = inspectNewBuildUpload("test-game", b); err != currentGameSDKRequired {
		t.Fatal(err)
	}
}

func TestCloudDatabaseRequiresOwnCompatibilityFloor(t *testing.T) {
	for _, v := range []struct {
		pin, floor uint16
		valid      bool
	}{
		{3, 43, false}, {6, 36, false}, {6, 42, false}, {6, 43, true}, {6, 44, true}, {8, 42, false}, {8, 43, true}, {9, 42, false}, {9, 43, true},
	} {
		for _, required := range []bool{false, true} {
			b := compatibilityFixture(true, func(b []byte) {
				le.PutUint16(b[332:], v.pin)
				le.PutUint16(b[338:], v.floor)
				le.PutUint16(b[344:], v.floor)
				le.PutUint16(b[346:], 0)
				le.PutUint32(b[56:], le.Uint32(b[56:])|cloudDatabaseFeatureBit)
				if required {
					le.PutUint32(b[52:], le.Uint32(b[52:])|cloudDatabaseFeatureBit)
				}
			})
			p, e := inspectNewBuildUpload("test-game", b)
			if !v.valid {
				if e == nil || !strings.Contains(e.Error(), "Cloud Data Database requires SDK 0.1.6") {
					t.Fatalf("pin=%d floor=%d: %v", v.pin, v.floor, e)
				}
				continue
			}
			if e != nil || p.compatibility == nil {
				t.Fatalf("valid candidate: %v", e)
			}
		}
	}
}

func TestSDK018PackagesKeepFilesAndMatchmakingCompatibility(t *testing.T) {
	for _, patch := range []uint16{48, 50} {
		b := compatibilityFixture(true, func(b []byte) {
			le.PutUint16(b[332:], 8)
			le.PutUint16(b[338:], patch)
			le.PutUint16(b[344:], patch)
			le.PutUint16(b[346:], 0)
			le.PutUint32(b[56:], le.Uint32(b[56:])|cloudFilesFeatureBit)
		})
		p, e := inspectNewBuildUpload("test-game", b)
		if e != nil || p.compatibility == nil || p.compatibility.SDKVersion != runtimeGameSDK {
			t.Fatalf("pin=%d runtime SDK refused: %v", patch, e)
		}
	}
}

func TestSDK019CloudFilesCompatibility(t *testing.T) {
	for _, floor := range []uint16{47, 48, 50} {
		b := compatibilityFixture(true, func(b []byte) {
			le.PutUint16(b[332:], 9)
			le.PutUint16(b[338:], floor)
			le.PutUint16(b[344:], floor)
			le.PutUint16(b[346:], 0)
			le.PutUint32(b[56:], le.Uint32(b[56:])|cloudFilesFeatureBit)
		})
		p, err := inspectNewBuildUpload("test-game", b)
		if floor == 47 {
			if err == nil || !strings.Contains(err.Error(), "Cloud Data Files requires SDK 0.1.7") {
				t.Fatalf("low Cloud Files floor: %v", err)
			}
		} else if err != nil || p.compatibility == nil || p.compatibility.SDKVersion != sessionsGameSDK {
			t.Fatalf("floor 0.1.%d: %v; %+v", floor, err, p)
		}
	}
}

func TestFrameAPISDKNeedsABI02AndOS0152(t *testing.T) {
	build := func(patch, abiMinor, floor uint16) []byte {
		return compatibilityFixture(true, func(b []byte) {
			le.PutUint16(b[290:], abiMinor)
			le.PutUint16(b[332:], patch)
			le.PutUint16(b[338:], floor)
			le.PutUint16(b[344:], floor)
			le.PutUint16(b[346:], 0)
		})
	}
	if p, err := inspectNewBuildUpload("test-game", build(10, 2, 52)); err != nil || p.compatibility == nil || p.compatibility.SDKVersion != frameGameSDK {
		t.Fatalf("SDK 0.1.10, ABI 0.2: %v; %+v", err, p)
	}
	if _, err := inspectNewBuildUpload("test-game", build(10, 2, 51)); err == nil || !strings.Contains(err.Error(), "floor is too low") {
		t.Fatalf("SDK 0.1.10 below OS 0.1.52: %v", err)
	}
	if _, err := inspectNewBuildUpload("test-game", build(10, 1, 52)); err == nil || !strings.Contains(err.Error(), "ABI does not match") {
		t.Fatalf("SDK 0.1.10 with ABI 0.1: %v", err)
	}
	if _, err := inspectNewBuildUpload("test-game", build(9, 2, 52)); err == nil || !strings.Contains(err.Error(), "ABI does not match") {
		t.Fatalf("SDK 0.1.9 with ABI 0.2: %v", err)
	}
}

func TestRender3DSDKNeedsABI03AndOS0154(t *testing.T) {
	build := func(patch, abiMinor, floor uint16, features uint32, modes byte) []byte {
		return compatibilityFixture(true, func(b []byte) {
			le.PutUint16(b[290:], abiMinor)
			le.PutUint16(b[332:], patch)
			le.PutUint16(b[338:], floor)
			le.PutUint16(b[344:], floor)
			le.PutUint16(b[346:], 0)
			if features != 0 {
				manifest := b[28:]
				manifest[13] = modes
				le.PutUint32(manifest[24:], features)
				le.PutUint32(manifest[28:], features)
			}
		})
	}
	if p, err := inspectNewBuildUpload("test-game", build(11, 3, 54, 0, 0)); err != nil || p.compatibility == nil || p.compatibility.SDKVersion != renderGameSDK {
		t.Fatalf("SDK 0.1.11, ABI 0.3: %v; %+v", err, p)
	}
	if _, err := inspectNewBuildUpload("test-game", build(11, 3, 53, 0, 0)); err == nil || !strings.Contains(err.Error(), "floor is too low") {
		t.Fatalf("SDK 0.1.11 below OS 0.1.54: %v", err)
	}
	if _, err := inspectNewBuildUpload("test-game", build(11, 2, 54, 0, 0)); err == nil || !strings.Contains(err.Error(), "ABI does not match") {
		t.Fatalf("SDK 0.1.11 with ABI 0.2: %v", err)
	}
	if p, err := inspectNewBuildUpload("test-game", build(12, 3, 54, render3DFeatureBit, 2)); err != nil || p.compatibility == nil || p.compatibility.SDKVersion != render3DGameSDK {
		t.Fatalf("3D game on SDK 0.1.12: %v; %+v", err, p)
	}
	if _, err := inspectNewBuildUpload("test-game", build(12, 3, 54, render3DFeatureBit, 1)); err == nil || !strings.Contains(err.Error(), "3D requires") {
		t.Fatalf("3D game for a mono display: %v", err)
	}
	if _, err := inspectNewBuildUpload("test-game", build(10, 2, 52, render3DFeatureBit, 2)); err == nil || !strings.Contains(err.Error(), "3D requires") {
		t.Fatalf("3D from SDK 0.1.10: %v", err)
	}
}
