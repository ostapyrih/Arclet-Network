package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"
)

const flashReleaseAPI = "https://api.github.com/repos/ostapyrih/Arclet/releases/latest"
const flashReleaseBase = "https://github.com/ostapyrih/Arclet/releases/download/"

var flashTag = regexp.MustCompile("^v[0-9]+\\.[0-9]+\\.[0-9]+$")
var flashBoards = []string{"breadboard-mono", "devkit-color", "gamepad-color", "heltec-v3", "h1-s3-r1", "kodeck-v05"}

type flashImage struct {
	Board  string `json:"board"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	URL    string `json:"-"`
}
type flashCatalog struct {
	Version string       `json:"version"`
	Images  []flashImage `json:"images"`
}
type flashReleases struct {
	api     string
	client  *http.Client
	mu      sync.Mutex
	current flashCatalog
	expires time.Time
}

func (f *flashReleases) catalog(ctx context.Context) (flashCatalog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Now().Before(f.expires) {
		return f.current, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.api, nil)
	if err != nil {
		return flashCatalog{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Arclet-Web-Flasher")
	res, err := f.client.Do(req)
	if err != nil {
		return flashCatalog{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return flashCatalog{}, fmt.Errorf("release status %d", res.StatusCode)
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
			Size   int64  `json:"size"`
		} `json:"assets"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&release); err != nil {
		return flashCatalog{}, err
	}
	if release.Draft || release.Prerelease || !flashTag.MatchString(release.Tag) {
		return flashCatalog{}, fmt.Errorf("invalid release")
	}
	catalog := flashCatalog{Version: release.Tag, Images: []flashImage{}}
	for _, board := range flashBoards {
		name := "factory-" + board + ".bin"
		for _, a := range release.Assets {
			if a.Name != name || a.URL != flashReleaseBase+release.Tag+"/"+name || a.Size <= 0 || a.Size > 16<<20 || len(a.Digest) != 71 || a.Digest[:7] != "sha256:" {
				continue
			}
			digest := a.Digest[7:]
			if _, err := hex.DecodeString(digest); err != nil {
				continue
			}
			catalog.Images = append(catalog.Images, flashImage{board, a.Size, digest, a.URL})
			break
		}
	}
	if len(catalog.Images) == 0 {
		return flashCatalog{}, fmt.Errorf("no factory images")
	}
	f.current, f.expires = catalog, time.Now().Add(10*time.Minute)
	return catalog, nil
}
func (f *flashReleases) getCatalog(w http.ResponseWriter, r *http.Request) {
	catalog, err := f.catalog(r.Context())
	if err != nil {
		http.Error(w, "firmware unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(catalog)
}
func (f *flashReleases) getImage(w http.ResponseWriter, r *http.Request) {
	catalog, err := f.catalog(r.Context())
	if err != nil {
		http.Error(w, "firmware unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.PathValue("version") != catalog.Version {
		http.NotFound(w, r)
		return
	}
	for _, image := range catalog.Images {
		if image.Board != r.PathValue("board") {
			continue
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, image.URL, nil)
		if err != nil {
			http.Error(w, "firmware unavailable", http.StatusServiceUnavailable)
			return
		}
		res, err := f.client.Do(req)
		if err != nil {
			http.Error(w, "firmware unavailable", http.StatusServiceUnavailable)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			http.Error(w, "firmware unavailable", http.StatusBadGateway)
			return
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, image.Size+1))
		sum := sha256.Sum256(data)
		if err != nil || int64(len(data)) != image.Size || hex.EncodeToString(sum[:]) != image.SHA256 {
			http.Error(w, "firmware verification failed", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(data)
		return
	}
	http.NotFound(w, r)
}
