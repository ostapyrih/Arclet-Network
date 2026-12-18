package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const consoleFileBytes = clouddata.MaxGameFileBytes
const consoleFileRequestBytes = (consoleFileBytes+2)/3*4 + 2048

type consoleFileRequest struct {
	Environment string          `json:"environment"`
	Collection  string          `json:"collection"`
	Action      string          `json:"action"`
	Key         string          `json:"key,omitempty"`
	Revision    string          `json:"revision,omitempty"`
	Schema      int             `json:"schema,omitempty"`
	Bytes       []byte          `json:"bytes,omitempty"`
	Document    json.RawMessage `json:"document,omitempty"`
}

// The existing owner URL keeps ingress unchanged. A browser-only header
// selects the separately limited files protocol; it never grants authority.
func (cfg gameCloudConfig) ownerObjectsHTTP(w http.ResponseWriter, r *http.Request, slots chan struct{}) {
	kind := clouddata.Files
	maxBody := int64(consoleFileRequestBytes)
	fileHeader, docHeader := len(r.Header.Values("Arclet-Console-Files")), len(r.Header.Values("Arclet-Console-Documents"))
	validHeader := fileHeader == 1 && docHeader == 0 && gameCloudHeader(r, "Arclet-Console-Files") == "1"
	if fileHeader == 0 && docHeader == 1 && gameCloudHeader(r, "Arclet-Console-Documents") == "1" {
		kind, maxBody, validHeader = clouddata.Database, int64(clouddata.MaxGameDocumentBytes+2048), true
	}

	game := r.PathValue("game")
	if !cfg.transport(r) || !projectID.MatchString(game) || kind == clouddata.Files && cfg.filesInspect == nil ||
		!gameCloudPayload(r, maxBody) || !validHeader ||
		len(r.Header.Values("Authorization")) != 0 || gameCloudHeader(r, "Origin") != "https://"+cfg.host || !sameOriginAccountJSON(r) {
		gameCloudError(w, 403, "denied")
		return
	}
	cookie, e := r.Cookie(cookieName)
	if e != nil || !keyRE.MatchString(cookie.Value) {
		gameCloudError(w, 401, "sign_in")
		return
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		gameCloudError(w, 429, "busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	controller := http.NewResponseController(w)
	deadline, _ := ctx.Deadline()
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	session := digest(cookie.Value)
	const identity = `SELECT p.owner_id, s.expires FROM public.developer_projects p
 JOIN public.sessions s ON s.account_id=p.owner_id WHERE p.game=$1 AND s.digest=$2
 AND s.device IS NULL AND s.slot IS NULL AND s.expires>statement_timestamp()`
	var owner int64
	var expiry time.Time
	if e = cfg.db.QueryRowContext(ctx, identity, game, session).Scan(&owner, &expiry); e != nil {
		cloudLaunchFailure(w, e)
		return
	}
	var in consoleFileRequest
	if !gameCloudDecodeLimit(w, r, &in, maxBody) || !cloudCollectionName.MatchString(in.Collection) ||
		!(in.Environment == "development" || in.Environment == "testers" || in.Environment == "production") {
		gameCloudError(w, 400, "invalid")
		return
	}
	rev, re := strconv.ParseInt(in.Revision, 10, 64)
	validKey := cloudCollectionName.MatchString(in.Key)
	payloadOK := kind == clouddata.Files && len(in.Document) == 0 && len(in.Bytes) > 0 && len(in.Bytes) <= consoleFileBytes ||
		kind == clouddata.Database && len(in.Bytes) == 0 && len(in.Document) > 0 && len(in.Document) <= clouddata.MaxGameDocumentBytes
	empty := len(in.Bytes) == 0 && len(in.Document) == 0
	valid := false
	switch in.Action {
	case "list":
		valid = empty && in.Revision == "" && in.Schema == 0 && (in.Key == "" || kind == clouddata.Database && validKey)
	case "download":
		valid = empty && in.Revision == "" && in.Schema == 0 && validKey
	case "upload", "delete":
		valid = validKey && in.Schema == 1 && re == nil && rev >= 0 && strconv.FormatInt(rev, 10) == in.Revision &&
			(in.Action == "upload" && payloadOK || in.Action == "delete" && empty && rev > 0)
	}
	if !valid {
		gameCloudError(w, 400, "invalid")
		return
	}
	scope := clouddata.Scope{Environment: in.Environment, Game: game, AccountID: owner, Expires: expiry}
	check := func(ctx context.Context, tx *sql.Tx, expected clouddata.Scope) error {
		var o int64
		var exp time.Time
		var row *sql.Row
		// Reads use a read-only repeatable snapshot. Mutations also check the
		// session before commit; a separate lock is taken in the write transaction.
		if tx == nil {
			row = cfg.db.QueryRowContext(ctx, identity, game, session)
		} else {
			q := identity
			if in.Action == "upload" || in.Action == "delete" {
				q += " FOR SHARE OF p,s"
			}
			row = tx.QueryRowContext(ctx, q, game, session)
		}
		if row.Scan(&o, &exp) != nil || o != expected.AccountID || !exp.After(time.Now()) {
			return clouddata.ErrDenied
		}
		return nil
	}
	store, e := clouddata.NewConsoleData(cfg.db, in.Environment, kind, scope, cfg.filesInspect, make(chan struct{}, 1), check)
	if e != nil {
		consoleFilesError(w, e)
		return
	}
	k := clouddata.Key{Kind: kind, Collection: in.Collection, Name: in.Key, Owner: owner}
	cond := clouddata.Condition{Schema: in.Schema, Revision: rev}
	switch in.Action {
	case "list":
		if kind == clouddata.Database {
			rows, e := store.ConsoleListDocuments(ctx, k)
			if e != nil {
				consoleFilesError(w, e)
				return
			}
			gameCloudJSON(w, 200, map[string]any{"files": rows})
			return
		}
		rows, e := store.ConsoleListFiles(ctx, k)
		if e != nil {
			consoleFilesError(w, e)
			return
		}
		gameCloudJSON(w, 200, map[string]any{"files": rows})
	case "download":
		if kind == clouddata.Database {
			m, b, e := store.Get(ctx, k)
			if e != nil {
				consoleFilesError(w, e)
				return
			}
			gameCloudJSON(w, 200, map[string]string{"documentText": string(b), "revision": strconv.FormatInt(m.Revision, 10)})
			return
		}
		var b bytes.Buffer
		m, e := store.Download(ctx, k, &b)
		if e != nil {
			consoleFilesError(w, e)
			return
		}
		gameCloudJSON(w, 200, map[string]any{"bytes": b.Bytes(), "revision": strconv.FormatInt(m.Revision, 10)})
	case "upload":
		var revision int64
		var e error
		if kind == clouddata.Database {
			revision, e = store.Put(ctx, k, cond, in.Document)
		} else {
			revision, e = store.Upload(ctx, k, cond, len(in.Bytes), sha256.Sum256(in.Bytes), bytes.NewReader(in.Bytes))
		}
		if e != nil {
			consoleFilesError(w, e)
			return
		}
		gameCloudJSON(w, 200, map[string]string{"revision": strconv.FormatInt(revision, 10)})
	case "delete":
		if e := store.Delete(ctx, k, cond); e != nil {
			consoleFilesError(w, e)
			return
		}
		gameCloudJSON(w, 200, map[string]bool{"deleted": true})
	}
}
func consoleFilesError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, clouddata.ErrDenied):
		gameCloudError(w, 403, "denied")
	case errors.Is(e, clouddata.ErrMissing):
		gameCloudError(w, 404, "missing")
	case errors.Is(e, clouddata.ErrConflict):
		gameCloudError(w, 409, "conflict")
	case errors.Is(e, clouddata.ErrQuota):
		gameCloudError(w, 429, "quota")
	case errors.Is(e, clouddata.ErrQuarantine):
		gameCloudError(w, 422, "content")
	case errors.Is(e, clouddata.ErrInvalid):
		gameCloudError(w, 400, "invalid")
	default:
		cloudLaunchFailure(w, e)
	}
}
