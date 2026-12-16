package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serviceWASMFixture(rpc, world bool) []byte {
	// Valid single-page, no-import WASM with the ordinary SDK export types.
	// Each demo function just returns zero; upload checks it without calling it.
	b := []byte{0, 'a', 's', 'm', 1, 0, 0, 0}
	section := func(id byte, body []byte) {
		b = append(b, id, byte(len(body)))
		b = append(b, body...)
	}
	section(1, []byte{2, 0x60, 0, 1, 0x7f, 0x60, 3, 0x7f, 0x7f, 0x7f, 1, 0x7f})
	functions := []byte{2, 0, 1}
	exports := []byte{3}
	addExport := func(name string, kind, i byte) {
		exports = append(exports, byte(len(name)))
		exports = append(exports, name...)
		exports = append(exports, kind, i)
	}
	addExport("memory", 2, 0)
	addExport("arc_buffer", 0, 0)
	addExport("arc_event", 0, 1)
	if rpc {
		addExport("arc_rpc", 0, functions[0])
		exports[0]++
		functions[0]++
		functions = append(functions, 0)
	}
	if world {
		addExport("arc_world", 0, functions[0])
		exports[0]++
		functions[0]++
		functions = append(functions, 0)
	}
	section(3, functions)
	section(5, []byte{1, 0, 1})
	section(7, exports)
	codes := append([]byte{functions[0]}, bytes.Repeat([]byte{4, 0, 0x41, 0, 0x0b}, int(functions[0]))...)
	section(10, codes)
	return b
}

func inspectedPackageFixture(layout byte, wasm []byte, uses, policy uint32, alter func([]byte)) []byte {
	base := compatibilityFixture(false, nil)
	count := 1
	if wasm != nil {
		count++
	}
	native := []byte{1, 2, 3, 4}
	if layout&1 != 0 {
		native = append(native, make([]byte, 32)...)
		copy(native[4:], "XIP2")
		le.PutUint32(native[8:], 32)
		le.PutUint32(native[12:], 4)
		le.PutUint32(native[16:], 32)
	}
	b := make([]byte, 284+32*count)
	copy(b, base[:284])
	le.PutUint32(b[20:], uint32(count))
	le.PutUint32(b[24:], policy)
	le.PutUint32(b[52:], uses&(packageFeatureWorld|packageFeatureSessions))
	le.PutUint32(b[56:], uses)
	b[284], b[287] = 2, layout
	le.PutUint16(b[290:], 1)
	le.PutUint32(b[292:], uint32(len(b)))
	le.PutUint32(b[296:], 4)
	le.PutUint32(b[300:], uint32(len(native)-4))
	b = append(b, native...)
	if wasm != nil {
		b[316] = 128
		le.PutUint16(b[322:], 1)
		le.PutUint32(b[324:], uint32(len(b)))
		le.PutUint32(b[328:], uint32(len(wasm)))
		b = append(b, wasm...)
	}
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	if alter != nil {
		alter(b)
	}
	end := len(b)
	b = append(b, base[compatTestEnd:compatTestEnd+compatibilityBytes]...)
	sum := sha256.Sum256(b[:end+28])
	copy(b[end+28:], sum[:])
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{27}, 32))
	pub := key.Public().(ed25519.PublicKey)
	sig := ed25519.Sign(key, b)
	b = append(b, []byte("ARSG")...)
	b = append(b, pub[:4]...)
	return append(b, sig...)
}

