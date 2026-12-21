package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	errInstanceDenied      = errors.New("instance denied")
	errInstanceQuota       = errors.New("instance quota")
	errInstanceUnavailable = errors.New("instance unavailable")
	errInstanceSleep       = errors.New("instance idle")
	errInstanceStopped     = errors.New("instance stopped")
)

const nodeInstanceLimit = 12
const projectInstanceLimit = 4
const runtimeLock int64 = 0x4152434c45545249

type instanceSpec struct {
	BuildSHA512  string `json:"buildSHA512,omitempty"`
	Environment  string `json:"-"`
	Game         string `json:"-"`
	Template     string `json:"template"`
	Version      int    `json:"version"`
	Seats        int    `json:"seats"`
	Limit        int    `json:"limit"`
	AllowPlayers bool   `json:"allowPlayers"`
	Autostart    bool   `json:"autostart"`
	AlwaysOn     bool   `json:"alwaysOn"`
	IdleSeconds  int    `json:"idleSeconds"`
}
type instanceRecord struct {
	BuildSHA512 string    `json:"build_sha512,omitempty"`
	ID          int64     `json:"id"`
	Key         string    `json:"key"`
	Template    string    `json:"template"`
	Version     int       `json:"version"`
	Desired     string    `json:"desired"`
	State       string    `json:"state"`
	Generation  int64     `json:"generation"`
	Players     int       `json:"players"`
	Seats       int       `json:"seats"`
	CPUMillis   int64     `json:"cpuMillis"`
	Event       string    `json:"event,omitempty"`
	At          time.Time `json:"at"`
	Manageable  *bool     `json:"manageable,omitempty"`
}
type liveInstance struct {
	id, generation int64
	persistent     bool
	idleAfter      time.Duration
	lastOccupied   time.Time
	stop           chan struct{}
	done           chan struct{}
}
type playerInstance struct {
	ID    int64  `json:"id"`
	State string `json:"state"`
}

func instanceAction(a string) bool {
	return a == "instancePrepare" || a == "instanceJoin" || a == "instanceTransfer"
}
func validInstanceKey(s string) bool {
	return len(s) > 0 && len(s) <= 64 && utf8.ValidString(s) && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}
func validInstanceTemplate(s string) bool { return s != "" && sessionName.MatchString(s) }

func instanceAuthorization(ctx context.Context, tx *sql.Tx, uid int64, in request, out *result) error {
	if in.Version == nil || *in.Version < 0 || *in.Version > 0xffffff || !gameID.MatchString(in.Game) || in.Device == "" ||
		!validInstanceTemplate(in.Text) || !validInstanceKey(in.Detail) ||
		(in.Action == "instanceTransfer" && (len(in.Code) != 12 || !sessionName.MatchString(in.Code))) {
		return errConflict
	}
	if e := tx.QueryRowContext(ctx, `SELECT owner_id=$2 FROM developer_projects WHERE game=$1`, in.Game, uid).Scan(&out.instanceOwner); e != nil {
		if e == sql.ErrNoRows {
			return errInstanceDenied
		}
		return e
	}
	out.player = uid
	out.session = digest(in.Token)
	return nil
}

// Runtime is explicitly a one-worker service in this release. The dedicated
// connection owns the deployment lock; the keeper fences admissions and stops
// all Runtime VMs if that connection is lost. Sessions are not affected.
func (h *hub) startRuntimeManager(ctx context.Context) bool {
	c, e := h.db.Conn(ctx)
	if e != nil {
		return false
	}
	var acquired bool
	if e = c.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", runtimeLock).Scan(&acquired); e != nil || !acquired {
		c.Close()
		return false
	}
	h.runtimeHealthy.Store(true)
	h.active.Add(1)
	go h.manageRuntime(c)
	return true
}

