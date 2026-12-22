package main

import (
	"encoding/json"
	"io"
	"math/bits"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Captures never read legacy version-only lanes. The hot path stores numeric
// measurements only, without invoking SQL or blocking on a Studio connection.
type runtimePoint struct {
	Seq        int64  `json:"seq"`
	At         int64  `json:"atMs"`
	Instance   int64  `json:"instance"`
	Generation int64  `json:"generation"`
	Action     string `json:"action"`
	Players    int    `json:"players"`
	Memory     int64  `json:"memoryBytes"`
	CPU        int64  `json:"cpuUs"`
	Exec       int64  `json:"serverUs"`
	Queue      int64  `json:"queueUs"`
	In         int64  `json:"inBytes"`
	Out        int64  `json:"outBytes"`
	Failed     bool   `json:"failed"`
}
type runtimeCapture struct {
	owner  int64
	id     string
	start  time.Time
	paused bool
	count  int64
	points []runtimePoint
}
type runtimeProfiles struct {
	enabled atomic.Bool
	mu      sync.Mutex
	runs    map[serviceBuildKey]*runtimeCapture
	probes  limiter
}

const profileLimit = 4096

func (p *runtimeProfiles) expire(now time.Time) {
	for k, c := range p.runs {
		if now.Sub(c.start) >= 5*time.Minute {
			delete(p.runs, k)
		}
	}
	p.enabled.Store(len(p.runs) > 0)
}
func (p *runtimeProfiles) add(k serviceBuildKey, point runtimePoint) {
	if k.Environment != realmDevelopment || !p.enabled.Load() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	c := p.runs[k]
	if c == nil || c.paused {
		return
	}
	if now.Sub(c.start) >= 5*time.Minute {
		p.expire(now)
		return
	}
	point.At = now.Sub(c.start).Milliseconds()
	c.count++
	point.Seq = c.count
	if len(c.points) < profileLimit {
		c.points = append(c.points, point)
	} else {
		c.points[(c.count-1)%profileLimit] = point
	}
}
func (p *runtimeProfiles) command(k serviceBuildKey, owner int64, action, id string, after int64) (any, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.expire(now)
	if p.runs == nil {
		p.runs = make(map[serviceBuildKey]*runtimeCapture)
	}
	c := p.runs[k]
	if action == "start" {
		if c != nil && c.owner == owner || c == nil && len(p.runs) >= 16 {
			return nil, false
		}
		c = &runtimeCapture{owner: owner, id: secret(16), start: now}
		p.runs[k] = c
		p.enabled.Store(true)
	} else if c == nil || c.owner != owner || c.id != id || after < 0 || after > c.count {
		return nil, false
	}
	switch action {
	case "pause":
		c.paused = true
	case "resume":
		c.paused = false
	case "stop":
		delete(p.runs, k)
		p.enabled.Store(len(p.runs) > 0)
	case "start", "read":
	default:
		return nil, false
	}
	first := max(after, c.count-profileLimit)
	points := make([]runtimePoint, 0, c.count-first)
	for i := first; i < c.count; i++ {
		points = append(points, c.points[i%profileLimit])
	}
	return map[string]any{"capture": c.id, "cursor": c.count, "lost": first - after, "points": points, "elapsedMs": now.Sub(c.start).Milliseconds()}, true
}

// CLI bearer credentials are checked again on every read, including stop.
// A probe runs a fresh import-free VM with no database state or live seat.
func (h *hub) runtimeProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := cliBearer(r)
	deny := func() { http.Error(w, "denied", 403) }
	if token == "" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		deny()
		return
	}
	var in struct {
		Action, Capture, BuildSHA512, Method string
		Version                              *int
		After                                int64
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || in.Version == nil {
		http.Error(w, "invalid", 400)
		return
	}
	k := serviceBuildKey{r.PathValue("game"), realmDevelopment, in.BuildSHA512, *in.Version}
	if !k.valid() {
		deny()
		return
	}
	var uid int64
	ctx := r.Context()
	err := h.db.QueryRowContext(ctx, `SELECT p.owner_id FROM developer_projects p
 JOIN developer_cli_tokens t ON t.account_id=p.owner_id AND t.digest=$1 AND t.expires>now()
 JOIN developer_builds b ON b.project=p.game AND b.version=$3 AND b.release_digest=$4
 JOIN service_builds s ON s.game=p.game AND s.environment='development' AND s.version=b.version AND s.build_sha512=b.release_digest AND s.wasm IS NOT NULL
 WHERE p.game=$2`, digest(token), k.Game, k.Version, k.SHA512).Scan(&uid)
	if err != nil {
		deny()
		return
	}
	p := &h.profiles
	var out any
	if in.Action == "probe" {
		if in.Method == "" || !sessionName.MatchString(in.Method) || !p.probes.allow(strconv.FormatInt(uid, 10), 120) {
			deny()
			return
		}
		entered := time.Now()
		p.mu.Lock()
		c := p.runs[k]
		allowed := c != nil && !c.paused && c.owner == uid && c.id == in.Capture && entered.Sub(c.start) < 5*time.Minute
		p.mu.Unlock()
		if !allowed {
			deny()
			return
		}
		b, e := loadServiceBuild(ctx, h.db, k)
		if e != nil || !b.RPC {
			http.Error(w, "no rpc", 409)
			return
		}
		vm, e := newVM(b.WASM)
		if e != nil {
			http.Error(w, "invalid module", 422)
			return
		}
		defer vm.close()
		var frame [230]byte
		le.PutUint64(frame[:8], 1)
		copy(frame[8:33], in.Method)
		if !vm.hasRPC() || !vm.module.Memory().Write(vm.ptr, frame[:]) {
			http.Error(w, "invalid rpc", 422)
			return
		}
		start := time.Now()
		cpu := time.Duration(-1)
		result, _, e := executeMeasured(ctx, &cpu, vm.module.ExportedFunction("arc_rpc"))
		pt := runtimePoint{Action: "rpc", At: time.Since(c.start).Milliseconds(), Queue: -1, CPU: -1, Exec: time.Since(start).Microseconds(), Memory: -1, Failed: e != nil || len(result) != 1 || result[0] > 128}
		if cpu >= 0 {
			pt.CPU = cpu.Microseconds()
		}
		if !vm.module.IsClosed() {
			pt.Memory = int64(vm.module.Memory().Size())
		}
		if !pt.Failed {
			pt.Out = int64(result[0])
		}
		out = pt
	} else {
		var ok bool
		out, ok = p.command(k, uid, in.Action, in.Capture, in.After)
		if !ok {
			http.Error(w, "capture unavailable", 409)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (h *hub) sampling(r *match) bool {
	return r.instance != nil && r.serviceBuild.Environment == realmDevelopment && h.profiles.enabled.Load()
}
func (h *hub) sample(r *match, action string, elapsed time.Duration, failed bool) {
	if !h.sampling(r) {
		return
	}
	pt := runtimePoint{Action: action, Instance: r.instance.id, Generation: r.instance.generation, Memory: -1, CPU: -1, Queue: -1, Exec: elapsed.Microseconds(), Players: bits.OnesCount32(r.mask()), Failed: failed, In: r.profileIn, Out: r.profileOut}
	r.profileIn, r.profileOut = 0, 0
	if action == "packet" && !r.entered.IsZero() {
		pt.Queue = max(0, (time.Since(r.entered) - elapsed).Microseconds())
	}
	if vm := r.machine; vm != nil {
		if !vm.module.IsClosed() {
			pt.Memory = int64(vm.module.Memory().Size())
		}
		if elapsed > 0 && vm.lastCPU >= 0 {
			pt.CPU = vm.lastCPU.Microseconds()
		}
	}
	h.profiles.add(r.serviceBuild, pt)
}
