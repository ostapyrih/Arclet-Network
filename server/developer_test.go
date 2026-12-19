package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssetSlots(t *testing.T) {
	for _, slot := range []string{"cover", "icon", "screen1", "screen6"} {
		if !assetSlot.MatchString(slot) {
			t.Fatalf("rejected asset slot %q", slot)
		}
	}
	for _, slot := range []string{"", "icon1", "screen", "screen0", "screen7", "cover2"} {
		if assetSlot.MatchString(slot) {
			t.Fatalf("accepted asset slot %q", slot)
		}
	}
	if !screenshotSlot("screen1") || screenshotSlot("cover") || screenshotSlot("icon") {
		t.Fatal("wrong fixed/screenshot slot classification")
	}
	listing := sdkListing{Name: map[string]string{"en": "Demo"}, Assets: map[string]string{
		"icon":    strings.Repeat("a", 128) + ".png",
		"screen1": strings.Repeat("b", 128) + ".jpeg",
	}}
	if !listing.valid() {
		t.Fatal("rejected SDK listing with a game icon")
	}
	listing.Assets["banner"] = strings.Repeat("c", 128) + ".png"
	if listing.valid() {
		t.Fatal("accepted an unknown SDK asset slot")
	}
}

func setFixtureGame(b []byte, game string, version uint32) {
	id := fxManifest + abiIDAt
	clear(b[id : id+28])
	copy(b[id:], game)
	le.PutUint32(b[fxManifest+8:], version)
}

func TestInspectDeveloperPackage(t *testing.T) {
	wasm := []byte("\x00asm\x01\x00\x00\x00")
	blob := inspectedPackageFixture(0, wasm, 0, 0, func(b []byte) { setFixtureGame(b, "a-game", 0x010203) })
	pkg, err := inspectDeveloperPackage("a-game", blob)
	if err != nil || pkg.version != 0x010203 || pkg.arches != "ESP32-S3 + WASM" {
		t.Fatalf("valid package rejected: %#v %v", pkg, err)
	}
	if _, err := inspectDeveloperPackage("other-game", blob); err == nil {
		t.Fatal("accepted a package for another Game ID")
	}
	if _, err := inspectDeveloperPackage("a-game", blob[:len(blob)-80]); err == nil {
		t.Fatal("accepted truncated WASM")
	}
	system := inspectedPackageFixture(0, wasm, 0, 0, func(b []byte) {
		setFixtureGame(b, "a-game", 0x010203)
		le.PutUint32(b[fxManifest+12:], 1)
	})
	if _, err := inspectDeveloperPackage("a-game", system); err == nil {
		t.Fatal("accepted a privileged system application")
	}
}

func TestLargeDeveloperBuild(t *testing.T) {
	const text = 3 << 20
	base := compatibilityFixture(false, func(b []byte) { setFixtureGame(b, "large-game", 1) })
	blob := append([]byte{}, base[:fxCode]...)
	le.PutUint32(blob[fxTable+12:], text)
	blob = append(blob, make([]byte, text)...)
	blob = append(blob, base[compatTestEnd:]...) // an envelope: inspection only checks its shape

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			w.Write([]byte(`{"private":true}`))
		case r.Method == http.MethodPut:
			var payload struct{ Content []byte }
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !bytes.Equal(payload.Content, blob) {
				http.Error(w, "incorrect package contents", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
		default:
			w.Write(blob)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	store := githubBuilds{api: server.URL, client: server.Client()}
	const path = "/contents/builds/large-game/build.arc"
	if _, err := inspectDeveloperPackage("large-game", blob); err != nil {
		t.Fatal(err)
	}
	if err := store.put(ctx, path, blob); err != nil {
		t.Fatal(err)
	}
	got, err := store.fetch(ctx, path, githubFileLimit)
	if err != nil || !bytes.Equal(got, blob) {
		t.Fatalf("large build did not round-trip: %v", err)
	}
}

func TestListingGenreValidation(t *testing.T) {
	l := sdkListing{Name: map[string]string{"en": "Game"}, Assets: map[string]string{}}
	if !l.valid() {
		t.Fatal("older SDK listing without a category must remain valid")
	}
	for _, genre := range []string{"action", "adventure", "arcade", "puzzle", "platformer", "rpg", "racing", "simulation", "sports", "strategy", "other"} {
		l.Genre = &genre
		if !l.valid() {
			t.Fatalf("valid category rejected: %q", genre)
		}
	}
	for _, genre := range []string{"", "RPG", "unknown", "<script>"} {
		l.Genre = &genre
		if l.valid() {
			t.Fatalf("invalid category accepted: %q", genre)
		}
	}
}
