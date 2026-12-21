package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// testdata/sample.arcb was written by arclet_sdk.bundle, so this pins that both
// implementations agree on every byte.
func TestSourcePackageMatchesSDK(t *testing.T) {
	blob, err := os.ReadFile("testdata/sample.arcb")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := readSourcePackage(blob)
	if err != nil {
		t.Fatal(err)
	}
	want := []draftDeclaration{{Code: "first", Goal: 1, Title: "First"}, {Code: "win", Goal: 3, Title: "Win"}}
	if pkg.Game != "test-game" || pkg.Version != 0x010000 || pkg.SDK != "0.2.1" || pkg.Digest != hashHex(blob) ||
		len(pkg.Declarations) != 2 || pkg.Declarations[0] != want[0] || pkg.Declarations[1] != want[1] {
		t.Fatalf("wrong facts: %+v", pkg)
	}
	for i := range blob {
		changed := bytes.Clone(blob)
		changed[i] ^= 1
		if other, err := readSourcePackage(changed); err == nil && other.Digest == pkg.Digest {
			t.Fatalf("changed byte %d kept the same identity", i)
		} else if err == nil && !bytes.Contains(blob[:i+64], []byte("sha256")) {
			t.Fatalf("changed byte %d accepted", i)
		}
	}
	if _, err := readSourcePackage(append(bytes.Clone(blob), 0)); err == nil {
		t.Fatal("trailing data accepted")
	}
	if _, err := readSourcePackage(compatibilityFixture(true, nil)); err == nil {
		t.Fatal(".arc accepted as sources")
	}
}

func sourceFixture(id, version, sdk, body string) []byte {
	head := sourceHead{ID: id, Version: version}
	head.SDK.Version, head.SDK.SHA256 = sdk, strings.Repeat("ab", 32)
	meta := `{"id":"` + id + `","version":"` + version + `","sdk":"` + sdk + `"}`
	return encodeSource(head, map[string][]byte{"game.json": []byte(meta), "src/main.cpp": []byte(body)})
}

func TestSourcePackageRejectsUnsafeContent(t *testing.T) {
	head := sourceHead{ID: "test-game", Version: "1.0.0"}
	head.SDK.Version, head.SDK.SHA256 = "0.2.1", strings.Repeat("ab", 32)
	meta := []byte(`{"id":"test-game","version":"1.0.0","sdk":"0.2.1"}`)
	for _, name := range []string{"../x", "/x", "a//b", "a/./b", "a\\b", "x.", "c:x"} {
		if _, err := readSourcePackage(encodeSource(head, map[string][]byte{"game.json": meta, name: nil})); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	for _, bad := range []string{`{"id":"other","version":"1.0.0","sdk":"0.2.1"}`, `{"id":"test-game","version":"1.0.1","sdk":"0.2.1"}`,
		`{"id":"test-game","version":"1.0.0","sdk":"0.2.0"}`, `{"id":"test-game","version":"1.0.0","sdk":"0.2.1","kind":"system"}`,
		`{"id":"test-game","version":"1.0.0","sdk":"0.2.1","achievements":[{"id":"a","title":"A"},{"id":"a","title":"B"}]}`, `[]`} {
		if _, err := readSourcePackage(encodeSource(head, map[string][]byte{"game.json": []byte(bad)})); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if _, err := readSourcePackage(sourceFixture("test-game", "0.0.0", "0.2.1", "")); err == nil {
		t.Fatal("zero version accepted")
	}
	if _, err := readSourcePackage(sourceFixture("test-game", "1.0.256", "0.2.1", "")); err == nil {
		t.Fatal("version outside the package format accepted")
	}
}
