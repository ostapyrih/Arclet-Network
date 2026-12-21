package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVerifiedV1StoreSnapshot(t *testing.T) {
	f := newSignedCatalogFixture(t, 0, 0)
	pub := f.root
	rev := strings.Repeat("a", 64)
	base := "v1/" + rev
	const index = "v1/index.json"
	doc := func(v string) json.RawMessage {
		return json.RawMessage(strings.NewReplacer("REV", rev, "SHA", nativeFixtureServed, "BUILD", nativeFixtureSource).Replace(v))
	}
	docs := map[string]json.RawMessage{
		index: doc(`{"format":1,"revision":"REV","schema":"arclet-store-v1","date":"2026-12-16","pages":2,"total":3}`),
		base + "/pages/1.json": doc(`{"format":1,"revision":"REV","page":1,"games":[
 {"id":"relay-game","targets":{"esp32":{"size":1000}},"version":"0.2.0","sessions":true},
 {"id":"wasm-world","targets":{"esp32":{"size":1000}},"version":"0.3.0","server":1}]}`),
		base + "/pages/2.json": doc(`{"format":1,"revision":"REV","page":2,"games":[
 {"id":"offline-game","targets":{"esp32":{"size":1000}},"version":"1.0.0"}]}`),
		base + "/games/relay-game.json": doc(`{"format":1,"revision":"REV","game":{"id":"relay-game","version":"0.2.0","review_id":1,"source_digest":"BUILD","targets":{"esp32":{"size":1000,"sha512":"SHA","build_sha512":"BUILD","url":"https://ostapyrih.github.io/Arclet-Store/games/relay-game.arc"}},"sessions":{"max_players":8,"player_create":true,"relay":true,"wasm":false,"save":false}}}`),
		base + "/games/wasm-world.json": doc(`{"format":1,"revision":"REV","game":{"id":"wasm-world","version":"0.3.0","review_id":1,"source_digest":"BUILD","targets":{"esp32":{"size":1000,"sha512":"SHA","build_sha512":"BUILD","url":"https://ostapyrih.github.io/Arclet-Store/games/wasm-world.arc"}},"server":1,"world":{"max_players":16,"player_servers":true}}}`),
		base + "/games/offline-game.json": doc(`{"format":1,"revision":"REV","game":{
 "id":"offline-game","version":"1.0.0","review_id":12,"listing_review_id":13,"source_digest":"BUILD","targets":{"esp32":{"size":1000,"url":"https://ostapyrih.github.io/Arclet-Store/games/offline-game.arc","sha512":"SHA","build_sha512":"BUILD"}}}}`),
		"catalog.json": json.RawMessage(`{"games":[{"id":"legacy-only"}]}`),
	}
	makeFetcher := func(edit func(string, []byte) ([]byte, error)) fetchFile {
		return func(_ context.Context, path string, limit int) ([]byte, error) {
			name := strings.TrimSuffix(path, ".sig")
			raw, ok := docs[name]
			if !ok {
				return nil, errStoreNotFound
			}
			if edit != nil {
				data, err := edit(name, append([]byte(nil), raw...))
				if err != nil {
					return nil, err
				}
				raw = data
			}
			if name != path {
				s := f.certificate(raw)
				return s, nil
			}
			if len(raw) > limit {
				return nil, fmt.Errorf("unexpected limit for %s", path)
			}
			return raw, nil
		}
	}
	isOnline := func(s catalogSummary) bool { return s.Server == 1 || s.Sessions }
	t.Run("modules", func(t *testing.T) {
		get := makeFetcher(func(path string, data []byte) ([]byte, error) {
			if strings.Contains(path, "games/offline") || path == "catalog.json" {
				return nil, fmt.Errorf("unnecessary fetch %s", path)
			}
			return data, nil
		})
		games, err := readStoreGames(context.Background(), pub, get, isOnline)
		if err != nil || len(games) != 2 || games[0].Sessions == nil || !games[0].Sessions.valid(games[0]) ||
			!strings.Contains(string(games[1].World), "player_servers") {
			t.Fatalf("service policies: %+v %v", games, err)
		}
	})
	t.Run("publications", func(t *testing.T) {
		games, err := readStoreGames(context.Background(), pub, makeFetcher(nil), func(s catalogSummary) bool { return s.ID == "offline-game" })
		if err != nil || len(games) != 1 || games[0].ReviewID != 12 || games[0].ListingReviewID != 13 || games[0].SourceDigest != nativeFixtureSource {
			t.Fatalf("catalog publication metadata: %+v %v", games, err)
		}
	})
	for _, c := range []struct {
		name, path string
		mutate     func([]byte) ([]byte, error)
	}{
		{"missing second page", base + "/pages/2.json", func([]byte) ([]byte, error) { return nil, errStoreNotFound }},
		{"missing selected detail", base + "/games/wasm-world.json", func([]byte) ([]byte, error) { return nil, errStoreNotFound }},
		{"mixed signed revisions", base + "/pages/2.json", func(b []byte) ([]byte, error) {
			return []byte(strings.ReplaceAll(string(b), rev, strings.Repeat("b", 64))), nil
		}},
		{"detail version differs from page", base + "/games/wasm-world.json", func(b []byte) ([]byte, error) {
			return []byte(strings.ReplaceAll(string(b), "0.3.0", "0.3.1")), nil
		}},
		{"temporarily unavailable index", index, func([]byte) ([]byte, error) { return nil, errors.New("HTTP 503") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			get := makeFetcher(func(path string, data []byte) ([]byte, error) {
				if path == "catalog.json" {
					t.Error("fell back after v1 failure")
				}
				if path == c.path {
					return c.mutate(data)
				}
				return data, nil
			})
			if games, err := readStoreGames(context.Background(), pub, get, isOnline); err == nil || len(games) != 0 {
				t.Fatalf("partial games returned: %+v %v", games, err)
			}
		})
	}
	t.Run("no downgrade on invalid signature", func(t *testing.T) {
		get := makeFetcher(nil)
		games, err := readStoreGames(context.Background(), pub, func(ctx context.Context, path string, limit int) ([]byte, error) {
			if path == "catalog.json" {
				t.Error("fell back after signature failure")
			}
			if path == index+".sig" {
				return make([]byte, 72), nil
			}
			return get(ctx, path, limit)
		}, isOnline)
		if err == nil || len(games) != 0 {
			t.Fatal(games, err)
		}
	})
	t.Run("a legacy artifact is never used", func(t *testing.T) {
		get := makeFetcher(func(path string, data []byte) ([]byte, error) {
			if path == index {
				return nil, errStoreNotFound
			}
			if path == "catalog.json" {
				t.Error("catalog reader used removed legacy endpoint")
			}
			return data, nil
		})
		if games, err := readStoreGames(context.Background(), pub, get, isOnline); !errors.Is(err, errStoreNotFound) || len(games) != 0 {
			t.Fatal(games, err)
		}
	})
}

