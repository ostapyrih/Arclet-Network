package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/lib/pq"
)

// developerProjects lets Arclet CLI and Studio list, create and read projects of the
// signed-in account, with the same rules as the Developer Console. Approval, publication
// and test groups stay on the website: a CLI token cannot reach them here.
func developerProjects(db *sql.DB) http.Handler {
	var creates limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := sdkAccount(w, r, db)
		if !ok {
			return
		}
		in, status := request{Action: "list"}, http.StatusOK
		if game := r.PathValue("game"); game != "" {
			if !projectID.MatchString(game) {
				http.NotFound(w, r)
				return
			}
			in.Action, in.Game = "get", game
		}
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		defer tx.Rollback()
		if r.Method == http.MethodPost {
			var body struct {
				Game        string            `json:"game"`
				Name        map[string]string `json:"name"`
				Description map[string]string `json:"description"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
			dec.DisallowUnknownFields()
			listing := sdkListing{Assets: map[string]string{}}
			if r.Header.Get("Content-Type") != "application/json" || dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
				http.Error(w, "invalid project", http.StatusBadRequest)
				return
			}
			listing.Name, listing.Description = body.Name, body.Description
			if !projectID.MatchString(body.Game) || !listing.valid() {
				http.Error(w, "A project needs a valid Game ID and a name in English or Ukrainian.", http.StatusUnprocessableEntity)
				return
			}
			in.Action, in.Game = "get", body.Game
			var owner int64
			err = tx.QueryRowContext(r.Context(), "SELECT owner_id FROM developer_projects WHERE game=$1", body.Game).Scan(&owner)
			if err == sql.ErrNoRows {
				if !creates.allow(strconv.FormatInt(uid, 10), 120) {
					http.Error(w, "too many requests", http.StatusTooManyRequests)
					return
				}
				status = http.StatusCreated
				err = developerProject(r.Context(), tx, uid, request{Action: "create", Game: body.Game,
					Text: body.Name["uk"], Detail: body.Description["uk"],
					TitleEN: body.Name["en"], DescriptionEN: body.Description["en"]}, &result{})
			} else if err == nil && owner != uid {
				err = errConflict
			}
			var taken *pq.Error
			if errors.Is(err, errConflict) || errors.As(err, &taken) && taken.Code == "23505" {
				http.Error(w, "This Game ID is already taken. Choose another id in game.json.", http.StatusConflict)
				return
			}
		}
		var out result
		var nick string
		if err == nil {
			err = developerProject(r.Context(), tx, uid, in, &out)
		}
		if err == nil {
			err = tx.QueryRowContext(r.Context(), "SELECT nick FROM accounts WHERE id=$1", uid).Scan(&nick)
		}
		reply := map[string]any{}
		if err == nil && in.Action == "list" {
			var consoles json.RawMessage
			err = tx.QueryRowContext(r.Context(), `SELECT coalesce(json_agg(json_build_object('number',number,'name',`+consoleLabel+`,
 'online',coalesce(seen>now()-interval '45 seconds',false),'allowed',developer_allowed) ORDER BY number),'[]')
 FROM consoles WHERE owner_id=$1 AND developer_mode`, uid).Scan(&consoles)
			reply["consoles"] = consoles
		}
		if err == nil && status == http.StatusCreated {
			err = tx.Commit()
		}
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		key := "project"
		if in.Action == "list" {
			key = "projects"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		reply["nick"], reply[key] = nick, out.Developer
		json.NewEncoder(w).Encode(reply)
	})
}