func (h *hub) manageRuntime(c *sql.Conn) {
	defer h.active.Done()
	defer c.Close()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	defer func() {
		h.runtimeHealthy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = c.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", runtimeLock)
	}()
	for {
		select {
		case <-h.stop:
			h.waitRuntimeRooms()
			return
		case <-ticker.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		e := c.PingContext(ctx)
		if e == nil {
			h.reconcileRuntime(ctx)
		}
		cancel()
		if e != nil {
			h.creation.Lock()
			h.runtimeHealthy.Store(false)
			h.creation.Unlock()
			h.waitRuntimeRooms()
			log.Print("Runtime worker lost its database ownership; restart to re-enable Runtime")
			return
		}
	}
}

func (h *hub) waitRuntimeRooms() {
	h.mu.RLock()
	var snapshot []*liveInstance
	for _, r := range h.rooms {
		if r.instance != nil {
			snapshot = append(snapshot, r.instance)
		}
	}
	h.mu.RUnlock()
	for _, i := range snapshot {
		select {
		case i.stop <- struct{}{}:
		default:
		}
	}
	for _, i := range snapshot {
		<-i.done
	}
}

func (h *hub) reconcileRuntime(ctx context.Context) {
	rows, e := h.db.QueryContext(ctx, `SELECT id,scoped FROM (SELECT id,event_at,false AS scoped FROM runtime_instances WHERE desired='running' AND retry_at<=now() UNION ALL SELECT id,event_at,true FROM scoped_runtime_instances WHERE desired='running' AND retry_at<=now()) i ORDER BY event_at LIMIT 256`)
	if e != nil {
		return
	}
	type pending struct {
		id     int64
		scoped bool
	}
	var ids []pending
	for rows.Next() {
		var id pending
		if rows.Scan(&id.id, &id.scoped) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if !h.creation.TryLock() {
			return
		}
		if h.instanceRoom(id.id) == nil {
			_, _ = h.ensureRuntimeInstance(ctx, id.id, id.scoped)
		}
		h.creation.Unlock()
	}
}

func (h *hub) instanceRoom(id int64) *match {
	h.mu.RLock()
	for _, r := range h.rooms {
		if r.instance != nil && r.instance.id == id {
			h.mu.RUnlock()
			return r
		}
	}
	h.mu.RUnlock()
	return nil
}

// The DB registry and the live sessions map are separate. No keys, payloads,
// or tokens go into logs. Only bounded lifecycle event codes are stored.
func recordInstance(ctx context.Context, tx interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id int64, event string, scope ...bool) error {
	scoped := len(scope) == 1 && scope[0]
	_, e := tx.ExecContext(ctx, runtimeSQL(scoped, `WITH changed AS (
 UPDATE runtime_instances SET last_event=$2,event_at=now() WHERE id=$1 RETURNING id)
 INSERT INTO runtime_instance_events(instance_id,event) SELECT id,$2 FROM changed`), id, event)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, runtimeSQL(scoped, `DELETE FROM runtime_instance_events WHERE instance_id=$1 AND id<(
 SELECT id FROM runtime_instance_events WHERE instance_id=$1 ORDER BY id DESC OFFSET 63 LIMIT 1)`), id)
	return e
}

