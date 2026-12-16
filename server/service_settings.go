package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
)

// Only developer-owned draft settings. Published policy comes from the signed build.
func serviceSettings(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		game := r.PathValue("game")
		if !projectID.MatchString(game) || r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "invalid request", 400)
			return
		}
		ctx := r.Context()
		uid, ok := sdkAccount(w, r, db)
		if !ok {
			return
		}
		var in struct {
			Listing  *sdkListing     `json:"listing"`
			Manifest json.RawMessage `json:"manifest"`
			Revision *int64          `json:"revision"`
			Services map[string]any  `json:"services"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || (in.Revision == nil) != (in.Services == nil) {
			http.Error(w, "invalid settings", 400)
			return
		}
		for k, v := range in.Services {
			switch k {
			case "matches", "runtime", "storage", "cloud", "awards":
				if _, ok := v.(bool); ok {
					continue
				}
			}
			http.Error(w, "invalid service", 400)
			return
		}
		if in.Manifest != nil && (in.Revision == nil || !validSDKManifest(in.Manifest)) {
			http.Error(w, "invalid SDK manifest", 400)
			return
		}
		// Older SDKs sent a cloud hint. Save sync is always handled by the OS.
		delete(in.Services, "cloud")
		var listing string
		if in.Listing != nil {
			if in.Revision == nil || !in.Listing.valid() {
				http.Error(w, "invalid listing", 400)
				return
			}
			data, _ := json.Marshal(in.Listing)
			listing = string(data)
		}
		var out []byte
		const result = `json_build_object('manifest',sdk_manifest,'services',services-'cloud','revision',services_revision,
 'listing',json_build_object('name',json_build_object('en',title_en,'uk',title),
 'description',json_build_object('en',description_en,'uk',description),'assets',assets,'genre',genre))`
		var err error
		if in.Revision == nil {
			err = db.QueryRowContext(ctx, "SELECT "+result+" FROM developer_projects WHERE game=$1 AND owner_id=$2", game, uid).Scan(&out)
		} else {
			data, _ := json.Marshal(in.Services)
			err = db.QueryRowContext(ctx, `WITH draft AS (SELECT nullif($6::text,'')::jsonb AS doc)
 UPDATE developer_projects SET services=(services-'cloud')||$3::jsonb,
 sdk_manifest=coalesce(nullif($5::text,'')::jsonb,sdk_manifest),
 title=CASE WHEN doc IS NULL THEN title ELSE coalesce(doc->'name'->>'uk','') END,
 title_en=CASE WHEN doc IS NULL THEN title_en ELSE coalesce(doc->'name'->>'en','') END,
 description=CASE WHEN doc IS NULL THEN description ELSE coalesce(doc->'description'->>'uk','') END,
 description_en=CASE WHEN doc IS NULL THEN description_en ELSE coalesce(doc->'description'->>'en','') END,
 genre=coalesce(doc->>'genre',genre),
 listing_removed_assets=ARRAY(SELECT slot FROM unnest(listing_removed_assets) slot
   WHERE NOT coalesce(doc->'assets' ? slot,false)),
 assets=coalesce(doc->'assets',assets), services_revision=services_revision+1,updated_at=now()
 FROM draft WHERE game=$1 AND owner_id=$2 AND services_revision=$4 AND NOT EXISTS(
 SELECT FROM jsonb_each_text(doc->'assets') a WHERE NOT EXISTS(
 SELECT FROM jsonb_each_text(assets) b WHERE b.value=a.value)
 AND NOT EXISTS(SELECT FROM developer_sdk_images i WHERE i.game=$1 AND i.filename=a.value))
 RETURNING `+result, game, uid, string(data), *in.Revision, string(in.Manifest), listing).Scan(&out)
			if err == sql.ErrNoRows {
				http.Error(w, "refresh settings", 409)
				return
			}
		}
		if err == sql.ErrNoRows {
			http.Error(w, "project unavailable", 404)
			return
		}
		if err != nil {
			http.Error(w, "settings unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}
}

func sdkAccount(w http.ResponseWriter, r *http.Request, db *sql.DB) (int64, bool) {
	if r.Header.Get("Authorization") == "" {
		return developerAccount(w, r, db)
	}
	w.Header().Set("Cache-Control", "no-store")
	token := cliBearer(r)
	var uid int64
	if token == "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" || db.QueryRowContext(r.Context(), "SELECT account_id FROM developer_cli_tokens WHERE digest=$1 AND expires>now()", digest(token)).Scan(&uid) != nil {
		http.Error(w, "sign in with arclet login", 401)
		return 0, false
	}
	return uid, true
}
