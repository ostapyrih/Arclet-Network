package main

import (
	"context"
	"crypto/ed25519"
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

// storeFetch reads this server's copy of the Store, or GitHub without one.
func storeFetch(ctx context.Context, client *http.Client, path string, limit int) ([]byte, error) {
	if data, ok, err := storeMirror.read(path, limit); ok {
		return data, err
	}
	return storeDownload(ctx, client, path, limit)
}

func storeDownload(ctx context.Context, client *http.Client, path string, limit int) ([]byte, error) {
	body, err := storeOpen(ctx, client, path)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, int64(limit)+1))
}

func storeOpen(ctx context.Context, client *http.Client, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, storeSite+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusOK {
		return response.Body, nil
	}
	response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", path, errStoreNotFound)
	}
	return nil, fmt.Errorf("%s: Store HTTP %d", path, response.StatusCode)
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

// Fetch the public document and detached signature together. The body
// and signature are both required. Always wait for both fetches.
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
// returned on a partial failure. There is no legacy endpoint or fallback.
func readStoreGames(ctx context.Context, root ed25519.PublicKey, get fetchFile, selectGame func(catalogSummary) bool) ([]catalogGame, error) {
	return (signedCatalogReader{root: root, get: get}).games(ctx, selectGame)
}