func TestServerPackageInspection(t *testing.T) {
	wasm := serviceWASMFixture(true, true)
	mask := uint32(packageFeatureMatch | packageFeatureServer | packageFeatureSessions | packageFeatureNet)
	policy := uint32(0x5301080f)
	pkg, err := inspectNewBuildUpload("test-game", inspectedPackageFixture(3, wasm, mask, policy, func(b []byte) {
		copy(b[28+188:], "example.test,assets.example.test")
	}))
	if err != nil {
		t.Fatal(err)
	}
	r := pkg.inspection
	if r == nil || r.Format != "ACL0" || r.NativeABI != "0.1" || r.Signature != "envelope_only" ||
		len(r.Targets) != 1 || r.Targets[0].Architecture != "esp32s3" || r.Targets[0].Layout != "streamed_resources" ||
		r.Targets[0].ResourceBytes != 4 || r.WASM == nil || !r.WASM.RPCExport || !r.WASM.WorldExport ||
		r.Sessions == nil || r.Sessions.Capacity != 8 || !r.Sessions.Persist || len(r.DeclaredHosts) != 2 {
		t.Fatalf("incorrect independent package facts: %+v", r)
	}
	for _, c := range []struct {
		name, want string
		blob       []byte
	}{
		{"API mode", "Unknown game API mode", inspectedPackageFixture(0, nil, 0, 0,
			func(b []byte) { b[40] = 0 })},
		{"XIP header", "missing its XIP2 header", inspectedPackageFixture(1, nil, 0, 0,
			func(b []byte) { copy(b[320:], "ABCD") })},
		{"resource bounds", "Invalid native flash/resource bounds", inspectedPackageFixture(1, nil, 0, 0,
			func(b []byte) { le.PutUint32(b[328:], 17) })},
		{"segment flags", "Unknown native segment resource mode", inspectedPackageFixture(2, nil, 0, 0, nil)},
		{"claims server without module", "do not match its WASM segment", inspectedPackageFixture(0, nil, packageFeatureMatch|packageFeatureServer, 0, nil)},
		{"omits server claim", "do not match its WASM segment", inspectedPackageFixture(0, serviceWASMFixture(false, false), packageFeatureMatch, 0, nil)},
		{"persistence missing export", "does not match the WASM arc_world export", inspectedPackageFixture(0, serviceWASMFixture(true, false), mask, policy, nil)},
		{"WASM interface absent", "missing the required memory", inspectedPackageFixture(0, []byte{0, 'a', 's', 'm', 1, 0, 0, 0}, packageFeatureMatch|packageFeatureServer, 0, nil)},
		{"declared hosts without Wi-Fi", "without the Wi-Fi capability", inspectedPackageFixture(0, nil, 0, 0,
			func(b []byte) { copy(b[28+188:], "example.test") })},
		{"URL is not a host", "not URLs or wildcards", inspectedPackageFixture(0, nil, packageFeatureNet, 0,
			func(b []byte) { copy(b[28+188:], "https://example.test") })},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := inspectNewBuildUpload("test-game", c.blob)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestOptionalAxesCanonicalForStoreReview(t *testing.T) {
	for _, due := range []struct{ req, use, optional uint8 }{
		{0, 0, 0}, {2, 2, 0}, {4, 4, 0}, {2, 4, 4}, {0, 2, 2},
	} {
		p, err := inspectNewBuildUpload("test-game", compatibilityFixture(true, func(b []byte) { b[42], b[43] = due.req, due.use }))
		if err != nil || p.compatibility.Requires.Axes != due.req || p.compatibility.Uses.Axes != due.optional {
			t.Fatalf("required=%d used=%d: %+v %v", due.req, due.use, p.compatibility, err)
		}
	}
}

func TestRealSDKPackageInspections(t *testing.T) {
	// Local .arc binaries from ordinary SDK sample builds, when supplied. Never
	// execute them. Each file's claimed ID must match its fixture filename.
	fixtures := os.Getenv("ARCLET_PACKAGE_INSPECTION_FIXTURES")
	if fixtures == "" {
		t.Skip("requires local .arc builds from a supported SDK")
	}
	paths, err := filepath.Glob(filepath.Join(fixtures, "*.arc"))
	if err != nil || len(paths) == 0 {
		t.Fatal("no sample builds", err)
	}
	for _, path := range paths {
		id := strings.TrimSuffix(filepath.Base(path), ".arc")
		t.Run(id, func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			p, err := inspectNewBuildUpload(id, b)
			if err != nil || p.inspection == nil || len(p.inspection.Targets) == 0 {
				t.Fatal(err)
			}
			t.Logf("%s %+v WASM=%+v Sessions=%+v", p.inspection.NativeABI, p.inspection.Targets, p.inspection.WASM, p.inspection.Sessions)
		})
	}
}
