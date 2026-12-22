package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const storeRoot = "2a67f38d44bf158962546fff58574ce6c5daf0ea778f523fd1d4b5e3e737d6d7"
const storeSite = "https://ostapyrih.github.io/Arclet-Store/"

var invalidModule = errors.New("invalid match module")
var (
	errRuntimeDeadline    = errors.New("WASM call deadline exceeded")
	errRuntimeBudget      = errors.New("WASM execution budget exceeded")
	errRuntimeUnavailable = errors.New("WASM module unavailable")
	errRuntimeReply       = errors.New("invalid WASM reply")
)
var le = binary.LittleEndian

// A catalog signed by the root-certified Store key
// authenticates the SHA-512 of the complete .arc.
func verifyCatalog(root ed25519.PublicKey, data, sig []byte) bool {
	if len(root) != 32 || len(sig) != 200 {
		return false
	}
	if string(sig[:4]) != "ARCC" || !bytes.Equal(sig[4:8], root[:4]) || string(bytes.TrimRight(sig[40:64], "\x00")) != "store" || !ed25519.Verify(root, sig[:64], sig[64:128]) {
		return false
	}
	root, sig = sig[8:40], sig[128:]
	return len(sig) == 72 && string(sig[:4]) == "ARSG" && bytes.Equal(sig[4:8], root[:4]) && ed25519.Verify(root, data, sig[8:])
}

type catalogGame struct {
	Sessions        *sessionPolicy
	World           json.RawMessage `json:"world,omitempty"`
	ID, Version     string
	Server          int
	SourceDigest    string                          `json:"source_digest"`
	ReviewID        int64                           `json:"review_id"`
	ListingReviewID int64                           `json:"listing_review_id"`
	Targets         map[string]signedCatalogPackage `json:"targets"`
}

type fetchFile func(context.Context, string, int) ([]byte, error)

// syncModules registers the released versions of games with matches. The signed
// catalog says which reviewed sources a release was built from; the server
// module of those sources is already here, stored when they were built.
func syncModules(ctx context.Context, db *sql.DB, root ed25519.PublicKey, get fetchFile) error {
	games, err := readStoreGames(ctx, root, get, func(g catalogSummary) bool { return g.Sessions })
	if err != nil {
		return err
	}
	for _, g := range games {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !awardGame.MatchString(g.ID) || g.Sessions == nil || !g.Sessions.valid(g) {
			continue
		}
		var major, minor, patch int
		if _, e := fmt.Sscanf(g.Version, "%d.%d.%d", &major, &minor, &patch); e != nil || fmt.Sprintf("%d.%d.%d", major, minor, patch) != g.Version || major < 0 || minor < 0 || patch < 0 || major > 255 || minor > 255 || patch > 255 {
			continue
		}
		version := major<<16 | minor<<8 | patch
		build, err := syncServiceStoreBuild(ctx, db, g, version)
		if err != nil {
			log.Printf("game services registration failed for %s v%s: %v", g.ID, g.Version, err)
			continue
		}
		if err := registerStoreSessionModule(db, g, version, build.WASM, build.RPC); err != nil {
			return err
		}
	}
	return nil
}

func watchStore(db *sql.DB) {
	root, _ := hex.DecodeString(storeRoot)
	client := strictStoreCatalogClient()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		get := func(ctx context.Context, path string, limit int) ([]byte, error) {
			return storeFetch(ctx, client, path, limit)
		}
		err := syncModules(ctx, db, root, get)
		cancel()
		if err != nil {
			log.Print("match catalog: ", err)
		}
		time.Sleep(5 * time.Minute)
	}
}

type vm struct {
	lastCPU    time.Duration
	measure    func(time.Duration)
	persistent bool
	target     int
	compiled   *compiledModule
	module     api.Module
	event      api.Function
	ptr        uint32
	window     time.Time
	spent      time.Duration
}

func (v *vm) close() {
	v.module.Close(context.Background())
	if v.compiled != nil {
		serviceModules.release(v.compiled)
		v.compiled = nil
	}
}

// One table of functions with a fixed bound: C++ function pointers and
// coroutines call through it.
func smallFunctionTable(b []byte) bool {
	if len(b) < 5 || !bytes.Equal(b[:3], []byte{1, 112, 1}) {
		return false
	}
	low, n := binary.Uvarint(b[3:])
	if n <= 0 {
		return false
	}
	high, m := binary.Uvarint(b[3+n:])
	return m > 0 && 3+n+m == len(b) && low <= high && high <= 1<<14
}

