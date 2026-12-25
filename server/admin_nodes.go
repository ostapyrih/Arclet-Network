package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math/bits"
	"net"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func nodeAction(action string) bool {
	switch action {
	case "servers", "addServer", "renameServer", "drainServer", "serverCode", "removeServer":
		return true
	}
	return false
}

// validNodeHost accepts what a console can send UDP to. The website's own names
// lead to an HTTP proxy, which does not carry matches.
func validNodeHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4() != nil && ip.IsGlobalUnicast()
	}
	if !privateMatchHost(host) || host == website.api || website.pages["https://"+host] {
		return false
	}
	return !strings.HasSuffix(host, ".cfargotunnel.com")
}

// changeNode applies an administrator's change of the servers. The hub follows
// after the commit, see serversAfter.
func changeNode(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Action == "servers" {
		return nil
	}
	name, host := strings.TrimSpace(in.Text), strings.ToLower(strings.TrimSpace(in.Detail))
	detail := ""
	id := in.Job
	if in.Action == "addServer" || in.Action == "renameServer" {
		if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 40 || strings.ContainsRune(name, 0) {
			return errConflict
		}
	}
	var before string
	if in.Action != "addServer" {
		if err := tx.QueryRowContext(ctx, "SELECT name FROM match_nodes WHERE id=$1 FOR UPDATE", id).Scan(&before); err != nil {
			if err == sql.ErrNoRows {
				return errConflict
			}
			return err
		}
	}
	var err error
	switch in.Action {
	case "addServer":
		if !validNodeHost(host) {
			return errConflict
		}
		if err = tx.QueryRowContext(ctx, "INSERT INTO match_nodes(name,host) VALUES($1,$2) RETURNING id", name, host).Scan(&id); err != nil {
			return err
		}
		before, detail = name, host
		out.Value, err = newJoinCode(ctx, tx, id)
	case "serverCode": // the previous key works until the new code is used
		if id == 0 {
			return errConflict
		}
		out.Value, err = newJoinCode(ctx, tx, id)
	case "renameServer":
		detail = name
		_, err = tx.ExecContext(ctx, "UPDATE match_nodes SET name=$2 WHERE id=$1", id, name)
	case "drainServer":
		if in.Operation != "drain" && in.Operation != "resume" {
			return errConflict
		}
		detail = in.Operation
		_, err = tx.ExecContext(ctx, "UPDATE match_nodes SET draining=$2 WHERE id=$1", id, in.Operation == "drain")
	case "removeServer":
		if id == 0 {
			return errConflict
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM match_nodes WHERE id=$1", id)
	default:
		return errDenied
	}
	if err != nil {
		return err
	}
	out.changedNode = &id
	_, err = tx.ExecContext(ctx, `INSERT INTO staff_log(actor,action,target,detail) SELECT nick,$2,$3,$4 FROM accounts WHERE id=$1`, uid, in.Action, before, detail)
	return err
}

type nodeGame struct {
	Game    string `json:"game"`
	Rooms   int    `json:"rooms"`
	Players int    `json:"players"`
}
type nodeView struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Host      string     `json:"host"`
	Draining  bool       `json:"draining"`
	State     string     `json:"state"` // waiting, offline, outdated, unreachable or online
	JoinUntil *time.Time `json:"join_until,omitempty"`
	SeenAt    *time.Time `json:"seen_at,omitempty"`
	Version   string     `json:"version,omitempty"`
	Limit     int        `json:"limit"`
	Rooms     int        `json:"rooms"`
	Players   int        `json:"players"`
	Load      nodeLoad   `json:"load"`
	Games     []nodeGame `json:"games"`
}

// serversAfter lets the hub follow a committed change and describes all servers.
func (h *hub) serversAfter(ctx context.Context, mainHost string, out *result) error {
	if out.changedNode != nil {
		if _, err := h.refreshNode(ctx, *out.changedNode); err != nil {
			return err
		}
	}
	rows, err := h.db.QueryContext(ctx, "SELECT id,name,host,draining,joined_at IS NOT NULL,join_until FROM match_nodes ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	views := []nodeView{}
	for rows.Next() {
		v := nodeView{Limit: maxRooms, Games: []nodeGame{}, State: "offline"}
		var joined bool
		if err = rows.Scan(&v.ID, &v.Name, &v.Host, &v.Draining, &joined, &v.JoinUntil); err != nil {
			return err
		}
		if !joined {
			v.State = "waiting"
		}
		if v.ID == 0 {
			v.Host = mainHost
		}
		h.mu.RLock()
		n := h.nodes[v.ID]
		h.mu.RUnlock()
		if n != nil && joined {
			h.describeNode(n, &v)
		}
		views = append(views, v)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	out.Admin, err = json.Marshal(views)
	return err
}

func (h *hub) describeNode(n *matchNode, v *nodeView) {
	n.mu.Lock()
	v.Version, v.Load = n.version, n.load
	if !n.loadAt.IsZero() {
		at := n.loadAt.UTC()
		v.SeenAt = &at
	}
	switch {
	case n.protocol != 0 && n.protocol != nodeProtocol:
		v.State = "outdated"
	case !n.ready:
	case n.id != 0 && !n.reachable:
		v.State = "unreachable"
	default:
		v.State = "online"
	}
	n.mu.Unlock()
	h.mu.RLock()
	rooms := make([]*match, 0, len(n.rooms))
	for _, r := range n.rooms {
		rooms = append(rooms, r)
	}
	h.mu.RUnlock()
	games := map[string]*nodeGame{}
	for _, r := range rooms {
		r.mu.Lock()
		players, closed := bits.OnesCount32(r.mask()), r.closed
		r.mu.Unlock()
		if closed {
			continue
		}
		g := games[r.room.Game]
		if g == nil {
			g = &nodeGame{Game: r.room.Game}
			games[r.room.Game] = g
		}
		g.Rooms++
		g.Players += players
		v.Rooms++
		v.Players += players
	}
	for _, g := range games {
		v.Games = append(v.Games, *g)
	}
	sort.Slice(v.Games, func(i, j int) bool {
		a, b := v.Games[i], v.Games[j]
		return a.Players > b.Players || a.Players == b.Players && a.Game < b.Game
	})
}
