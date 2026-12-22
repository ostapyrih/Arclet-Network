package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"
)

const developmentMultiplayerPath = "/api/v1/services/private-multiplayer"

// Control operations only. No ordinary Sessions creation/search/invites,
// raw player selectors, checkpoint access or arbitrary WASM RPCs.
func validPrivateMultiplayerAction(in request) bool {
	switch in.Action {
	case "queueJoin", "renew":
		return in.Code == "" && in.Text == "" && in.Detail == ""
	case "queuePoll", "queueCancel":
		return keyRE.MatchString(in.Code) && in.Text == "" && in.Detail == ""
	case "instancePrepare", "instanceJoin", "instanceTransfer":
		if !validInstanceTemplate(in.Text) || !validInstanceKey(in.Detail) {
			return false
		}
		if in.Action == "instanceTransfer" {
			return len(in.Code) == 12 && sessionName.MatchString(in.Code)
		}
		return in.Code == ""
	case "sessionLeave":
		return len(in.Code) == 12 && sessionName.MatchString(in.Code) && in.Text == "" && in.Detail == ""
	}
	return false
}

// A Development-only admission input. The consumer must issue a scoped UDP
// ticket whose lifetime does not exceed this grant and revalidate live seats
// independently of HTTP polling. It must not mint a normal identity session.
type privateMultiplayerAdmission struct {
	actor       int64
	deviceAlias string
	scope       devBuildScope
	until       time.Time
}

type privateMultiplayerDispatch func(context.Context, privateMultiplayerAdmission, request) (result, error)

// Mounted only by the opt-in dedicated Development bridge. Never attach it
// to the public identity mux or to a Cloud Data credential issuer.
func developmentMultiplayerAdmissionHandler(c devCredentialConfig, dispatch privateMultiplayerDispatch) (http.Handler, error) {
	bridge, ok := c.Authority.(devBridgeAuthority)
	if !ok || !bridge.allowPrivateWASM || bridge.db != c.DB || c.scope == nil ||
		!developmentTrustReady(c) || c.Audience == arcletProductionOrigin || dispatch == nil {
		return nil, errDenied
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	dst := parseDevOrigin(c.Audience)
	var budget limiter
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !devHTTP(w, r, dst) || r.URL.Path != developmentMultiplayerPath {
			devDeny(w, nil)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "+devCredentialPrefix)
		var in request
		if !ok || !keyRE.MatchString(token) || !devRead(w, r, &in, 2048) || in.Token != "" ||
			!validPrivateMultiplayerAction(in) {
			devDeny(w, nil)
			return
		}
		if !budget.allow(token, 120) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		g, actor, err := c.scopedPrincipal(ctx, token, in)
		if err != nil || g.LaunchID < 1 || g.BridgeRef == "" || g.ProofAlg != devProofP256 {
			devDeny(w, err)
			return
		}
		tx, err := c.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			devDeny(w, err)
			return
		}
		defer tx.Rollback()
		until, err := c.checkScopedCredential(ctx, tx, token, actor, in)
		if err != nil {
			devDeny(w, err)
			return
		}
		var registered bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT FROM development_modules d
 JOIN developer_builds b ON b.project=d.game AND b.version=d.version AND b.sha512=d.sha512
 JOIN development_bridge_projects p ON p.game=d.game AND p.enabled
 JOIN session_policy s ON s.game=d.game AND s.version=d.version AND s.wasm
 JOIN match_modules m ON m.game=d.game AND m.version=d.version
 WHERE d.game=$1 AND d.version=$2 AND d.sha512=$3 AND NOT b.original_release)`,
			g.Game, *g.Version, g.Hash).Scan(&registered)
		if err != nil || !registered {
			devDeny(w, err)
			return
		}
		if err = tx.Commit(); err != nil {
			devDeny(w, err)
			return
		}
		// Copy only fields consumed by the permitted actions. No caller-supplied
		// profile, operation mode, flags or device credential reaches the hub.
		safe := request{Game: g.Game, Version: g.Version, Action: in.Action, Code: in.Code, Text: in.Text, Detail: in.Detail}
		out, err := dispatch(ctx, privateMultiplayerAdmission{actor: actor, deviceAlias: g.Device, scope: g.devBuildScope, until: until}, safe)
		if err != nil {
			devDeny(w, err)
			return
		}
		devSend(w, out)
	}), nil
}
