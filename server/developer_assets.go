package main

import (
	"bytes"
	"crypto/sha512"
	"database/sql"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var assetSlot = regexp.MustCompile(`^(cover|icon|screen[1-6])$`)
var assetName = regexp.MustCompile(`^[a-f0-9]{128}\.(png|jpeg)$`)

func screenshotSlot(slot string) bool {
	return strings.HasPrefix(slot, "screen") && assetSlot.MatchString(slot)
}

func developerAssets(db *sql.DB, slots chan struct{}) http.Handler {
	store := privateBuildStore()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := sdkAccount(w, r, db)
		cli := r.Header.Get("Authorization") != ""
		if !ok {
			return
		}
		game, key := r.PathValue("game"), r.PathValue("key")
		upload := r.Method == http.MethodPost
		if !projectID.MatchString(game) || upload && !assetSlot.MatchString(key) || !upload && !assetName.MatchString(key) {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()
		var allowed bool
		var err error
		if upload {
			if r.Header.Get("Content-Type") != "application/octet-stream" {
				http.Error(w, "expected image bytes", http.StatusUnsupportedMediaType)
				return
			}
			err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_projects WHERE game=$1 AND owner_id=$2)`,
				game, uid).Scan(&allowed)
		} else {
			err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM developer_projects p WHERE p.game=$1 AND
			 (NOT $4 OR p.owner_id=$2) AND (((p.owner_id=$2 OR EXISTS(SELECT FROM developer_testers WHERE project=p.game AND account_id=$2))
			  AND EXISTS(SELECT FROM jsonb_each_text(p.assets) WHERE value=$3)
			 OR (p.owner_id=$2 OR EXISTS(SELECT FROM developer_reviewers WHERE account_id=$2))
			  AND EXISTS(SELECT FROM developer_submissions s, jsonb_each_text(s.assets)
			   WHERE s.project=p.game AND value=$3 AND (p.owner_id=$2 OR s.status IN ('review','approved'))))))`,
				game, uid, key, cli).Scan(&allowed)
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if !allowed {
			http.NotFound(w, r)
			return
		}
		if store.client == nil {
			http.Error(w, "private GitHub storage is not configured", http.StatusServiceUnavailable)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return
		}
		path := "/contents/assets/" + game + "/"
		if !upload {
			blob, err := store.fetch(ctx, path+key, 1<<20)
			format := strings.SplitN(key, ".", 2)
			if err != nil || fmt.Sprintf("%x", sha512.Sum512(blob)) != format[0] {
				http.Error(w, "image unavailable", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "image/"+format[1])
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Write(blob)
			return
		}
		blob, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "images must be 1 MiB or smaller", http.StatusRequestEntityTooLarge)
			return
		}
		info, format, err := image.DecodeConfig(bytes.NewReader(blob))
		if err != nil || info.Width < 1 || info.Height < 1 || info.Width > 2048 || info.Height > 2048 ||
			format != "png" && format != "jpeg" {
			http.Error(w, "expected PNG or JPEG up to 2048×2048 pixels", http.StatusUnprocessableEntity)
			return
		}
		if _, _, err := image.Decode(bytes.NewReader(blob)); err != nil {
			http.Error(w, "image is damaged", http.StatusUnprocessableEntity)
			return
		}
		name := fmt.Sprintf("%x.%s", sha512.Sum512(blob), format)
		if err = store.put(ctx, path+name, blob); err != nil {
			http.Error(w, "GitHub could not store the image; retry shortly", http.StatusBadGateway)
			return
		}
		if cli {
			if _, err = db.ExecContext(ctx, "INSERT INTO developer_sdk_images VALUES($1,$2) ON CONFLICT DO NOTHING", game, name); err != nil {
				http.Error(w, "cannot stage image", 503)
				return
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(name))
			return
		}
		if _, err = db.ExecContext(ctx, `UPDATE developer_projects SET services_revision=services_revision+1,
		 listing_removed_assets=array_remove(listing_removed_assets,$3::text),assets=jsonb_set(assets,ARRAY[$3::text],to_jsonb($4::text))
		 WHERE game=$1 AND owner_id=$2`, game, uid, key, name); err != nil {
			http.Error(w, "could not record the image; retry shortly", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
