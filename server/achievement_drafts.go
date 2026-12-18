package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

const awardIconInputLimit = 128 << 10
const awardDraftLimit = 128

type draftDeclaration struct {
	Code  string `json:"id"`
	Title string `json:"title"`
	Goal  int32  `json:"goal"`
}

type awardDraft struct {
	Code          string `json:"code"`
	NameEN        string `json:"name_en"`
	NameUK        string `json:"name_uk"`
	DescriptionEN string `json:"description_en"`
	DescriptionUK string `json:"description_uk"`
	Secret        bool   `json:"secret"`
	Goal          int32  `json:"goal"`
	HasIcon       bool   `json:"has_icon"`
	Revision      int64  `json:"revision"`
}

type awardDraftEdit struct {
	Code          string `json:"code"`
	NameEN        string `json:"name_en"`
	NameUK        string `json:"name_uk"`
	DescriptionEN string `json:"description_en"`
	DescriptionUK string `json:"description_uk"`
	Secret        bool   `json:"secret"`
	Goal          int32  `json:"goal"`
	Revision      int64  `json:"revision"`
	Icon          []byte `json:"icon,omitempty"`
	RemoveIcon    bool   `json:"remove_icon,omitempty"`
}

func declarationsForDrafts(raw []byte) ([]draftDeclaration, error) {
	defs := []draftDeclaration{}
	if err := json.Unmarshal(raw, &defs); err != nil {
		return nil, err
	}
	if defs == nil {
		return []draftDeclaration{}, nil
	}
	for i := range defs {
		if defs[i].Goal == 0 {
			defs[i].Goal = 1
		}
	}
	return defs, nil
}

func (d *awardDraftEdit) validate() bool {
	d.NameEN, d.NameUK = strings.TrimSpace(d.NameEN), strings.TrimSpace(d.NameUK)
	d.DescriptionEN, d.DescriptionUK = strings.TrimSpace(d.DescriptionEN), strings.TrimSpace(d.DescriptionUK)
	if d.NameEN == "" || !awardCode.MatchString(d.Code) || d.Goal < 1 || d.Revision < 0 ||
		d.RemoveIcon && d.Icon != nil {
		return false
	}
	for i, value := range []string{d.NameEN, d.NameUK, d.DescriptionEN, d.DescriptionUK} {
		limit := 96
		if i >= 2 {
			limit = 640
		}
		if len(value) > limit || !utf8.ValidString(value) || strings.IndexFunc(value, func(r rune) bool {
			return unicode.IsControl(r) && !(i >= 2 && (r == '\n' || r == '\r' || r == '\t'))
		}) >= 0 {
			return false
		}
	}
	return true
}

func normalizeAwardIcon(blob []byte) ([]byte, error) {
	if len(blob) == 0 || len(blob) > awardIconInputLimit {
		return nil, errDenied
	}
	cfg, fmt, err := image.DecodeConfig(bytes.NewReader(blob))
	if err != nil || cfg.Width < 1 || cfg.Width != cfg.Height || cfg.Width > 256 || fmt != "jpeg" && fmt != "png" {
		return nil, errDenied
	}
	im, _, err := image.Decode(bytes.NewReader(blob))
	if err != nil {
		return nil, errDenied
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		return nil, err
	}
	if buf.Len() > 288<<10 {
		return nil, errDenied
	}
	return buf.Bytes(), nil
}

