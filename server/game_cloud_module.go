package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero/api"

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
func (cfg gameCloudConfig) invokeCloudModule(ctx context.Context, verify func(context.Context, *sql.Tx) (clouddata.Launch, error), launch clouddata.Launch, code []byte, in cloudModuleInvocation) ([]byte, error) {
	tx, e := cfg.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	current, e := verify(ctx, tx)
	if e != nil || current != launch {
		return nil, clouddata.ErrDenied
	}
	actor, e := clouddata.NewModuleData(current.Environment, current.Game, current.BuildSHA512, current.AccountID, cfg.filesInspect)
	if e != nil {
		return nil, e
	}
	if e = actor.Begin(ctx, tx); e != nil {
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
		if !equal(old, fingerprint) {
			return nil, clouddata.ErrConflict
		}
		return answer, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	if answer, _, e = executeCloudModule(ctx, actor, code, current.AccountID, in); e != nil {
		return nil, e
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

// The mailbox is a bounded two-way buffer in the module's own memory, so the
// sandbox needs no host imports. The module picks its size. The layouts are the
// SDK's sdk/include/arclet/cloud_server.h, little endian:
// call: account i64, method [28], size u32, input;
// request: operation, kind, flags, 0, schema i32, owner i64, revision i64,
// offset u32, size u32, collection, key and after [52] each, 4 spare bytes, body;
// reply: revision i64, schema i32, bytes u32, count u32, flags u32, body;
// list item: owner i64, revision i64, bytes u32, key [52].
type cloudMailbox struct {
	vm   *vm
	run  api.Function
	ptr  uint32
	size int
}

const (
	mailboxRequest = 192
	mailboxReply   = 24
	mailboxItem    = 72
	mailboxCall    = 0 // status that starts a call
	mailboxPoll    = 1 // status that only asks for a request
	mailboxAnswer  = 128
)

func (v *vm) hasRPC() bool {
	shape := func(name string, params ...api.ValueType) bool {
		f := v.module.ExportedFunction(name)
		return f != nil && bytes.Equal(f.Definition().ParamTypes(), params) && bytes.Equal(f.Definition().ResultTypes(), []byte{api.ValueTypeI32})
	}
	return shape("arc_cloud_buffer") && shape("arc_cloud_size") && shape("arc_cloud_rpc", api.ValueTypeI32, api.ValueTypeI32)
}

func (v *vm) mailbox(ctx context.Context) (*cloudMailbox, error) {
	if !v.hasRPC() {
		return nil, errRuntimeUnavailable
	}
	ptr, _, e := execute(ctx, v.module.ExportedFunction("arc_cloud_buffer"))
	if e != nil {
		return nil, e
	}
	size, _, e := execute(ctx, v.module.ExportedFunction("arc_cloud_size"))
	if e != nil {
		return nil, e
	}
	m := &cloudMailbox{vm: v, run: v.module.ExportedFunction("arc_cloud_rpc"), ptr: uint32(ptr[0]), size: int(int32(size[0]))}
	if m.size < cloudModuleMinBuffer || m.size > cloudModuleMaxBuffer {
		return nil, invalidModule
	}
	if _, ok := v.module.Memory().Read(m.ptr, uint32(m.size)); !ok {
		return nil, invalidModule
	}
	return m, nil
}

// step delivers a payload and returns the next request, or the answer of a call.
// Both are nil when the module has nothing to ask.
func (m *cloudMailbox) step(ctx context.Context, payload []byte, status int, limit time.Duration) (request, answer []byte, cost time.Duration, e error) {
	mem := m.vm.module.Memory()
	if len(payload) > m.size || !mem.Write(m.ptr, payload) {
		return nil, nil, 0, invalidModule
	}
	out, cost, e := executeWithin(ctx, nil, limit, m.run, uint64(len(payload)), uint64(status))
	if e != nil {
		return nil, nil, cost, e
	}
	n := int(int32(out[0]))
	if n == 0 {
		return nil, nil, cost, nil
	}
	isAnswer := n < 0
	if isAnswer {
		n = -1 - n
	}
	if isAnswer && (n < 1 || n > mailboxAnswer) || !isAnswer && (n < mailboxRequest || n > m.size) {
		return nil, nil, cost, invalidModule
	}
	data, ok := mem.Read(m.ptr, uint32(n))
	if !ok {
		return nil, nil, cost, invalidModule
	}
	data = bytes.Clone(data)
	if isAnswer {
		return nil, data, cost, nil
	}
	return data, nil, cost, nil
}

func mailboxText(b []byte) (string, bool) {
	text, rest, ok := bytes.Cut(b, []byte{0})
	return string(text), ok && len(bytes.Trim(rest, "\x00")) == 0
}

func decodeCloudRequest(b []byte) (op clouddata.ModuleOperation, e error) {
	names := map[byte]string{1: "get", 2: "put", 3: "delete", 4: "list"}
	kinds := map[byte]clouddata.Kind{1: clouddata.Database, 2: clouddata.Files}
	flags, body := b[2], b[mailboxRequest:]
	var ok [3]bool
	op.Operation, op.Kind = names[b[0]], kinds[b[1]]
	op.Collection, ok[0] = mailboxText(b[32:84])
	op.Key, ok[1] = mailboxText(b[84:136])
	op.After, ok[2] = mailboxText(b[136:188])
	if ok != [3]bool{true, true, true} || op.Operation == "" || op.Kind == "" || flags > 7 || b[3] != 0 || op.Operation != "put" && len(body) != 0 {
		return op, invalidModule
	}
	op.Schema, op.Owner = int(int32(le.Uint32(b[4:]))), int64(le.Uint64(b[8:]))
	if revision := int64(le.Uint64(b[16:])); flags&1 != 0 {
		op.Revision = &revision
	}
	op.More, op.All = flags&2 != 0, flags&4 != 0
	op.Offset, op.Size = int(le.Uint32(b[24:])), int(le.Uint32(b[28:]))
	if op.Kind == clouddata.Files {
		op.Data = body
	} else {
		op.Document = body
	}
	return op, nil
}

func encodeCloudReply(r clouddata.ModuleResult) []byte {
	body := r.Data
	if len(r.Document) != 0 {
		// Without PostgreSQL's spaces the module's reader stays simple.
		var compact bytes.Buffer
		if json.Compact(&compact, r.Document) == nil {
			body = compact.Bytes()
		}
		r.Bytes = len(body)
	}
	b := make([]byte, mailboxReply, mailboxReply+len(body)+len(r.Items)*mailboxItem)
	le.PutUint64(b, uint64(r.Revision))
	le.PutUint32(b[8:], uint32(r.Schema))
	le.PutUint32(b[12:], uint32(r.Bytes))
	le.PutUint32(b[16:], uint32(len(r.Items)))
	if r.More {
		b[20] = 1
	}
	b = append(b, body...)
	for _, i := range r.Items {
		var item [mailboxItem]byte
		le.PutUint64(item[:], uint64(i.Owner))
		le.PutUint64(item[8:], uint64(i.Revision))
		le.PutUint32(item[16:], uint32(i.Bytes))
		copy(item[20:71], i.Key)
		b = append(b, item[:]...)
	}
	return b
}

// answer runs one request of the module. An error means that the whole call or
// match operation failed; what the module may handle itself is a status.
func (m *cloudMailbox) answer(ctx context.Context, data cloudModuleData, request []byte) ([]byte, int, error) {
	op, e := decodeCloudRequest(request)
	if e != nil {
		return nil, 0, e
	}
	result, e := data.Execute(ctx, op)
	switch {
	case e == nil:
		reply := encodeCloudReply(result)
		if len(reply) > m.size { // done, but the result does not fit
			return nil, 413, nil
		}
		return reply, 200, nil
	case errors.Is(e, clouddata.ErrMissing):
		return nil, 404, nil
	case errors.Is(e, clouddata.ErrDenied):
		return nil, 403, nil
	case errors.Is(e, clouddata.ErrInvalid):
		return nil, 400, nil
	case errors.Is(e, clouddata.ErrConflict):
		return nil, 409, nil
	case errors.Is(e, clouddata.ErrQuota):
		return nil, 429, nil
	case errors.Is(e, clouddata.ErrQuarantine):
		return nil, 422, nil
	}
	return nil, 0, e
}

func executeCloudModule(ctx context.Context, actor cloudModuleData, code []byte, account int64, in cloudModuleInvocation) ([]byte, time.Duration, error) {
	v, e := newVM(code)
	if e != nil {
		return nil, 0, e
	}
	defer v.close()
	ctx, cancel := context.WithTimeout(ctx, cloudModuleTime)
	defer cancel()
	m, e := v.mailbox(ctx)
	if e != nil {
		return nil, 0, e
	}
	payload := make([]byte, 40, 40+len(in.Input))
	le.PutUint64(payload, uint64(account))
	copy(payload[8:35], in.Method)
	le.PutUint32(payload[36:], uint32(len(in.Input)))
	payload = append(payload, in.Input...)
	status, spent := mailboxCall, time.Duration(0)
	for {
		request, answer, cost, e := m.step(ctx, payload, status, cloudModuleCPU-spent)
		spent += cost
		if e != nil {
			return nil, spent, e
		}
		if answer != nil {
			return answer, spent, nil
		}
		if request == nil {
			return nil, spent, errCallRefused
		}
		if payload, status, e = m.answer(ctx, actor, request); e != nil {
			return nil, spent, e
		}
	}
}

// The game's handler gave no reply, so nothing it wrote is kept.
var errCallRefused = errors.New("call refused by the game server")

// noCloudData answers a diagnostic call, which must not touch real data.
type noCloudData struct{}

func (noCloudData) Execute(context.Context, clouddata.ModuleOperation) (clouddata.ModuleResult, error) {
	return clouddata.ModuleResult{}, clouddata.ErrDenied
}

// serverCall runs arc::Services::rpc of a game. Only the server can find the
// verified lease for this paired device session. Games first open Database or
// Files normally (a miss is sufficient).
func (cfg gameCloudConfig) serverCall(ctx context.Context, in request) (result, error) {
	var out result
	if in.Text == "" || !sessionName.MatchString(in.Text) || !keyRE.MatchString(in.Token) ||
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
	call := cloudModuleInvocation{Method: in.Text, Nonce: nonce, Input: input}
	answer, e := cfg.invokeCloudModule(ctx, verify, launch, code, call)
	// Two calls may lock the same collections in a different order. The loser
	// was rolled back whole, so it simply runs again.
	for i := 0; i < 3 && databaseDeadlock(e); i++ {
		answer, e = cfg.invokeCloudModule(ctx, verify, launch, code, call)
	}
	if e == nil {
		out.Value = hex.EncodeToString(answer)
	}
	return out, e
}
