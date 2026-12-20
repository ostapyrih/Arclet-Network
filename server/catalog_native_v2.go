package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	nativeV2IndexPath = "v2/index.json"
	nativeV2Route     = "/api/v1/store/native-v2/"
	nativeV2MaxBytes  = 128 << 20 // final signed bytes, not uploaded source bytes
)

var (
	errNativeCatalogV2 = errors.New("invalid or unavailable signed native Store catalog")
	nativeV2PagePath   = regexp.MustCompile(`^([a-f0-9]{64})/pages/([1-9][0-9]{0,3})\.json$`)
	nativeV2DetailPath = regexp.MustCompile(`^([a-f0-9]{64})/games/([a-z0-9][a-z0-9_-]{0,26})\.json$`)
)

type nativeV2Reader struct {
	root ed25519.PublicKey
	get  fetchFile
}

type nativeV2Index struct {
	catalogScope
	Pages, Total *int
	Date         string
}

type nativeV2Summary struct {
	catalogSummary
	Kind string
	Size int
}

type nativeV2Package struct {
	URL, SHA512 string
	Size        int
}

type nativeV2Game struct {
	catalogGame
	Kind         string
	URL          string
	SessionValue json.RawMessage            `json:"sessions"`
	Downloads    map[string]nativeV2Package `json:"downloads"`
}

func storeNativeV2ReadEnabled() bool      { return os.Getenv("ARCLET_STORE_V2_READ") == "1" }
func storeNativeV2ReconcileEnabled() bool { return os.Getenv("ARCLET_STORE_V2_RECONCILE") == "1" }

func strictStoreCatalogClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func configuredNativeV2Reader() nativeV2Reader {
	root, _ := hex.DecodeString(storeRoot)
	client := strictStoreCatalogClient()
	return nativeV2Reader{root: root, get: func(ctx context.Context, path string, limit int) ([]byte, error) {
		return storeFetch(ctx, client, path, limit)
	}}
}

func (r nativeV2Reader) signed(ctx context.Context, name string, limit int, dst any) ([]byte, error) {
	data, sig, bodyErr, sigErr := fetchSignedPair(ctx, r.get, name, limit)
	if bodyErr != nil || sigErr != nil || len(data) == 0 || len(data) > limit || len(sig) != 200 ||
		!verifyCatalog(r.root, data, sig) || json.Unmarshal(data, dst) != nil {
		return nil, fmt.Errorf("%s: %w", name, errNativeCatalogV2)
	}
	return data, nil
}

func (r nativeV2Reader) index(ctx context.Context) (nativeV2Index, []byte, error) {
	var v nativeV2Index
	raw, err := r.signed(ctx, nativeV2IndexPath, catalogIndexBytes, &v)
	if err != nil {
		return v, nil, err
	}
	_, dateErr := time.Parse("2006-01-02", v.Date)
	if v.Format != 2 || !catalogRevision.MatchString(v.Revision) || dateErr != nil || v.Pages == nil || v.Total == nil ||
		*v.Pages < 0 || *v.Total < *v.Pages || *v.Total > catalogMaxGames || *v.Total > *v.Pages*catalogPageGames {
		return v, nil, errNativeCatalogV2
	}
	return v, raw, nil
}

func nativeCatalogVersion(v string) bool {
	var a, b, c int
	n, err := fmt.Sscanf(v, "%d.%d.%d", &a, &b, &c)
	return err == nil && n == 3 && a >= 0 && a <= 255 && b >= 0 && b <= 255 && c >= 0 && c <= 255 &&
		v == fmt.Sprintf("%d.%d.%d", a, b, c)
}

func nativeV2Kind(kind string) bool { return kind == "" || kind == "game" }
func nativeV2Bytes(n int) bool      { return n > 0 && n <= nativeV2MaxBytes }

func (r nativeV2Reader) page(ctx context.Context, idx nativeV2Index, n int) ([]nativeV2Summary, []byte, error) {
	if n < 1 || n > *idx.Pages {
		return nil, nil, errNativeCatalogV2
	}
	var v struct {
		catalogScope
		Page  int
		Games []nativeV2Summary
	}
	file := fmt.Sprintf("v2/%s/pages/%d.json", idx.Revision, n)
	raw, err := r.signed(ctx, file, catalogPageBytes, &v)
	if err != nil {
		return nil, nil, err
	}
	if v.Format != 2 || v.Revision != idx.Revision || v.Page != n || len(v.Games) == 0 || len(v.Games) > catalogPageGames {
		return nil, nil, errNativeCatalogV2
	}
	seen := map[string]bool{}
	for _, g := range v.Games {
		if !catalogGameID.MatchString(g.ID) || seen[g.ID] || !nativeCatalogVersion(g.Version) ||
			!nativeV2Kind(g.Kind) || !nativeV2Bytes(g.Size) {
			return nil, nil, errNativeCatalogV2
		}
		seen[g.ID] = true
	}
	return v.Games, raw, nil
}