func TestCatalogRequestConcurrencyBound(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var active, started, peak atomic.Int32
	firstWave := make(chan struct{})
	get := func(ctx context.Context, path string, limit int) ([]byte, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); p < n && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		if started.Add(1) == 2*catalogWorkers {
			close(firstWave)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-firstWave:
			return []byte(path), nil
		}
	}
	got, err := collectCatalog(ctx, 3*catalogWorkers, func(ctx context.Context, index int) (string, error) {
		data, _, err, sigErr := fetchSignedPair(ctx, get, fmt.Sprint(index), 200)
		return string(data), errors.Join(err, sigErr)
	})
	if err != nil || len(got) != 3*catalogWorkers || peak.Load() != 2*catalogWorkers || active.Load() != 0 {
		t.Fatalf("bound=%d active=%d got=%d err=%v", peak.Load(), active.Load(), len(got), err)
	}
	for i, path := range got {
		if path != fmt.Sprint(i) {
			t.Fatalf("order mismatch: index %d path %s", i, path)
		}
	}
}

func TestCatalogFailureCancelsWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	const count = 2
	started := make(chan struct{})
	observed := make(chan struct{})
	expected := errors.New("detail unavailable")
	out, err := collectCatalog(ctx, count, func(ctx context.Context, i int) (string, error) {
		if i == 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-started:
				return "", expected
			}
		}
		close(started)
		<-ctx.Done()
		close(observed)
		return "partial", ctx.Err()
	})
	if out != nil || !errors.Is(err, expected) || ctx.Err() != nil {
		t.Fatalf("out=%v error=%v parent=%v", out, err, ctx.Err())
	}
	select {
	case <-observed:
	default:
		t.Fatal("collector returned before its canceled worker exited")
	}
}