func allowedServiceWASM(code []byte) bool {
	if len(code) < 8 || len(code) > serviceModuleBytes {
		return false
	}
	// Disallow imports, start functions and large tables before instantiation.
	for b := code[8:]; len(b) > 0; {
		size, k := binary.Uvarint(b[1:])
		if k <= 0 || size > uint64(len(b)-1-k) {
			return false
		}
		end := 1 + k + int(size)
		if b[0] == 2 || b[0] == 8 || b[0] == 4 && !smallFunctionTable(b[1+k:min(end, len(b))]) {
			return false
		}
		b = b[end:]
	}
	return true
}
func newVM(code []byte) (*vm, error) {
	if !allowedServiceWASM(code) {
		return nil, invalidModule
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	compiled, err := serviceModules.take(ctx, code)
	if err != nil {
		return nil, err
	}
	ok := false
	var m api.Module
	defer func() {
		if !ok {
			if m != nil {
				m.Close(context.Background())
			}
			serviceModules.release(compiled)
		}
	}()
	m, err = compiled.rt.InstantiateModule(ctx, compiled.code, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		return nil, err
	}
	buf, event := m.ExportedFunction("arc_buffer"), m.ExportedFunction("arc_event")
	if buf == nil || event == nil || m.ExportedMemory("memory") == nil {
		return nil, invalidModule
	}
	d := event.Definition()
	if !bytes.Equal(d.ParamTypes(), []byte{127, 127, 127}) || !bytes.Equal(d.ResultTypes(), []byte{127}) || !bytes.Equal(buf.Definition().ResultTypes(), []byte{127}) {
		return nil, invalidModule
	}
	result, _, err := execute(ctx, buf)
	if err != nil {
		return nil, err
	}
	ptr := uint32(result[0])
	if _, valid := m.Memory().Read(ptr, 230); !valid {
		return nil, invalidModule
	}
	ok = true
	return &vm{compiled: compiled, module: m, event: event, ptr: ptr}, nil
}

// Keep a wall-clock watchdog for non-returning code. A slow call never
// publishes a result, even if it returns before the watchdog fires.
func execute(parent context.Context, fn api.Function, args ...uint64) ([]uint64, time.Duration, error) {
	return executeMeasured(parent, nil, fn, args...)
}

// Budget enforcement may use elapsed time when thread accounting is unavailable.
// Only publish CPU when both readings succeeded on the same thread.
func executeMeasured(parent context.Context, cpu *time.Duration, fn api.Function, args ...uint64) ([]uint64, time.Duration, error) {
	return executeWithin(parent, cpu, 5*time.Millisecond, fn, args...)
}

func executeWithin(parent context.Context, cpu *time.Duration, limit time.Duration, fn api.Function, args ...uint64) ([]uint64, time.Duration, error) {
	ctx, cancel := context.WithTimeout(parent, 100*time.Millisecond)
	defer cancel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := time.Now()
	before := threadCPU()
	result, err := fn.Call(ctx, args...)
	after := threadCPU()
	cost := time.Since(start)
	if before >= 0 && after >= before {
		cost = after - before
		if cpu != nil {
			*cpu = cost
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		err = errRuntimeDeadline
	} else if err == nil && cost > limit {
		err = errRuntimeBudget
	}
	return result, cost, err
}

// A trap or deadline closes only this match. The module has no WASI or host imports.
func (v *vm) call(kind, seat int, data []byte) ([]byte, error) {
	v.lastCPU = -1
	if len(data) > 230 || !v.module.Memory().Write(v.ptr, data) {
		return nil, invalidModule
	}
	start := time.Now()
	if start.Sub(v.window) >= time.Second {
		v.window = start
		v.spent = 0
	}
	if v.spent >= 35*time.Millisecond {
		return nil, errRuntimeBudget
	}
	result, cost, err := executeMeasured(context.Background(), &v.lastCPU, v.event, uint64(kind), uint64(seat), uint64(len(data)))
	v.spent += cost
	if v.measure != nil {
		v.measure(cost)
	}
	if err != nil {
		return nil, err
	}
	v.target = -1
	if v.persistent && uint32(result[0]) == 0xfffffffe {
		return nil, asleep
	}
	if v.persistent && result[0] >= 256 {
		if result[0]>>8 > 32 {
			return nil, invalidModule
		}
		v.target = int(result[0]>>8) - 1
		result[0] &= 255
	}
	if result[0] > 230 {
		return nil, invalidModule
	}
	out, ok := v.module.Memory().Read(v.ptr, uint32(result[0]))
	if !ok {
		return nil, invalidModule
	}
	return out, nil
}

// Optional session hooks run in the same VM and share the match CPU budget.
func (v *vm) hook(name string, args ...uint64) error {
	f := v.module.ExportedFunction(name)
	if f == nil {
		return nil
	}
	if time.Since(v.window) >= time.Second {
		v.window = time.Now()
		v.spent = 0
	}
	if v.spent >= 35*time.Millisecond {
		return errConflict
	}
	res, cost, err := execute(context.Background(), f, args...)
	v.spent += cost
	if v.measure != nil {
		v.measure(cost)
	}
	if err != nil || len(res) != 1 || res[0] != 1 {
		return errConflict
	}
	return nil
}

func registerStoreSessionModule(db *sql.DB, g catalogGame, v int, code []byte, rpc bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if code != nil {
		if _, err := tx.Exec("INSERT INTO match_modules(game,version,wasm,rpc) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", g.ID, v, code, rpc); err != nil {
			return err
		}
	}
	if err := installPolicy(tx, g, v); err != nil {
		return err
	}
	return tx.Commit()
}
