package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const (
	cloudModuleMinBuffer = 1 << 10
	cloudModuleMaxBuffer = 128 << 10
	// One call holds a transaction, so its time is bounded, not its operations.
	cloudModuleTime = 2 * time.Second
	cloudModuleCPU  = 50 * time.Millisecond
)

type cloudModuleInvocation struct {
	Method string
	Nonce  string
	Input  []byte
}

func (cfg gameCloudConfig) moduleBytes(ctx context.Context, launch clouddata.Launch) ([]byte, error) {
	if cfg.moduleFetch == nil || !projectID.MatchString(launch.Game) || !buildHash.MatchString(launch.SourceSHA512) {
		return nil, clouddata.ErrDenied
	}
	// Every binary of a release carries the same server module.
	var hash string
	if e := cfg.db.QueryRowContext(ctx, `SELECT sha512 FROM public.developer_builds
 WHERE project=$1 AND $2 IN (sha512,release_digest) ORDER BY target LIMIT 1`, launch.Game, launch.SourceSHA512).Scan(&hash); e != nil {
		return nil, e
	}
	if code := cfg.modules.get(launch.Game + "/" + hash); code != nil {
		return code, nil
	}
	blob, e := cfg.moduleFetch(ctx, launch.Game+"/"+hash+".arc", 2<<20)
	if e != nil {
		return nil, e
	}
	v := launch.Version
	code, version, e := extract(catalogGame{ID: launch.Game, Version: fmt.Sprintf("%d.%d.%d", v>>16, v>>8&255, v&255)},
		signedCatalogPackage{SHA512: hash, Size: int64(len(blob))}, blob)
	if e != nil || version != v {
		return nil, invalidModule
	}
	cfg.modules.put(launch.Game+"/"+hash, code)
	return code, nil
}

func databaseDeadlock(e error) bool {
	var state interface{ SQLState() string }
	return errors.As(e, &state) && state.SQLState() == "40P01"
}

// moduleCache keeps the modules (at most 64 KiB each) of recently called
// builds. A build's bytes never change, so an entry cannot become stale.
type moduleCache struct {
	sync.Mutex
	code  map[string][]byte
	order []string
}

func (c *moduleCache) get(build string) []byte {
	if c == nil {
		return nil
	}
	c.Lock()
	defer c.Unlock()
	return c.code[build]
}

func (c *moduleCache) put(build string, code []byte) {
	if c == nil {
		return
	}
	c.Lock()
	defer c.Unlock()
	if c.code == nil {
		c.code = map[string][]byte{}
	}
	if c.code[build] != nil {
		return
	}
	if len(c.order) == 128 {
		delete(c.code, c.order[0])
		c.order = c.order[1:]
	}
	c.code[build], c.order = code, append(c.order, build)
}

// A caller provides only the gameplay method, nonce and bytes. Game/account/
// environment/capability all come from the re-verified launch. Mutation and
// replay receipt commit together, or both roll back if the module fails.
func (cfg gameCloudConfig) invokeCloudModule(ctx context.Context, verify func(context.Context, *sql.Tx) (clouddata.Launch, error), launch clouddata.Launch, code []byte, in cloudModuleInvocation, maxAnswer int) (json.RawMessage, error) {
	tx, e := cfg.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	current, e := verify(ctx, tx)
	if e != nil || current != launch {
		return nil, clouddata.ErrDenied
	}
	actor, e := clouddata.NewModuleData(ctx, tx, current, cfg.filesInspect)
	if e != nil {
		return nil, e
	}
	args := []any{current.Environment, current.Game, current.SourceSHA512, current.AccountID, in.Nonce}
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))",
		fmt.Sprintf("cloud-rpc/%s/%s/%s/%d", current.Environment, current.Game, current.SourceSHA512, current.AccountID)); e != nil {
		return nil, e
	}
	const receipt = `environment=$1 AND game=$2 AND build=$3 AND account_id=$4`
	// Any call also clears a few old receipts of players who never came back.
	if _, e = tx.ExecContext(ctx, `DELETE FROM arclet_game_cloud.module_receipts WHERE ctid IN (
 SELECT ctid FROM arclet_game_cloud.module_receipts WHERE created<now()-interval '1 hour' ORDER BY created LIMIT 100 FOR UPDATE SKIP LOCKED)`); e != nil {
		return nil, e
	}
	fingerprint := digest(fmt.Sprintf("%s/%x", in.Method, in.Input))
	var old, answer []byte
	e = tx.QueryRowContext(ctx, "SELECT fingerprint,response FROM arclet_game_cloud.module_receipts WHERE "+receipt+" AND nonce=$5", args...).Scan(&old, &answer)
	if e == nil {
		if !equal(old, fingerprint) || len(answer) > maxAnswer {
			return nil, clouddata.ErrConflict
		}
		return answer, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	answer, e = executeCloudModule(ctx, actor, code, current.AccountID, in)
	if e != nil {
		return nil, e
	}
	if len(answer) > maxAnswer {
		return nil, invalidModule
	}
	if !launch.Expires.After(time.Now()) {
		return nil, clouddata.ErrDenied
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO arclet_game_cloud.module_receipts(environment,game,build,account_id,nonce,fingerprint,response)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, append(args, fingerprint, answer)...)
	if e != nil {
		return nil, e
	}
	return answer, tx.Commit()
}

