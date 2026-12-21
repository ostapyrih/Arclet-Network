package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"

	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	signedCatalogIndexPath = "v1/index.json"
	signedCatalogRoute     = "/api/v1/store/catalog/v1/"
	signedCatalogSchema    = "arclet-store-v1"
)

var (
	errInvalidCatalog       = errors.New("invalid or unavailable signed native Store catalog")
	signedCatalogPagePath   = regexp.MustCompile(`^([a-f0-9]{64})/pages/([1-9][0-9]{0,3})\.json$`)
	signedCatalogDetailPath = regexp.MustCompile(`^([a-f0-9]{64})/games/([a-z0-9][a-z0-9_-]{0,26})\.json$`)
)

type signedCatalogReader struct {
	root ed25519.PublicKey
	get  fetchFile
}

type signedCatalogIndex struct {
	catalogScope
	Pages, Total *int
	Date         string
	Schema       string
}

type signedCatalogSummary struct {
	catalogSummary
	Kind    string
	Targets map[string]signedCatalogPackage
}

// One console target of a release. Summary pages carry only its size.
type signedCatalogPackage struct {
	URL    string
	SHA512 string
	Build  string `json:"build_sha512"` // the reviewed build before the Store signed it
	Size   int64
}

func (p signedCatalogPackage) path() string { return strings.TrimPrefix(p.URL, storeSite) }

func signedCatalogTargets(targets map[string]signedCatalogPackage) bool {
	if len(targets) == 0 || len(targets) > 8 {
		return false
	}
	for target, p := range targets {
		if !catalogGameID.MatchString(target) || !signedCatalogBytes(p.Size) {
			return false
		}
	}
	return true
}

func sameCatalogTargets(summary, full map[string]signedCatalogPackage) bool {
	return maps.EqualFunc(summary, full, func(a, b signedCatalogPackage) bool { return a.Size == b.Size })
}

type signedCatalogGame struct {
	catalogGame
	Kind         string
	SessionValue json.RawMessage `json:"sessions"`
}

func strictStoreCatalogClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func configuredSignedCatalogReader() signedCatalogReader {
	root, _ := hex.DecodeString(storeRoot)
	client := strictStoreCatalogClient()
	return signedCatalogReader{root: root, get: func(ctx context.Context, path string, limit int) ([]byte, error) {
		return storeFetch(ctx, client, path, limit)
	}}
}

func (r signedCatalogReader) signed(ctx context.Context, name string, limit int, dst any) ([]byte, error) {
	data, sig, bodyErr, sigErr := fetchSignedPair(ctx, r.get, name, limit)
	if bodyErr != nil {
		return nil, fmt.Errorf("%s: %w", name, bodyErr)
	}
	if sigErr != nil {
		return nil, fmt.Errorf("%s.sig: %w", name, sigErr)
	}
	if len(data) == 0 || len(data) > limit || len(sig) != 200 ||
		!verifyCatalog(r.root, data, sig) || json.Unmarshal(data, dst) != nil {
		return nil, fmt.Errorf("%s: %w", name, errInvalidCatalog)
	}
	return data, nil
}

func (r signedCatalogReader) index(ctx context.Context) (signedCatalogIndex, []byte, error) {
	var v signedCatalogIndex
	raw, err := r.signed(ctx, signedCatalogIndexPath, catalogIndexBytes, &v)
	if err != nil {
		return v, nil, err
	}
	_, dateErr := time.Parse("2006-01-02", v.Date)
	if v.Format != 1 || v.Schema != signedCatalogSchema || !catalogRevision.MatchString(v.Revision) || dateErr != nil || v.Pages == nil || v.Total == nil ||
		*v.Pages < 0 || *v.Total < *v.Pages || *v.Total > catalogMaxGames || *v.Total > *v.Pages*catalogPageGames {
		return v, nil, errInvalidCatalog
	}
	return v, raw, nil
}

func nativeCatalogVersion(v string) bool {
	var a, b, c int
	n, err := fmt.Sscanf(v, "%d.%d.%d", &a, &b, &c)
	return err == nil && n == 3 && a >= 0 && a <= 255 && b >= 0 && b <= 255 && c >= 0 && c <= 255 &&
		v == fmt.Sprintf("%d.%d.%d", a, b, c)
}

var errCatalogEditionChanged = errors.New("The Store catalog changed. Refresh the listing before installing.")

// Admission is bound to the displayed edition, not just a reusable game ID.
// Read its immutable signed detail, then validate the live signed index last.
func (r signedCatalogReader) admitInstall(ctx context.Context, in request) error {
	if !catalogRevision.MatchString(in.CatalogRevision) || !catalogGameID.MatchString(in.Game) || in.Version == nil || *in.Version < 0 || *in.Version > 0xffffff {
		return errCatalogEditionChanged
	}
	idx, _, err := r.index(ctx)
	if err != nil {
		return err
	}
	if idx.Revision != in.CatalogRevision {
		return errCatalogEditionChanged
	}
	g, _, err := r.detail(ctx, idx, in.Game)
	if errors.Is(err, errStoreNotFound) {
		return errCatalogEditionChanged
	}
	if err != nil {
		return err
	}
	version := *in.Version
	if g.Version != fmt.Sprintf("%d.%d.%d", version>>16, version>>8&255, version&255) {
		return errCatalogEditionChanged
	}
	idx, _, err = r.index(ctx)
	if err != nil {
		return err
	}
	if idx.Revision != in.CatalogRevision {
		return errCatalogEditionChanged
	}
	return nil
}