func (h *hub) ensureInstance(ctx context.Context, id int64) (*match, error) {
	return h.ensureRuntimeInstance(ctx, id, false)
}
func (h *hub) ensureRuntimeInstance(ctx context.Context, id int64, scoped bool) (*match, error) {
	select {
	case <-h.stop:
		return nil, errInstanceUnavailable
	default:
	}
	if !h.runtimeHealthy.Load() {
		return nil, errInstanceUnavailable
	}
	if r := h.instanceRoom(id); r != nil {
		r.mu.Lock()
		closed := r.closed
		r.mu.Unlock()
		if closed {
			return nil, errInstanceUnavailable
		}
		return r, nil
	}
	var g, template, key, desired string
	var v, seats, idle int
	var persistent, retry bool
	var generation int64
	const fields = `SELECT i.game,i.template,i.instance_key,i.version,i.desired,i.generation,t.seats,t.idle_seconds,t.always_on,i.retry_at<=now()`
	q := fields + `,''::text,''::text FROM runtime_instances i JOIN runtime_templates t ON (t.game,t.name,t.version)=(i.game,i.template,i.version) WHERE i.id=$1`
	if scoped {
		q = fields + `,i.environment,i.build_sha512 FROM scoped_runtime_instances i
 JOIN scoped_runtime_templates t ON (t.game,t.environment,t.build_sha512,t.name,t.version)=(i.game,i.environment,i.build_sha512,i.template,i.version)
 WHERE i.id=$1`
	}
	var lane serviceBuildKey
	e := h.db.QueryRowContext(ctx, q, id).Scan(&g, &template, &key, &v, &desired, &generation, &seats, &idle, &persistent, &retry, &lane.Environment, &lane.SHA512)
	if e != nil {
		return nil, e
	}
	if desired != "running" || !retry {
		return nil, errInstanceUnavailable
	}
	h.mu.RLock()
	full := len(h.rooms) >= maxRooms
	perProject, perNode := 0, 0
	for _, r := range h.rooms {
		if r.instance != nil {
			perNode++
			if r.room.Game == g {
				perProject++
			}
		}
	}
	h.mu.RUnlock()
	if full || perProject >= projectInstanceLimit || perNode >= nodeInstanceLimit {
		return nil, errInstanceQuota
	}
	var code []byte
	if scoped {
		lane.Game, lane.Version = g, v
		var build serviceBuild
		build, e = loadServiceBuild(ctx, h.db, lane)
		code = build.WASM
		if e == nil && len(code) == 0 {
			e = errInstanceDenied
		}
	} else {
		e = h.db.QueryRowContext(ctx, `SELECT wasm FROM match_modules WHERE game=$1 AND version=$2`, g, v).Scan(&code)
	}
	if e != nil {
		return nil, e
	}
	vm, e := newVM(code)
	if e == nil {
		vm.persistent = true
		if scoped {
			vm.measure = func(cost time.Duration) { h.runtimeUsage.record(lane, 0, consumption{calls: 1, cpu: int64(cost)}) }
		} else {
			vm.measure = func(cost time.Duration) { h.usage.record(g, 0, consumption{calls: 1, cpu: int64(cost)}) }
		}
		// The key is passed only to an explicitly exported hook; it is not
		// a disk path, SQL fragment, deployment location, or part of save policy.
		if !vm.module.Memory().Write(vm.ptr, []byte(key)) {
			e = invalidModule
		}
		if e == nil {
			e = vm.hook("arc_instance", uint64(len(key)))
		}
		if e == nil {
			e = vm.hook("arc_init", uint64(seats))
		}
	}
	if e != nil {
		if vm != nil {
			vm.close()
		}
		// Bound retry rate even when a client polls this immediately.
		if _, writeErr := h.db.ExecContext(ctx, runtimeSQL(scoped, `UPDATE runtime_instances SET retry_at=now()+interval '30 seconds' WHERE id=$1`), id); writeErr == nil {
			_ = recordInstance(ctx, h.db, id, "start-failed", scoped)
		}
		if !scoped {
			reportFailure(g, v, "instance", e)
		}
		return nil, errInstanceUnavailable
	}
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		vm.close()
		return nil, e
	}
	defer tx.Rollback()
	if e = tx.QueryRowContext(ctx, runtimeSQL(scoped, `UPDATE runtime_instances SET generation=generation+1 WHERE id=$1 AND desired='running' AND generation=$2 RETURNING generation`), id, generation).Scan(&generation); e == nil {
		e = recordInstance(ctx, tx, id, "started", scoped)
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		vm.close()
		return nil, e
	}
	r := &match{serviceBuild: lane, config: &sessionConfig{tag: template, mode: "wasm", capacity: seats}, instance: &liveInstance{
		id: id, generation: generation, persistent: persistent, idleAfter: time.Duration(idle) * time.Second, lastOccupied: time.Now(),
		stop: make(chan struct{}, 1), done: make(chan struct{}),
	}, sealed: true, room: lobbyView{Code: secret(6), Game: g, Version: v, Started: true}, machine: vm, queue: make(chan packet, 96)}
	h.mu.Lock()
	h.sample(r, "start", 0, false)
	h.rooms[r.room.Code] = r
	h.mu.Unlock()
	h.active.Add(1)
	go h.run(r)
	return r, nil
}

