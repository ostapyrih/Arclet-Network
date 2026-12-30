package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	studioReleases    = "https://github.com/ostapyrih/Arclet-Studio/releases"
	studioReleasesAPI = "https://api.github.com/repos/ostapyrih/Arclet-Studio/releases?per_page=50"
)

var studioInstallers = map[string]string{"windows": ".exe", "linux": ".deb", "macos-arm64": "-arm64.dmg", "macos-x64": "-x64.dmg"}

// studioDownloads sends a visitor to the newest Studio installer. Core and
// Desktop releases share one repository, so GitHub's "latest" link does not do.
type studioDownloads struct {
	api    string
	client *http.Client
	mu     sync.Mutex
	links  map[string]string
	next   time.Time
}

func (d *studioDownloads) read(ctx context.Context) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.api, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("releases: status %d", res.StatusCode)
	}
	var releases []struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			URL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&releases); err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, release := range releases {
		if release.Draft || release.Prerelease || !strings.HasPrefix(release.Tag, "desktop-v") {
			continue
		}
		// Each system publishes on its own, so the newest release may lack one.
		for system, suffix := range studioInstallers {
			for _, asset := range release.Assets {
				if links[system] == "" && strings.HasSuffix(asset.URL, suffix) &&
					strings.HasPrefix(asset.URL, studioReleases+"/download/"+release.Tag+"/") {
					links[system] = asset.URL
				}
			}
		}
	}
	return links, nil
}

func (d *studioDownloads) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	system := r.PathValue("system")
	if studioInstallers[system] == "" {
		http.NotFound(w, r)
		return
	}
	d.mu.Lock()
	if now := time.Now(); now.After(d.next) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		if links, err := d.read(ctx); err == nil {
			d.links, d.next = links, now.Add(10*time.Minute)
		} else {
			// Keep the last known installers while GitHub does not answer.
			d.next = now.Add(time.Minute)
		}
		cancel()
	}
	target := d.links[system]
	d.mu.Unlock()
	if target == "" {
		target = studioReleases
	}
	http.Redirect(w, r, target, http.StatusFound)
}
