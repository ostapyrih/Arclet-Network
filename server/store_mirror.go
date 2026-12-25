package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	storeFilesRoute = "/store/files/"
	storeAssetBytes = 4 << 20 // covers and screenshots
)

var storeFilePath = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)

// storeMirror is this server's own copy of the published Store: the signed
// catalog with every package and picture it names, under the same paths. The
// website and the API read it, so they keep working while GitHub is down.
// Set once in main, before requests are served; no directory means no copy.
var storeMirror mirroredStore

type mirroredStore struct{ dir string }

func openStoreMirror(dir string) (mirroredStore, error) {
	if dir == "" {
		return mirroredStore{}, nil
	}
	if !filepath.IsAbs(dir) {
		return mirroredStore{}, errors.New("ARCLET_STORE_DIR must be an absolute path")
	}
	return mirroredStore{dir}, os.MkdirAll(dir, 0o755)
}

func (m mirroredStore) file(name string) string {
	return filepath.Join(m.dir, filepath.FromSlash(name))
}

// read reports false until the copy holds a complete catalog.
func (m mirroredStore) read(name string, limit int) ([]byte, bool, error) {
	if m.dir == "" || !storeFilePath.MatchString(name) {
		return nil, false, nil
	}
	if _, err := os.Stat(m.file(signedCatalogIndexPath)); err != nil {
		return nil, false, nil
	}
	f, err := os.Open(m.file(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, fmt.Errorf("%s: %w", name, errStoreNotFound)
	}
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	return data, true, err
}

func (m mirroredStore) write(name string, data []byte) error {
	return m.copy(name, bytes.NewReader(data), int64(len(data)), "")
}

// copy replaces a file only with complete contents of the expected digest. It
// never holds them in memory: a package can be larger than that.
func (m mirroredStore) copy(name string, src io.Reader, limit int64, sum string) error {
	dst := m.file(name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	hash := sha512.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(src, limit+1))
	if err = errors.Join(err, tmp.Chmod(0o644), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if n == 0 || n > limit || sum != "" && hex.EncodeToString(hash.Sum(nil)) != sum {
		return fmt.Errorf("%s: %w", name, errInvalidCatalog)
	}
	return os.Rename(tmp.Name(), dst)
}

// update copies a new catalog. The index is written last, so readers move to a
// revision only when everything it names is here. Earlier files stay.
func (m mirroredStore) update(ctx context.Context, remote signedCatalogReader, open func(context.Context, string) (io.ReadCloser, error)) error {
	idx, raw, err := remote.index(ctx)
	if err != nil {
		return err
	}
	if have, err := os.ReadFile(m.file(signedCatalogIndexPath)); err == nil && bytes.Equal(have, raw) {
		return nil
	}
	assets := map[string]string{} // path: SHA-512, empty when the catalog has none
	document := func(name string, limit int) ([]byte, error) {
		var v struct{ Revision string }
		data, err := remote.signed(ctx, name, limit, &v)
		if err != nil {
			return nil, err
		}
		if v.Revision != idx.Revision {
			return nil, errInvalidCatalog
		}
		sig, err := remote.get(ctx, name+".sig", 200)
		if err != nil {
			return nil, err
		}
		if !verifyCatalog(remote.root, data, sig) {
			return nil, errInvalidCatalog
		}
		var tree any
		if err = json.Unmarshal(data, &tree); err != nil {
			return nil, err
		}
		if err = storeAssets(tree, assets); err != nil {
			return nil, err
		}
		return data, errors.Join(m.write(name, data), m.write(name+".sig", sig))
	}
	prefix := "v1/" + idx.Revision + "/"
	if _, err = document(prefix+"system.json", catalogGameBytes); err != nil {
		return err
	}
	for n := 1; n <= *idx.Pages; n++ {
		games, _, err := remote.page(ctx, idx, n)
		if err != nil {
			return err
		}
		if _, err = document(fmt.Sprintf("%spages/%d.json", prefix, n), catalogPageBytes); err != nil {
			return err
		}
		for _, g := range games {
			if _, err = document(prefix+"games/"+g.ID+".json", catalogGameBytes); err != nil {
				return err
			}
		}
	}
	for name, sum := range assets {
		if m.has(name, sum) {
			continue
		}
		limit := int64(storeAssetBytes)
		if sum != "" {
			limit = arcPackageMaxBytes
		}
		body, err := open(ctx, name)
		if err != nil {
			return err
		}
		err = m.copy(name, body, limit, sum)
		body.Close()
		if err != nil {
			return err
		}
	}
	sig, err := remote.get(ctx, signedCatalogIndexPath+".sig", 200)
	if err != nil {
		return err
	}
	if !verifyCatalog(remote.root, raw, sig) {
		return errInvalidCatalog // published again meanwhile; the next round copies it
	}
	if err = errors.Join(m.write(signedCatalogIndexPath+".sig", sig), m.write(signedCatalogIndexPath, raw)); err == nil {
		log.Print("Store copy updated to ", idx.Revision[:12])
	}
	return err
}

func (m mirroredStore) has(name, sum string) bool {
	f, err := os.Open(m.file(name))
	if err != nil {
		return false
	}
	defer f.Close()
	if sum == "" {
		return true
	}
	hash := sha512.New()
	_, err = io.Copy(hash, f)
	return err == nil && hex.EncodeToString(hash.Sum(nil)) == sum
}

// storeAssets collects every address inside the Store from a signed document.
func storeAssets(v any, out map[string]string) error {
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			if err := storeAssets(item, out); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, item := range v {
			if key == "url" {
				if s, ok := item.(string); ok && strings.HasPrefix(s, storeSite) {
					sum, _ := v["sha512"].(string)
					if !buildHash.MatchString(sum) || !storeFilePath.MatchString(strings.TrimPrefix(s, storeSite)) {
						return errInvalidCatalog
					}
					out[strings.TrimPrefix(s, storeSite)] = sum
					continue
				}
			}
			if err := storeAssets(item, out); err != nil {
				return err
			}
		}
	case string:
		if name, ok := strings.CutPrefix(v, storeSite); ok {
			if !storeFilePath.MatchString(name) {
				return errInvalidCatalog
			}
			if _, known := out[name]; !known {
				out[name] = ""
			}
		}
	}
	return nil
}

// storeFilesHTTP serves the copy. What it does not have yet comes from GitHub.
func storeFilesHTTP(m mirroredStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if !storeFilePath.MatchString(name) || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		// Pictures and packages are data, never pages of this site.
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Cache-Control", "public, max-age=300")
		if m.dir != "" {
			if f, err := os.Open(m.file(name)); err == nil {
				defer f.Close()
				if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
					if strings.HasSuffix(name, ".arc") || strings.HasSuffix(name, ".sig") {
						h.Set("Content-Type", "application/octet-stream")
					}
					http.ServeContent(w, r, name, st.ModTime(), f)
					return
				}
			}
		}
		http.Redirect(w, r, storeSite+name, http.StatusFound)
	}
}

func watchStoreMirror(m mirroredStore) {
	remote := configuredSignedCatalogReader()
	client := strictStoreCatalogClient()
	remote.get = func(ctx context.Context, path string, limit int) ([]byte, error) {
		return storeDownload(ctx, client, path, limit)
	}
	files := strictStoreCatalogClient()
	files.Timeout = 0 // the round has its own limit
	open := func(ctx context.Context, path string) (io.ReadCloser, error) { return storeOpen(ctx, files, path) }
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		if err := m.update(ctx, remote, open); err != nil {
			log.Print("Store copy: ", err)
		}
		cancel()
		time.Sleep(time.Minute)
	}
}