func readInstanceSpec(ctx context.Context, db *sql.DB, game, template string) (instanceSpec, error) {
	var p instanceSpec
	p.Game, p.Template = game, template
	e := db.QueryRowContext(ctx, `SELECT version,seats,limit_instances,allow_players,autostart,always_on,idle_seconds
 FROM runtime_templates WHERE game=$1 AND name=$2`, game, template).Scan(&p.Version, &p.Seats, &p.Limit, &p.AllowPlayers, &p.Autostart, &p.AlwaysOn, &p.IdleSeconds)
	return p, e
}

func (h *hub) requestInstanceRun(ctx context.Context, p instanceSpec, key string, admin bool) (int64, error) {
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var id int64
	var desired string
	e = tx.QueryRowContext(ctx, `SELECT id,desired FROM runtime_instances WHERE game=$1 AND template=$2 AND instance_key=$3 FOR UPDATE`, p.Game, p.Template, key).Scan(&id, &desired)
	if e == nil {
		if desired == "stopped" && !admin {
			return id, errInstanceStopped
		}
		if desired != "running" {
			var count int
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM runtime_instances WHERE game=$1 AND template=$2 AND desired='running'`, p.Game, p.Template).Scan(&count); e != nil {
				return id, e
			}
			if count >= p.Limit {
				return id, errInstanceQuota
			}
		}
		if _, e = tx.ExecContext(ctx, `UPDATE runtime_instances SET desired='running',
    retry_at=CASE WHEN $2 THEN now() ELSE retry_at END WHERE id=$1`, id, admin); e != nil {
			return id, e
		}
		return id, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return id, e
	}
	// Hard cap on registry keys, not just live interpreters. Stale sleeping
	// keys can be retired explicitly by the owner after verifying no players.
	var count int
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM runtime_instances WHERE game=$1`, p.Game).Scan(&count); e != nil {
		return id, e
	}
	if count >= 128 {
		return id, errInstanceQuota
	}
	if !admin && !p.Autostart {
		return id, errInstanceDenied
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM runtime_instances WHERE game=$1 AND template=$2 AND desired='running'`, p.Game, p.Template).Scan(&count); e != nil {
		return id, e
	}
	if count >= p.Limit {
		return id, errInstanceQuota
	}
	if e = tx.QueryRowContext(ctx, `INSERT INTO runtime_instances(game,template,version,instance_key,desired)
 VALUES($1,$2,$3,$4,'running') RETURNING id`, p.Game, p.Template, p.Version, key).Scan(&id); e != nil {
		return id, e
	}
	if e = recordInstance(ctx, tx, id, "created"); e != nil {
		return id, e
	}
	return id, tx.Commit()
}

func (h *hub) approveInstanceSwitch(in request, out *result) error {
	h.mu.RLock()
	source := h.rooms[strings.ToLower(in.Code)]
	h.mu.RUnlock()
	if source == nil || source.instance == nil || source.room.Game != in.Game || source.room.Version != *in.Version {
		return errInstanceDenied
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	var expected serviceBuildKey
	if out.launch != nil {
		expected = out.launch.Build
	}
	if source.serviceBuild != expected {
		return errInstanceDenied
	}
	if source.closed || source.privateMatch != out.privateMatch {
		return errInstanceUnavailable
	}
	for _, s := range source.players {
		if s == nil || s.player != out.player || s.addr == nil || !equal(s.hash, out.session) {
			continue
		}
		vm := source.machine
		// The running source game explicitly allows this exact target. No
		// mutating work belongs in this hook: it can run again after an error.
		data := []byte(in.Text + "\x00" + in.Detail)
		if vm.module.ExportedFunction("arc_transfer") == nil || !vm.module.Memory().Write(vm.ptr, data) {
			return errInstanceDenied
		}
		if e := vm.hook("arc_transfer", uint64(out.player), uint64(len(data))); e != nil {
			return errInstanceDenied
		}
		return nil
	}
	return errInstanceDenied
}

func (h *hub) instanceRequest(ctx context.Context, in request, out *result) error {
	h.creation.Lock()
	defer h.creation.Unlock()
	if !h.runtimeHealthy.Load() {
		return errInstanceUnavailable
	}
	select {
	case <-h.stop:
		return errInstanceUnavailable
	default:
	}
	p, e := readInstanceSpec(ctx, h.db, in.Game, in.Text)
	if e == sql.ErrNoRows {
		return errInstanceDenied
	}
	if e != nil {
		return e
	}
	if p.Version != *in.Version || (!out.instanceOwner && !p.AllowPlayers) {
		return errInstanceDenied
	}
	if in.Action == "instanceTransfer" {
		if e = h.approveInstanceSwitch(in, out); e != nil {
			return e
		}
	}
	id, e := h.requestInstanceRun(ctx, p, in.Detail, false)
	if e != nil {
		return e
	}
	r, e := h.ensureInstance(ctx, id)
	if e != nil {
		return e
	}
	return h.admitInstance(in, out, id, r)
}
func (h *hub) admitInstance(in request, out *result, id int64, r *match) error {
	var expected serviceBuildKey
	if out.launch != nil {
		expected = out.launch.Build
	}
	if r.serviceBuild != expected {
		return errInstanceDenied
	}
	if in.Action == "instanceTransfer" && strings.EqualFold(in.Code, r.room.Code) {
		return errConflict
	}
	out.Instance = &playerInstance{ID: id, State: "ready"}
	r.mu.Lock()
	room := r.room
	if r.closed || (out.privateMatch && r.publicMatch) || (!out.privateMatch && r.privateMatch) {
		r.mu.Unlock()
		return errInstanceUnavailable
	}
	if expected.Environment == "" {
		if out.privateMatch {
			r.privateMatch = true
		} else {
			r.publicMatch = true
		}
	}
	if in.Action == "instancePrepare" {
		r.mu.Unlock()
		return nil
	}
	// An identical retry is not a second connection and doesn't eject the
	// active client's socket before it has received the HTTP response.
	for _, seat := range r.players {
		if seat != nil && seat.player == out.player && equal(seat.hash, out.session) && len(seat.key) != 0 {
			out.Lobby = &room
			out.Ticket = fmt.Sprintf("%x", seat.key)
			out.config = r.config
			out.Capacity = r.config.capacity
			out.Code = room.Code
			r.mu.Unlock()
			return nil
		}
	}
	r.mu.Unlock()
	out.Lobby = &room
	out.Ticket = secret(32)
	out.config = r.config
	out.Capacity = r.config.capacity
	out.Code = room.Code
	return h.reserveLocked(out, "wasm", false)
}

func (h *hub) instanceExit(r *match, cause error) {
	i := r.instance
	if i == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	event := "exited"
	if errors.Is(cause, errInstanceSleep) {
		event = "asleep"
	}
	if errors.Is(cause, errInstanceStopped) {
		event = "stopped"
	}
	select {
	case <-h.stop:
		return
	default:
	}
	if !h.runtimeHealthy.Load() {
		return
	}
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return
	}
	defer tx.Rollback()
	scoped := r.serviceBuild.Environment != ""
	if event == "asleep" {
		_, e = tx.ExecContext(ctx, runtimeSQL(scoped, `UPDATE runtime_instances SET desired='sleep' WHERE id=$1 AND generation=$2 AND desired='running'`), i.id, i.generation)
	} else if event == "exited" {
		_, e = tx.ExecContext(ctx, runtimeSQL(scoped, `UPDATE runtime_instances SET retry_at=now()+interval '20 seconds' WHERE id=$1 AND generation=$2 AND desired='running'`), i.id, i.generation)
	}
	if e == nil {
		if e = recordInstance(ctx, tx, i.id, event, scoped); e == nil {
			_ = tx.Commit()
		}
	}
}

type instanceAdminInput struct {
	BuildSHA512 string        `json:"buildSHA512,omitempty"`
	Environment string        `json:"environment,omitempty"`
	Action      string        `json:"action"`
	Spec        *instanceSpec `json:"spec,omitempty"`
	Template    string        `json:"template,omitempty"`
	Key         string        `json:"key,omitempty"`
	ID          int64         `json:"id,omitempty"`
}

func runtimeEnvironment() string {
	if os.Getenv("ARCLET_ENV") == "development" {
		return "Development"
	}
	return "Production"
}

func (h *hub) runtimeAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "invalid request", 400)
		return
	}
	uid, ok := sdkAccount(w, r, h.db)
	if !ok {
		return
	}
	ctx := r.Context()
	game := r.PathValue("game")
	var owner bool
	if !projectID.MatchString(game) || h.db.QueryRowContext(ctx, "SELECT owner_id=$2 FROM developer_projects WHERE game=$1", game, uid).Scan(&owner) != nil || !owner {
		http.Error(w, "project unavailable", 404)
		return
	}
	var in instanceAdminInput
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid instance request", 400)
		return
	}
	scoped := in.Environment != ""
	if scoped && !validServicesRealm(in.Environment) {
		http.Error(w, "invalid environment", 400)
		return
	}
	read := in.Action == "list" || in.Action == "events"
	out := map[string]any{}
	var e error
	if scoped {
		if !read {
			h.creation.Lock()
			defer h.creation.Unlock()
		}
		out, e = h.scopedRuntimeAdmin(ctx, game, in)
		if e == nil {
			out["environment"], out["available"], out["shared"], out["readOnly"] = in.Environment, true, false, false
		}
	} else if read {
		if in.Action == "list" {
			out, e = h.listInstances(ctx, game, "")
		} else {
			out, e = h.listInstanceEvents(ctx, game, in.ID, "")
		}
	} else {
		h.creation.Lock()
		out, e = h.changeRuntime(ctx, game, in)
		h.creation.Unlock()
	}
	if e != nil {
		switch {
		case errors.Is(e, errDenied) || errors.Is(e, sql.ErrNoRows):
			http.Error(w, "instance unavailable", 404)
		case errors.Is(e, errConflict):
			http.Error(w, "invalid settings or instance still running", 409)
		case errors.Is(e, errInstanceQuota):
			http.Error(w, "instance quota reached", 429)
		case errors.Is(e, errInstanceUnavailable):
			http.Error(w, "worker unavailable", 503)
		default:
			log.Print("Runtime management error")
			http.Error(w, "runtime unavailable", 503)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// Runtime can run modules installed directly from the signed Store catalog,
// which doesn't always create a developer build/review row. Only the Store
// importer registers WASM without a Development marker. Both Development
// registration paths record their exact immutable hash in development_modules
// before the module/policy can be used. Do not expand the console write gate.
func runtimeStoreInventorySQL(game, version string) string {
	return `(` + consoleStoreVersionSQL(game, version) + `) OR (
 EXISTS(SELECT FROM match_modules m JOIN session_policy p USING(game,version)
  WHERE m.game=` + game + ` AND m.version=` + version + ` AND p.wasm)
 AND NOT EXISTS(SELECT FROM development_modules d WHERE d.game=` + game + ` AND d.version=` + version + `))`
}

func runtimeManageableSQL(game, version string) string {
	// $2 is the requested console scope; legacy responses omit this field.
	return `CASE $2 WHEN '' THEN NULL WHEN 'production' THEN (` + consoleStoreVersionSQL(game, version) + `) ELSE false END`
}

func (h *hub) listInstances(ctx context.Context, game, environment string) (map[string]any, error) {
	var templates json.RawMessage
	if e := h.db.QueryRowContext(ctx, `SELECT coalesce(json_agg(json_strip_nulls(row_to_json(t)) ORDER BY t.template),'[]'::json) FROM (
 SELECT name AS template,version,seats,limit_instances AS limit,allow_players AS "allowPlayers",
 autostart,always_on AS "alwaysOn",idle_seconds AS "idleSeconds", `+runtimeManageableSQL("rt.game", "rt.version")+` AS manageable
 FROM runtime_templates rt
 WHERE rt.game=$1 AND ($2 <> 'production' OR (`+runtimeStoreInventorySQL("rt.game", "rt.version")+`))) t`, game, environment).Scan(&templates); e != nil {
		return nil, e
	}
	rows, e := h.db.QueryContext(ctx, `SELECT i.id,i.instance_key,i.template,i.version,i.desired,i.generation,
 t.seats,i.last_event,i.event_at,`+runtimeManageableSQL("i.game", "i.version")+`
 FROM runtime_instances i JOIN runtime_templates t ON (t.game,t.name,t.version)=(i.game,i.template,i.version)
 WHERE i.game=$1 AND ($2 <> 'production' OR (`+runtimeStoreInventorySQL("i.game", "i.version")+`))
 ORDER BY i.event_at DESC,i.id LIMIT 128`, game, environment)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []instanceRecord{}
	for rows.Next() {
		var rec instanceRecord
		if e = rows.Scan(&rec.ID, &rec.Key, &rec.Template, &rec.Version, &rec.Desired, &rec.Generation, &rec.Seats, &rec.Event, &rec.At, &rec.Manageable); e != nil {
			return nil, e
		}
		rec.State = rec.Desired
		if rec.Desired == "running" {
			rec.State = "starting"
			if rec.Event == "start-failed" || rec.Event == "exited" {
				rec.State = "retrying"
			}
			if !h.runtimeHealthy.Load() {
				rec.State = "unavailable"
			}
			if r := h.instanceRoom(rec.ID); r != nil {
				r.mu.Lock()
				if !r.closed {
					rec.State = "ready"
					rec.CPUMillis = r.machine.spent.Milliseconds()
					for _, s := range r.players {
						if s != nil && s.addr != nil {
							rec.Players++
						}
					}
				}
				r.mu.Unlock()
			}
		}
		result = append(result, rec)
	}
	return map[string]any{"environment": runtimeEnvironment(), "workerReady": h.runtimeHealthy.Load(), "templates": templates, "instances": result}, rows.Err()
}

func (h *hub) listInstanceEvents(ctx context.Context, game string, id int64, environment string) (map[string]any, error) {
	var data json.RawMessage
	e := h.db.QueryRowContext(ctx, `SELECT coalesce(json_agg(e ORDER BY e.id DESC),'[]'::json)
 FROM (SELECT e.id,e.event,e.occurred_at AS at FROM runtime_instance_events e
 JOIN runtime_instances i ON i.id=e.instance_id
 WHERE i.game=$1 AND i.id=$2 AND ($3 <> 'production' OR (`+runtimeStoreInventorySQL("i.game", "i.version")+`))
 ORDER BY e.id DESC LIMIT 64) e`, game, id, environment).Scan(&data)
	return map[string]any{"events": data}, e
}

func (h *hub) changeRuntime(ctx context.Context, game string, in instanceAdminInput) (map[string]any, error) {
	select {
	case <-h.stop:
		return nil, errInstanceUnavailable
	default:
	}
	ack := map[string]any{"ok": true}
	storeOnly := in.Environment != ""
	switch in.Action {
	case "configure":
		p := in.Spec
		if p == nil || !validInstanceTemplate(p.Template) || p.Version < 0 || p.Version > 0xffffff ||
			p.Seats < 1 || p.Seats > 32 || p.Limit < 1 || p.Limit > projectInstanceLimit || p.IdleSeconds < 60 || p.IdleSeconds > 3600 {
			return nil, errConflict
		}
		var n int
		if e := h.db.QueryRowContext(ctx, `SELECT count(*) FROM runtime_templates WHERE game=$1 AND name<>$2`, game, p.Template).Scan(&n); e != nil {
			return nil, e
		}
		if n >= 8 {
			return nil, errInstanceQuota
		}
		res, e := h.db.ExecContext(ctx, `INSERT INTO runtime_templates(game,name,version,seats,limit_instances,allow_players,autostart,always_on,idle_seconds)
   SELECT s.game,$2::text,s.version,$4::smallint,$5::smallint,$6::boolean,$7::boolean,$8::boolean,$9::int FROM session_policy s JOIN match_modules m USING(game,version)
   WHERE s.game=$1 AND s.version=$3 AND s.wasm AND s.capacity>=$4
    AND (NOT $10::boolean OR (`+consoleStoreVersionSQL("s.game", "s.version")+`))
   ON CONFLICT(game,name) DO UPDATE SET version=excluded.version,seats=excluded.seats,limit_instances=excluded.limit_instances,
     allow_players=excluded.allow_players,autostart=excluded.autostart,always_on=excluded.always_on,idle_seconds=excluded.idle_seconds
   WHERE NOT EXISTS(SELECT FROM runtime_instances i
       WHERE i.game=excluded.game AND i.template=excluded.name AND i.desired='running')
    AND (NOT $10::boolean OR (`+consoleStoreVersionSQL("runtime_templates.game", "runtime_templates.version")+`))`,
			game, p.Template, p.Version, p.Seats, p.Limit, p.AllowPlayers, p.Autostart, p.AlwaysOn, p.IdleSeconds, storeOnly)
		if e != nil {
			return nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, errConflict
		}
	case "start":
		if !validInstanceTemplate(in.Template) || !validInstanceKey(in.Key) {
			return nil, errConflict
		}
		p, e := readInstanceSpec(ctx, h.db, game, in.Template)
		if e != nil {
			return nil, e
		}
		if storeOnly {
			allowed, e := consoleStoreBuild(ctx, h.db, game, p.Version)
			if e != nil {
				return nil, e
			}
			if !allowed {
				return nil, errDenied
			}
		}
		id, e := h.requestInstanceRun(ctx, p, in.Key, true)
		if e != nil {
			return nil, e
		}
		ack["id"] = id
		// Desired state is durable; the worker retries delayed boots on its own.
		if _, e = h.ensureInstance(ctx, id); e != nil {
			ack["state"] = "pending"
		} else {
			ack["state"] = "ready"
		}
	case "stop", "restart", "retire":
		var desired string
		if e := h.db.QueryRowContext(ctx, `SELECT i.desired FROM runtime_instances i
 JOIN runtime_templates t ON (t.game,t.name)=(i.game,i.template) WHERE i.id=$1 AND i.game=$2
 AND (NOT $3::boolean OR ((`+consoleStoreVersionSQL("i.game", "i.version")+`) AND
 (`+consoleStoreVersionSQL("t.game", "t.version")+`)))`, in.ID, game, storeOnly).Scan(&desired); e != nil {
			return nil, e
		}
		if in.Action == "retire" {
			if desired == "running" || h.instanceRoom(in.ID) != nil {
				return nil, errConflict
			}
			if _, e := h.db.ExecContext(ctx, `DELETE FROM runtime_instances WHERE id=$1 AND game=$2`, in.ID, game); e != nil {
				return nil, e
			}
			return ack, nil
		}
		if _, e := h.db.ExecContext(ctx, `UPDATE runtime_instances SET desired='stopped' WHERE id=$1 AND game=$2`, in.ID, game); e != nil {
			return nil, e
		}
		if r := h.instanceRoom(in.ID); r != nil {
			select {
			case r.instance.stop <- struct{}{}:
			default:
			}
			select {
			case <-r.instance.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if in.Action == "restart" {
			if _, e := h.db.ExecContext(ctx, `UPDATE runtime_instances SET desired='running',retry_at=now() WHERE id=$1`, in.ID); e != nil {
				return nil, e
			}
			if _, e := h.ensureInstance(ctx, in.ID); e != nil {
				ack["state"] = "pending"
			} else {
				ack["state"] = "ready"
			}
		} else if e := recordInstance(ctx, h.db, in.ID, "stopped"); e != nil {
			return nil, e
		}
	default:
		return nil, errConflict
	}
	return ack, nil
}
