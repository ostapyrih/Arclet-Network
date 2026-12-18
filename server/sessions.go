package main

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strings"
)

type sessionPolicy struct {
	Max    int  `json:"max_players"`
	Create bool `json:"player_create"`
	Relay  bool
	WASM   bool
	Save   bool
}
type sessionConfig struct {
	owner     int64
	tag, mode string
	capacity  int
	late      bool
}

func (r *match) joinable(used int) bool {
	return r.config != nil && used > 0 && (!r.sealed || r.config.late) && used < r.config.capacity
}

var errSessionCheckpointRetired = errors.New("Session checkpoints retired; use Cloud Database")

var sessionName = regexp.MustCompile("^[A-Za-z0-9_-]{0,24}$")

func (p sessionPolicy) valid(g catalogGame) bool {
	return p.Max >= 1 && p.Max <= 32 && (p.Relay || p.WASM) && p.WASM == (g.Server == 1) && (!p.Save || p.WASM)
}

type policyWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

func installPolicy(db policyWriter, g catalogGame, v int) error {
	p := g.Sessions
	_, err := db.Exec(`INSERT INTO session_policy VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, g.ID, v, p.Max, p.Create, p.Relay, p.WASM, p.Save)
	return err
}

func authorizeSession(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Device == "" || in.Version == nil || !gameID.MatchString(in.Game) || !sessionName.MatchString(in.Text) || !sessionName.MatchString(in.Detail) {
		return errConflict
	}
	// Only permissions and supported modes come from the signed policy.
	// An ordinary room's seats are chosen per request, up to the hub limit.
	var p struct{ Create, Relay, WASM bool }
	err := tx.QueryRowContext(ctx, `SELECT player_create OR EXISTS(SELECT FROM developer_projects WHERE owner_id=$3 AND game=$1),relay,wasm FROM session_policy WHERE game=$1 AND version=$2`, in.Game, *in.Version, uid).Scan(&p.Create, &p.Relay, &p.WASM)
	if err != nil {
		return errConflict
	}
	if in.Action == "sessionCreate" {
		if !p.Create || in.Limit < 1 || in.Limit > maxPlayers ||
			!(in.Operation == "relay" && p.Relay || in.Operation == "wasm" && p.WASM) {
			return errConflict
		}
		if in.Detail != "" {
			// A game expecting to restore state must not receive a fresh room
			// without notice. Older builds can still create an unnamed room.
			return errSessionCheckpointRetired
		}
	}
	out.player = uid
	out.session = digest(in.Token)
	out.CanCreate = p.Create
	return nil
}

// The hub owns live sessions; durable game state is managed separately.
// Creation and seat reservation share the same lock, including the writer check.
func (h *hub) sessionRequest(ctx context.Context, in request, out *result) error {
	h.creation.Lock()
	defer h.creation.Unlock()
	code := strings.ToLower(in.Code)
	uid := out.player
	h.mu.RLock()
	var rooms []*match
	for _, r := range h.rooms {
		if r.config != nil && r.room.Game == in.Game {
			rooms = append(rooms, r)
		}
	}
	h.mu.RUnlock()
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].room.Code < rooms[j].room.Code })
	create := in.Action == "sessionCreate"
	if create {
		code = secret(6)
		out.config = &sessionConfig{owner: uid, tag: in.Text, mode: in.Operation, capacity: in.Limit, late: in.Late}
		out.Lobby = &lobbyView{Code: code, Game: in.Game, Version: *in.Version, Host: true, Public: in.Public}
	} else {
		var skipped int64
		for _, r := range rooms {
			if r.room.Version != *in.Version {
				continue
			}
			if in.Action != "sessionFind" && r.room.Code != code {
				continue
			}
			r.mu.Lock()
			if r.closed || r.privateMatch != out.privateMatch {
				r.mu.Unlock()
				continue
			}
			c := r.config
			member := -1
			used := 0
			var ids []int64
			for i, s := range r.players {
				if s != nil {
					used++
					ids = append(ids, s.player)
					if s.player == uid && (!s.privateMatch || equal(s.hash, out.session)) {
						member = i
					}
				}
			}
			joinable := r.joinable(used)
			if in.Action == "sessionFind" {
				r.mu.Unlock()
				if !r.room.Public || !joinable || in.Text != "" && c.tag != in.Text || in.Operation != "" && c.mode != in.Operation {
					continue
				}
				if skipped < in.Cursor {
					skipped++
					continue
				}
				if len(out.Items) == 4 {
					out.Next = in.Cursor + 4
					break
				}
				out.Items = append(out.Items, socialItem{Text: r.room.Code, Status: c.tag, State: c.mode, Online: used, ID: int64(c.capacity)})
				continue
			}
			if r.instance != nil {
				// A managed instance only accepts its own admission API.
				// Members can leave via the ordinary Session channel.
				if in.Action == "sessionFind" {
					r.mu.Unlock()
					continue
				}
				if member < 0 || in.Action != "sessionLeave" {
					r.mu.Unlock()
					return errDenied
				}
			}
			if r.queued && (member < 0 || in.Action == "sessionInvite" || in.Action == "sessionStart") {
				r.mu.Unlock()
				return errDenied
			}
			if member < 0 && (in.Action != "sessionJoin" || !joinable) {
				r.mu.Unlock()
				return errConflict
			}
			switch in.Action {
			case "sessionInvite":
				r.mu.Unlock()
				if !joinable {
					return errConflict
				}
				tx, err := h.db.BeginTx(ctx, nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				in.Action = "invite"
				in.Text = in.Game
				in.Code = code
				in.verifiedInvite = true
				if err = social(ctx, tx, uid, in, out); err != nil {
					return err
				}
				return tx.Commit()
			case "sessionStart", "sessionLeave":
				defer r.mu.Unlock()
				if in.Action == "sessionLeave" {
					return h.drop(r, member)
				}
				if c.owner != uid {
					return errDenied
				}
				r.sealed = true
				return nil
			case "sessionJoin", "sessionResume":
				room := r.room
				room.Started = r.sealed
				room.Host = c.owner == uid
				out.Lobby = &room
				out.config = c
				r.mu.Unlock()
				if member < 0 {
					for _, other := range ids {
						var blocked bool
						if err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM blocks WHERE actor=$1 AND target=$2 OR actor=$2 AND target=$1)", uid, other).Scan(&blocked); err != nil || blocked {
							return errDenied
						}
					}
				}
			default:
				r.mu.Unlock()
				return errConflict
			}
			break
		}
		if in.Action == "sessionFind" {
			return nil
		}
		if out.Lobby == nil {
			return errConflict
		}
	}
	out.Capacity = out.config.capacity
	out.Ticket = secret(32)
	out.Code = code
	return h.reserveLocked(out, out.config.mode, create)
}