func nativeV2PackageURL(s string) bool {
	if len(s) > 512 || !strings.HasPrefix(s, storeSite+"games/") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host != "ostapyrih.github.io" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !strings.HasPrefix(u.Path, "/Arclet-Store/games/") ||
		strings.Contains(u.Path, "\\") || path.Clean(u.Path) != u.Path || !strings.HasSuffix(u.Path, ".arc") {
		return false
	}
	return strings.IndexFunc(u.Path, func(c rune) bool { return c < 33 || c == 127 }) < 0
}

func (r nativeV2Reader) detail(ctx context.Context, idx nativeV2Index, id string) (nativeV2Game, []byte, error) {
	var v struct {
		catalogScope
		Game nativeV2Game
	}
	if !catalogGameID.MatchString(id) {
		return v.Game, nil, errNativeCatalogV2
	}
	file := fmt.Sprintf("v2/%s/games/%s.json", idx.Revision, id)
	raw, err := r.signed(ctx, file, catalogGameBytes, &v)
	if err != nil {
		return v.Game, nil, err
	}
	g := v.Game
	// The Store's canonical publisher can preserve explicit false from an
	// older listing. It is equivalent to absent/null, not a policy object.
	if s := string(g.SessionValue); s != "" && s != "null" && s != "false" {
		if json.Unmarshal(g.SessionValue, &g.catalogGame.Sessions) != nil || g.catalogGame.Sessions == nil {
			return g, nil, errNativeCatalogV2
		}
	}
	if v.Format != 2 || v.Revision != idx.Revision || g.ID != id || !nativeV2Kind(g.Kind) || !nativeCatalogVersion(g.Version) ||
		!nativeV2Bytes(g.Size) || !buildHash.MatchString(g.SHA512) || !nativeV2PackageURL(g.URL) || len(g.Downloads) > 8 ||
		g.ReviewID < 0 || g.ListingReviewID < 0 || (g.BuildHash != "" && !buildHash.MatchString(g.BuildHash)) ||
		(g.ReviewID > 0 && g.BuildHash == "") {
		return g, nil, errNativeCatalogV2
	}
	for arch, part := range g.Downloads {
		if !catalogGameID.MatchString(arch) || !nativeV2Bytes(part.Size) || !buildHash.MatchString(part.SHA512) ||
			!nativeV2PackageURL(part.URL) {
			return g, nil, errNativeCatalogV2
		}
	}
	return g, raw, nil
}

// Reconciliation verifies every summary page and only the pending native
// details. No database update can use a partial or mixed revision.
func (r nativeV2Reader) games(ctx context.Context, selectGame func(catalogSummary) bool) ([]catalogGame, error) {
	index, _, err := r.index(ctx)
	if err != nil {
		return nil, err
	}
	pages, err := collectCatalog(ctx, *index.Pages, func(ctx context.Context, i int) ([]nativeV2Summary, error) {
		rows, _, err := r.page(ctx, index, i+1)
		return rows, err
	})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, *index.Total)
	var selected []nativeV2Summary
	for _, page := range pages {
		for _, g := range page {
			if seen[g.ID] || len(seen) >= *index.Total {
				return nil, errNativeCatalogV2
			}
			seen[g.ID] = true
			if selectGame(g.catalogSummary) {
				selected = append(selected, g)
			}
		}
	}
	if len(seen) != *index.Total {
		return nil, errNativeCatalogV2
	}
	return collectCatalog(ctx, len(selected), func(ctx context.Context, i int) (catalogGame, error) {
		s := selected[i]
		full, _, err := r.detail(ctx, index, s.ID)
		if err != nil {
			return catalogGame{}, err
		}
		if full.Version != s.Version || full.Size != s.Size || full.Server != s.Server || (full.Sessions != nil) != s.Sessions {
			return catalogGame{}, errNativeCatalogV2
		}
		return full.catalogGame, nil
	})
}

// Public browsing relies on the fixed same-origin Network proxy to verify
// each v2 document. It never proxies a package, driver, system or arbitrary URL.
func nativeV2HTTP(r nativeV2Reader, enabled bool) http.Handler {
	slots := make(chan struct{}, 8)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		file := req.PathValue("document")
		if !enabled {
			if file == "index.json" && req.URL.RawQuery == "" {
				w.WriteHeader(http.StatusNoContent)
			} else {
				http.NotFound(w, req)
			}
			return
		}
		w.Header().Set("X-Arclet-Store-Protocol", "2")
		page, detail := nativeV2PagePath.FindStringSubmatch(file), nativeV2DetailPath.FindStringSubmatch(file)
		if req.URL.RawQuery != "" || (file != "index.json" && page == nil && detail == nil) {
			http.NotFound(w, req)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "catalog busy", http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(req.Context(), 12*time.Second)
		defer cancel()
		index, raw, err := r.index(ctx)
		if err == nil && file != "index.json" {
			revision := ""
			if page != nil {
				revision = page[1]
			} else {
				revision = detail[1]
			}
			if revision != index.Revision {
				http.Error(w, "catalog revision changed", http.StatusConflict)
				return
			}
			if page != nil {
				n, _ := strconv.Atoi(page[2])
				_, raw, err = r.page(ctx, index, n)
			} else {
				_, raw, err = r.detail(ctx, index, detail[2])
			}
		}
		if err != nil {
			// A missing upstream v2 index is a failure, never an opt-out.
			http.Error(w, "signed catalog unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Write(raw)
	})
}
