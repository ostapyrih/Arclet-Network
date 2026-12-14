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
		var uid int64
		if r.Header.Get("Authorization") != "" {
			token := cliBearer(r)
			if token == "" || db.QueryRowContext(ctx, "SELECT account_id FROM developer_cli_tokens WHERE digest=$1 AND expires>now()", digest(token)).Scan(&uid) != nil {
				http.Error(w, "sign in with arclet login", 401)
				return
			}
		} else {
			var ok bool
			uid, ok = developerAccount(w, r, db)
			if !ok {
				return
			}
		}
		var in struct {
			Revision *int64         `json:"revision"`
			Services map[string]any `json:"services"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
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
		var out []byte
		const result = "json_build_object('services',services,'revision',services_revision)"
		var err error
		if in.Revision == nil {
			err = db.QueryRowContext(ctx, "SELECT "+result+" FROM developer_projects WHERE game=$1 AND owner_id=$2", game, uid).Scan(&out)
		} else {
			data, _ := json.Marshal(in.Services)
			err = db.QueryRowContext(ctx, `UPDATE developer_projects SET services=services||$3::jsonb,
    services_revision=services_revision+1,updated_at=now()
    WHERE game=$1 AND owner_id=$2 AND services_revision=$4 RETURNING `+result, game, uid, string(data), *in.Revision).Scan(&out)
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
