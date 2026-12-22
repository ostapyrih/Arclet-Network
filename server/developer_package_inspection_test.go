package main

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serviceWASMFixture(rpc, world bool) []byte {
	// Valid single-page, no-import WASM with the ordinary SDK export types.
	// Each demo function returns zero, but a call gets a one-byte answer.
	b := []byte{0, 'a', 's', 'm', 1, 0, 0, 0}
	section := func(id byte, body []byte) {
		b = append(b, id, byte(len(body)))
		b = append(b, body...)
	}
	section(1, []byte{3, 0x60, 0, 1, 0x7f, 0x60, 3, 0x7f, 0x7f, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 1, 0x7f})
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
		for i, name := range []string{"arc_cloud_buffer", "arc_cloud_size", "arc_cloud_rpc"} {
			addExport(name, 0, functions[0])
			exports[0]++
			functions[0]++
			functions = append(functions, []byte{0, 0, 2}[i])
		}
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
	codes := []byte{functions[0]}
	for i := range int(functions[0]) {
		switch {
		case rpc && i == 3: // the smallest mailbox
			codes = append(codes, 5, 0, 0x41, 0x80, 8, 0x0b)
		case rpc && i == 4:
			codes = append(codes, 4, 0, 0x41, 0x7e, 0x0b)
		default:
			codes = append(codes, 4, 0, 0x41, 0, 0x0b)
		}
	}
	section(10, codes)
	return b
}

// permits is ArcManifest.permissions; a policy also lists the online interface.
func inspectedPackageFixture(layout byte, permits, policy uint32, alter func([]byte)) []byte {
	base := compatibilityFixture(false, nil)
	native := []byte{1, 2, 3, 4}
	if layout&1 != 0 {
		native = append(native, make([]byte, 32)...)
		copy(native[4:], "XIP2")
		le.PutUint32(native[8:], 32)
		le.PutUint32(native[12:], 4)
		le.PutUint32(native[16:], 32)
	}
	b := make([]byte, fxTable+32)
	copy(b, base[:fxTable])
	le.PutUint32(b[20:], 1)
	le.PutUint32(b[24:], policy)
	le.PutUint32(b[fxPermits:], permits)
	if policy != 0 {
		addInterface(b, abiInterfaceOnline, true)
	}
	b[fxTable], b[fxTable+3] = 2, layout
	le.PutUint16(b[fxTable+4:], 1)
	le.PutUint32(b[fxTable+8:], uint32(len(b)))
	le.PutUint32(b[fxTable+12:], 4)
	le.PutUint32(b[fxTable+16:], uint32(len(native)-4))
	b = append(b, native...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	if alter != nil {
		alter(b)
	}
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{27}, 32))
	pub := key.Public().(ed25519.PublicKey)
	sig := ed25519.Sign(key, b)
	b = append(b, []byte("ARSG")...)
	b = append(b, pub[:4]...)
	return append(b, sig...)
}

func TestServerPackageInspection(t *testing.T) {
	wasm := serviceWASMFixture(true, false)
	policy := uint32(0x53010807)
	pkg, err := inspectBuiltPackageForTest("test-game", inspectedPackageFixture(3, packagePermitNet, policy, func(b []byte) {
		copy(b[fxHosts:], "example.test,assets.example.test")
	}), wasm)
	if err != nil {
		t.Fatal(err)
	}
	r := pkg.inspection
	if r == nil || r.Format != "ACL0" || r.Signature != "envelope_only" ||
		len(r.Targets) != 1 || r.Targets[0].Architecture != "esp32s3" || r.Targets[0].Layout != "streamed_resources" ||
		r.Targets[0].ResourceBytes != 4 || r.WASM == nil || !r.WASM.RPCExport ||
		r.Sessions == nil || r.Sessions.Capacity != 8 || len(r.DeclaredHosts) != 2 {
		t.Fatalf("incorrect independent package facts: %+v", r)
	}
	for _, c := range []struct {
		name, want string
		blob       []byte
		module     []byte
	}{
		{"XIP header", "missing its XIP2 header", inspectedPackageFixture(1, 0, 0,
			func(b []byte) { copy(b[fxTable+32+4:], "ABCD") }), nil},
		{"resource bounds", "Invalid native flash/resource bounds", inspectedPackageFixture(1, 0, 0,
			func(b []byte) { le.PutUint32(b[fxTable+32+12:], 17) }), nil},
		{"segment flags", "Unknown native segment resource mode", inspectedPackageFixture(2, 0, 0, nil), nil},
		{"module without a server policy", "do not match", inspectedPackageFixture(0, 0, 0, nil), wasm},
		{"server policy without a module", "do not match", inspectedPackageFixture(0, 0, policy, nil), nil},
		{"retired checkpoint policy", "Invalid game package", inspectedPackageFixture(0, 0, policy|8, nil), wasm},
		{"WASM interface absent", "missing the required memory", inspectedPackageFixture(0, 0, policy, nil), []byte{0, 'a', 's', 'm', 1, 0, 0, 0}},
		{"module inside the package", "Invalid game package", inspectedPackageFixture(0, 0, policy, func(b []byte) { b[fxTable] = 128 }), wasm},
		{"declared hosts without Wi-Fi", "without the Wi-Fi capability", inspectedPackageFixture(0, 0, 0,
			func(b []byte) { copy(b[fxHosts:], "example.test") }), nil},
		{"URL is not a host", "not URLs or wildcards", inspectedPackageFixture(0, packagePermitNet, 0,
			func(b []byte) { copy(b[fxHosts:], "https://example.test") }), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := inspectBuiltPackageForTest("test-game", c.blob, c.module)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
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
			module, _ := os.ReadFile(strings.TrimSuffix(path, ".arc") + ".server.wasm")
			p, err := inspectBuiltPackageForTest(id, b, module)
			if err != nil || p.inspection == nil || len(p.inspection.Targets) == 0 {
				t.Fatal(err)
			}
			t.Logf("%s %+v WASM=%+v Sessions=%+v", p.inspection.NativeABI, p.inspection.Targets, p.inspection.WASM, p.inspection.Sessions)
		})
	}
}