func signedCatalogKind(kind string) bool { return kind == "" || kind == "game" }
func signedCatalogBytes(n int64) bool    { return n > 0 && n <= arcPackageMaxBytes }

func (r signedCatalogReader) page(ctx context.Context, idx signedCatalogIndex, n int) ([]signedCatalogSummary, []byte, error) {
	if n < 1 || n > *idx.Pages {
		return nil, nil, errInvalidCatalog
	}
	var v struct {
		catalogScope
		Page  int
		Games []signedCatalogSummary
	}
	file := fmt.Sprintf("v1/%s/pages/%d.json", idx.Revision, n)
	raw, err := r.signed(ctx, file, catalogPageBytes, &v)
	if err != nil {
		return nil, nil, err
	}
	if v.Format != 1 || v.Revision != idx.Revision || v.Page != n || len(v.Games) == 0 || len(v.Games) > catalogPageGames {
		return nil, nil, errInvalidCatalog
	}
	seen := map[string]bool{}
	for _, g := range v.Games {
		if !catalogGameID.MatchString(g.ID) || seen[g.ID] || !nativeCatalogVersion(g.Version) ||
			!signedCatalogKind(g.Kind) || !signedCatalogTargets(g.Targets) {
			return nil, nil, errInvalidCatalog
		}
		seen[g.ID] = true
	}
	return v.Games, raw, nil
}

func signedCatalogPackageURL(s string) bool {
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

func (r signedCatalogReader) detail(ctx context.Context, idx signedCatalogIndex, id string) (signedCatalogGame, []byte, error) {
	var v struct {
		catalogScope
		Game signedCatalogGame
	}
	if !catalogGameID.MatchString(id) {
		return v.Game, nil, errInvalidCatalog
	}
	file := fmt.Sprintf("v1/%s/games/%s.json", idx.Revision, id)
	raw, err := r.signed(ctx, file, catalogGameBytes, &v)
	if err != nil {
		return v.Game, nil, err
	}
	g := v.Game
	// The Store's canonical publisher can preserve explicit false from an
	// older listing. It is equivalent to absent/null, not a policy object.
	if s := string(g.SessionValue); s != "" && s != "null" && s != "false" {
		if json.Unmarshal(g.SessionValue, &g.catalogGame.Sessions) != nil || g.catalogGame.Sessions == nil {
			return g, nil, errInvalidCatalog
		}
	}
	if v.Format != 1 || v.Revision != idx.Revision || g.ID != id || !signedCatalogKind(g.Kind) || !nativeCatalogVersion(g.Version) ||
		!signedCatalogTargets(g.Targets) || g.ReviewID < 1 || g.ListingReviewID < 0 || !buildHash.MatchString(g.SourceDigest) {
		return g, nil, errInvalidCatalog
	}
	for _, part := range g.Targets {
		if !buildHash.MatchString(part.SHA512) || !buildHash.MatchString(part.Build) || !signedCatalogPackageURL(part.URL) {
			return g, nil, errInvalidCatalog
		}
	}
	return g, raw, nil
}

// Reconciliation verifies every summary page and only the pending native
// details. No database update can use a partial or mixed revision.
func (r signedCatalogReader) games(ctx context.Context, selectGame func(catalogSummary) bool) ([]catalogGame, error) {
	index, _, err := r.index(ctx)
	if err != nil {
		return nil, err
	}
	pages, err := collectCatalog(ctx, *index.Pages, func(ctx context.Context, i int) ([]signedCatalogSummary, error) {
		rows, _, err := r.page(ctx, index, i+1)
		return rows, err
	})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, *index.Total)
	var selected []signedCatalogSummary
	for _, page := range pages {
		for _, g := range page {
			if seen[g.ID] || len(seen) >= *index.Total {
				return nil, errInvalidCatalog
			}
			seen[g.ID] = true
			if selectGame(g.catalogSummary) {
				selected = append(selected, g)
			}
		}
	}
	if len(seen) != *index.Total {
		return nil, errInvalidCatalog
	}
	return collectCatalog(ctx, len(selected), func(ctx context.Context, i int) (catalogGame, error) {
		s := selected[i]
		full, _, err := r.detail(ctx, index, s.ID)
		if err != nil {
			return catalogGame{}, err
		}
		if full.Version != s.Version || !sameCatalogTargets(s.Targets, full.Targets) || full.Server != s.Server || (full.Sessions != nil) != s.Sessions {
			return catalogGame{}, errInvalidCatalog
		}
		return full.catalogGame, nil
	})
}

// Public browsing relies on the fixed same-origin Network proxy to verify
// each catalog document. It never proxies a package, driver, system or arbitrary URL.
func signedCatalogHTTP(r signedCatalogReader) http.Handler {
	slots := make(chan struct{}, 8)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		file := req.PathValue("document")
		w.Header().Set("X-Arclet-Store-Protocol", "1")
		page, detail := signedCatalogPagePath.FindStringSubmatch(file), signedCatalogDetailPath.FindStringSubmatch(file)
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
			// Every upstream error fails closed.
			http.Error(w, "signed catalog unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Write(raw)
	})
}