func writeAwardDraftJSON(w http.ResponseWriter, res any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

// This handler can only manipulate private presentation drafts. A mutable SDK
// manifest and historical account sync rows cannot prove what a reviewed .arc
// declares. Only the separate release-bound publication route can publish.
func achievementDrafts(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := developerAccount(w, r, db)
		if !ok {
			return
		}
		realm, err := scopedServicesQuery(r)
		if err != nil {
			http.Error(w, "invalid environment", 400)
			return
		}
		if realm != "" && (realm != realmDevelopment || !(productionServicesDeployment() || developmentServicesDeployment())) {
			http.Error(w, "achievements unavailable in this environment", 409)
			return
		}
		game := r.PathValue("game")
		if !projectID.MatchString(game) {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()
		const known = "SELECT coalesce(sdk_manifest->'achievements','[]') FROM developer_projects WHERE game=$1 AND owner_id=$2"
		var unavail = func() { http.Error(w, "unavailable", http.StatusServiceUnavailable) }
		var raw []byte
		if r.Method == http.MethodGet {
			if code := r.PathValue("code"); code != "" {
				if !awardCode.MatchString(code) {
					http.NotFound(w, r)
					return
				}
				var icon []byte
				err := db.QueryRowContext(ctx, "SELECT d.icon FROM developer_achievement_drafts d JOIN developer_projects p ON p.game=d.project WHERE d.project=$1 AND p.owner_id=$2 AND d.code=$3 AND d.icon IS NOT NULL", game, uid, code).Scan(&icon)
				if errors.Is(err, sql.ErrNoRows) {
					http.NotFound(w, r)
					return
				}
				if err != nil {
					unavail()
					return
				}
				w.Header().Set("Content-Type", "image/png")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Write(icon)
				return
			}
			var drafts []byte
			err := db.QueryRowContext(ctx, `SELECT coalesce(sdk_manifest->'achievements','[]'),
 coalesce((SELECT jsonb_agg(jsonb_build_object('code',d.code,'name_en',d.name_en,'name_uk',d.name_uk,
 'description_en',d.description_en,'description_uk',d.description_uk,'secret',d.secret,'goal',d.goal,
 'has_icon',d.icon IS NOT NULL,'revision',d.revision) ORDER BY d.code)
 FROM developer_achievement_drafts d WHERE d.project=p.game),'[]')
 FROM developer_projects p WHERE p.game=$1 AND p.owner_id=$2`, game, uid).Scan(&raw, &drafts)
			if errors.Is(err, sql.ErrNoRows) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				unavail()
				return
			}
			defs, err := declarationsForDrafts(raw)
			if err != nil {
				unavail()
				return
			}
			writeAwardDraftJSON(w, map[string]any{"declarations": defs, "drafts": json.RawMessage(drafts)})
			return
		}
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected json", http.StatusUnsupportedMediaType)
			return
		}
		var d awardDraftEdit
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 192<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || !d.validate() {
			http.Error(w, "invalid draft", http.StatusBadRequest)
			return
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			unavail()
			return
		}
		defer tx.Rollback()
		// Serialize with CLI manifest updates and simultaneous draft edits.
		err = tx.QueryRowContext(ctx, known+" FOR UPDATE", game, uid).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			unavail()
			return
		}
		defs, err := declarationsForDrafts(raw)
		if err != nil {
			unavail()
			return
		}
		knownGoal := false
		for _, def := range defs {
			if def.Code == d.Code && def.Goal == d.Goal {
				knownGoal = true
				break
			}
		}
		if !knownGoal {
			http.Error(w, "changed declarations", http.StatusConflict)
			return
		}
		var rev int64
		err = tx.QueryRowContext(ctx, "SELECT revision FROM developer_achievement_drafts WHERE project=$1 AND code=$2", game, d.Code).Scan(&rev)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			unavail()
			return
		}
		if rev != d.Revision {
			http.Error(w, "stale draft", http.StatusConflict)
			return
		}
		if rev == 0 {
			var n int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM developer_achievement_drafts WHERE project=$1", game).Scan(&n); err != nil {
				unavail()
				return
			}
			if n >= awardDraftLimit {
				http.Error(w, "draft limit reached", http.StatusUnprocessableEntity)
				return
			}
		}
		var icon []byte
		if d.Icon != nil {
			icon, err = normalizeAwardIcon(d.Icon)
			if err != nil {
				http.Error(w, "invalid icon", http.StatusUnprocessableEntity)
				return
			}
		}
		var hasIcon bool
		err = tx.QueryRowContext(ctx, `INSERT INTO developer_achievement_drafts(project,code,name_en,name_uk,description_en,description_uk,secret,goal,icon,revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1)
 ON CONFLICT(project,code) DO UPDATE SET name_en=excluded.name_en,name_uk=excluded.name_uk,
 description_en=excluded.description_en,description_uk=excluded.description_uk,secret=excluded.secret,goal=excluded.goal,
 icon=CASE WHEN $10 THEN NULL ELSE coalesce(excluded.icon,developer_achievement_drafts.icon) END,
 revision=developer_achievement_drafts.revision+1
 RETURNING revision,icon IS NOT NULL`, game, d.Code, d.NameEN, d.NameUK, d.DescriptionEN, d.DescriptionUK, d.Secret, d.Goal, icon, d.RemoveIcon).Scan(&rev, &hasIcon)
		if err != nil || tx.Commit() != nil {
			unavail()
			return
		}
		writeAwardDraftJSON(w, awardDraft{Code: d.Code, NameEN: d.NameEN, NameUK: d.NameUK, DescriptionEN: d.DescriptionEN,
			DescriptionUK: d.DescriptionUK, Secret: d.Secret, Goal: d.Goal, HasIcon: hasIcon, Revision: rev})
	}
}
