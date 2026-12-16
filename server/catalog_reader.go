package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sync"
)

const (
	catalogIndexBytes = 1024
	catalogPageBytes  = 8192
	catalogGameBytes  = 16384
	catalogMaxGames   = 4096
	catalogPageGames  = 8
	catalogWorkers    = 4 // Two requests per document, at most eight in flight.
)

var (
	errStoreNotFound = errors.New("Store document not found")
	catalogRevision  = regexp.MustCompile("^[0-9a-f]{64}$")
	catalogGameID    = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,26}$")
)

func storeFetch(ctx context.Context, client *http.Client, path string, limit int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, storeSite+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", path, errStoreNotFound)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: Store HTTP %d", path, response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
}

type catalogSummary struct {
	ID, Version string
	Server      int
	Sessions    bool
}

type catalogScope struct {
	Format   int
	Revision string
}

// Fetch the public document and detached signature together. Only the body
// status may indicate a missing v1 index. Always wait for both fetches.
func fetchSignedPair(ctx context.Context, get fetchFile, path string, limit int) (data, sig []byte, bodyErr, sigErr error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		sig, sigErr = get(ctx, path+".sig", 200)
	}()
	data, bodyErr = get(ctx, path, limit)
	if bodyErr != nil {
		cancel()
	}
	<-finished
	return
}

// A failed page/detail cancels outstanding requests and never exposes a
// partial snapshot. Preserve order without sharing workers' result slots.
func collectCatalog[T any](ctx context.Context, count int, read func(context.Context, int) (T, error)) ([]T, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make([]T, count)
	workers := min(count, catalogWorkers)
	var wg sync.WaitGroup
	var firstErr error
	var once sync.Once
	for worker := 0; worker < workers; worker++ {
		wg.Go(func() {
			for i := worker; i < count && ctx.Err() == nil; i += workers {
				value, err := read(ctx, i)
				if err != nil {
					once.Do(func() { firstErr = err; cancel() })
					return
				}
				out[i] = value
			}
		})
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// readStoreGames loads a verified snapshot for the caller. Every summary page
// and each selected detail must match the signed index revision. Nothing is
// returned on a partial failure, and legacy is consulted only if v1 is absent
// (never on bad signatures, mixed revisions or missing pages or details).
func readStoreGames(ctx context.Context, root ed25519.PublicKey, get fetchFile, selectGame func(catalogSummary) bool) ([]catalogGame, error) {
	readSigned := func(path string, data, sig []byte, limit int, dst any) error {
		if len(data) == 0 || len(data) > limit {
			return fmt.Errorf("%s: invalid catalog size", path)
		}
		if !verifyCatalog(root, data, sig) || json.Unmarshal(data, dst) != nil {
			return fmt.Errorf("%s: invalid signed catalog", path)
		}
		return nil
	}
	const indexPath = "v1/index.json"
	data, sig, err, sigErr := fetchSignedPair(ctx, get, indexPath, catalogIndexBytes)
	if errors.Is(err, errStoreNotFound) {
		const path = "catalog.json"
		const limit = 512 << 10
		data, sig, err, sigErr := fetchSignedPair(ctx, get, path, limit)
		if err != nil {
			return nil, err
		}
		if sigErr != nil {
			return nil, sigErr
		}
		var legacy struct{ Games []catalogGame }
		if err := readSigned(path, data, sig, limit, &legacy); err != nil {
			return nil, err
		}
		return legacy.Games, nil
	}
	if err != nil {
		return nil, err
	}
	if sigErr != nil {
		return nil, sigErr
	}
	var index struct {
		catalogScope
		Pages, Total *int
	}
	if err := readSigned(indexPath, data, sig, catalogIndexBytes, &index); err != nil {
		return nil, err
	}
	if index.Format != 1 || !catalogRevision.MatchString(index.Revision) || index.Pages == nil || index.Total == nil {
		return nil, fmt.Errorf("%s: invalid index", indexPath)
	}
	pages, total := *index.Pages, *index.Total
	if pages < 0 || total < pages || total > catalogMaxGames || total > pages*catalogPageGames {
		return nil, fmt.Errorf("%s: invalid catalog counts", indexPath)
	}
	readScoped := func(ctx context.Context, path string, limit int, dst any, scope *catalogScope) error {
		data, sig, err, sigErr := fetchSignedPair(ctx, get, path, limit)
		if err != nil {
			return err
		}
		if sigErr != nil {
			return sigErr
		}
		if err := readSigned(path, data, sig, limit, dst); err != nil {
			return err
		}
		if scope.Format != 1 || scope.Revision != index.Revision {
			return fmt.Errorf("%s: catalog revision mismatch", path)
		}
		return nil
	}
	base := "v1/" + index.Revision
	pageRows, err := collectCatalog(ctx, pages, func(ctx context.Context, i int) ([]catalogSummary, error) {
		n := i + 1
		var page struct {
			catalogScope
			Page  int
			Games []catalogSummary
		}
		path := fmt.Sprintf("%s/pages/%d.json", base, n)
		if err := readScoped(ctx, path, catalogPageBytes, &page, &page.catalogScope); err != nil {
			return nil, err
		}
		if page.Page != n || len(page.Games) == 0 || len(page.Games) > catalogPageGames {
			return nil, fmt.Errorf("%s: invalid catalog page", path)
		}
		return page.Games, nil
	})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, total)
	var selected []catalogSummary
	for _, rows := range pageRows {
		if len(seen)+len(rows) > total {
			return nil, fmt.Errorf("%s: total does not match pages", indexPath)
		}
		for _, game := range rows {
			if !catalogGameID.MatchString(game.ID) || seen[game.ID] || game.Version == "" {
				return nil, fmt.Errorf("%s: invalid or duplicate game", indexPath)
			}
			seen[game.ID] = true
			if selectGame(game) {
				selected = append(selected, game)
			}
		}
	}
	if len(seen) != total {
		return nil, fmt.Errorf("%s: total does not match pages", indexPath)
	}
	return collectCatalog(ctx, len(selected), func(ctx context.Context, i int) (catalogGame, error) {
		summary := selected[i]
		var detail struct {
			catalogScope
			Game catalogGame
		}
		path := fmt.Sprintf("%s/games/%s.json", base, summary.ID)
		if err := readScoped(ctx, path, catalogGameBytes, &detail, &detail.catalogScope); err != nil {
			return catalogGame{}, err
		}
		game := detail.Game
		if game.ID != summary.ID || game.Version != summary.Version || game.Server != summary.Server || (game.Sessions != nil) != summary.Sessions {
			return catalogGame{}, fmt.Errorf("%s: catalog detail does not match summary", path)
		}
		return game, nil
	})
}