type cloudModuleData interface {
	Execute(context.Context, clouddata.ModuleOperation) (clouddata.ModuleResult, error)
}

// A bounded two-way mailbox keeps the original sandbox and disallows all
// host imports. The module picks its size, up to a whole document with room.
// Positive lengths request a data operation; negative lengths
// return a JSON response; zero returns null. First status is 0.
func executeCloudModule(ctx context.Context, actor cloudModuleData, code []byte, account int64, in cloudModuleInvocation) (json.RawMessage, error) {
	v, e := newVM(code)
	if e != nil {
		return nil, e
	}
	defer v.close()
	ctx, cancel := context.WithTimeout(ctx, cloudModuleTime)
	defer cancel()
	buf, capacity, run := v.module.ExportedFunction("arc_cloud_buffer"), v.module.ExportedFunction("arc_cloud_size"), v.module.ExportedFunction("arc_cloud_rpc")
	if buf == nil || capacity == nil || run == nil || len(buf.Definition().ParamTypes()) != 0 || len(capacity.Definition().ParamTypes()) != 0 ||
		!bytes.Equal(buf.Definition().ResultTypes(), []byte{127}) || !bytes.Equal(capacity.Definition().ResultTypes(), []byte{127}) ||
		!bytes.Equal(run.Definition().ParamTypes(), []byte{127, 127}) ||
		!bytes.Equal(run.Definition().ResultTypes(), []byte{127}) {
		return nil, invalidModule
	}
	result, _, e := execute(ctx, buf)
	if e != nil {
		return nil, e
	}
	ptr := uint32(result[0])
	if result, _, e = execute(ctx, capacity); e != nil {
		return nil, e
	}
	size := int64(int32(result[0]))
	mem := v.module.ExportedMemory("memory")
	if size < cloudModuleMinBuffer || size > cloudModuleMaxBuffer {
		return nil, invalidModule
	}
	if _, ok := mem.Read(ptr, uint32(size)); !ok {
		return nil, invalidModule
	}
	payload, _ := json.Marshal(struct {
		Method  string `json:"method"`
		Account int64  `json:"account"`
		Input   []byte `json:"input"`
	}{in.Method, account, in.Input})
	var status uint64
	var spent time.Duration
	for {
		if !mem.Write(ptr, payload) {
			return nil, invalidModule
		}
		out, cost, e := execute(ctx, run, uint64(len(payload)), status)
		if e != nil {
			return nil, e
		}
		if spent += cost; spent > cloudModuleCPU {
			return nil, errRuntimeBudget
		}
		n := int64(int32(out[0]))
		if n == 0 {
			return json.RawMessage("null"), nil
		}
		if n < 0 {
			if -n > 128 {
				return nil, invalidModule
			}
			answer, ok := mem.Read(ptr, uint32(-n))
			if !ok || !json.Valid(answer) {
				return nil, invalidModule
			}
			// Normalize once so the first reply and receipt replays are identical.
			var normalized bytes.Buffer
			if json.Compact(&normalized, answer) != nil {
				return nil, invalidModule
			}
			return normalized.Bytes(), nil
		}
		if n > size {
			return nil, invalidModule
		}
		data, ok := mem.Read(ptr, uint32(n))
		if !ok {
			return nil, invalidModule
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		var op clouddata.ModuleOperation
		if dec.Decode(&op) != nil || dec.Decode(new(any)) != io.EOF {
			return nil, invalidModule
		}
		response, err := actor.Execute(ctx, op)
		switch {
		case err == nil:
			status = 200
		case errors.Is(err, clouddata.ErrMissing):
			status = 404
		case errors.Is(err, clouddata.ErrDenied):
			status = 403
		case errors.Is(err, clouddata.ErrInvalid):
			status = 400
		case errors.Is(err, clouddata.ErrConflict):
			status = 409
		case errors.Is(err, clouddata.ErrQuota):
			status = 429
		case errors.Is(err, clouddata.ErrQuarantine):
			status = 422
		default:
			return nil, err
		}
		payload, e = json.Marshal(response)
		if e != nil {
			return nil, invalidModule
		}
		if int64(len(payload)) > size { // done, but the answer does not fit
			payload, status = []byte("{}"), 413
		}
	}
}

// Standard 0.1.46 firmware already exposes Services::rpc. A reserved method
// prefix opts into the Cloud module without a new firmware ABI or game-side
// lease export. Only the server can find the verified lease for this paired
// device session. Games first open Database normally (a miss is sufficient).
func (cfg gameCloudConfig) legacyCloudRPC(ctx context.Context, in request) (result, error) {
	var out result
	method, ok := strings.CutPrefix(in.Text, "cdb_")
	if !ok || method == "" || !sessionName.MatchString(method) || !keyRE.MatchString(in.Token) ||
		!keyRE.MatchString(in.Device) || !projectID.MatchString(in.Game) || in.Version == nil || cfg.moduleFetch == nil ||
		in.serviceOp != "" || len(in.Code) < 8 || len(in.Code) > 12 || !sessionName.MatchString(in.Code) {
		return out, errDenied
	}
	input, e := hex.DecodeString(in.Operation)
	if e != nil || len(input) > 64 {
		return out, errDenied
	}
	verify := func(ctx context.Context, tx *sql.Tx) (clouddata.Launch, error) {
		l, e := cfg.verifyCloudLaunch(ctx, tx, "session", digest(in.Token))
		if e != nil || l.Game != in.Game || l.Version != *in.Version || l.Device != hex.EncodeToString(digest(in.Device)) {
			return l, clouddata.ErrDenied
		}
		var slot int
		// Slot is also bound to the session; a request cannot select a different profile.
		if tx == nil {
			e = cfg.db.QueryRowContext(ctx, "SELECT slot FROM sessions WHERE digest=$1", digest(in.Token)).Scan(&slot)
		} else {
			e = tx.QueryRowContext(ctx, "SELECT slot FROM sessions WHERE digest=$1", digest(in.Token)).Scan(&slot)
		}
		if e != nil || slot != in.Slot {
			return l, clouddata.ErrDenied
		}
		return l, nil
	}
	launch, e := verify(ctx, nil)
	if e != nil {
		return out, e
	}
	code, e := cfg.moduleBytes(ctx, launch)
	if e != nil {
		return out, e
	}
	nonce := hex.EncodeToString(digest("services-rpc:" + in.Code)[:16])
	if cfg.moduleSlots != nil {
		select {
		case cfg.moduleSlots <- struct{}{}:
			defer func() { <-cfg.moduleSlots }()
		case <-ctx.Done():
			return out, clouddata.ErrQuota
		}
	}
	call := cloudModuleInvocation{Method: method, Nonce: nonce, Input: input}
	answer, e := cfg.invokeCloudModule(ctx, verify, launch, code, call, 128)
	// Two calls may lock the same collections in a different order. The loser
	// was rolled back whole, so it simply runs again.
	for i := 0; i < 3 && databaseDeadlock(e); i++ {
		answer, e = cfg.invokeCloudModule(ctx, verify, launch, code, call, 128)
	}
	if e == nil {
		out.Value = hex.EncodeToString(answer)
	}
	return out, e
}
