package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/ostapyrih/Arclet-Network/server/internal/clouddata"
)

const fixtureModuleOperation = `{"operation":"put","collection":"module-only","key":"round1","schema":1,"document":{"score":37}}`

func mailboxWasm(op string) []byte {
	// One page, four exports, no WASM imports or start. Mode 0 writes the
	// embedded operation in the mailbox using memory.copy, mode 200 returns
	// true, other host statuses return false. This is a local Go test fixture.
	appendU := func(b []byte, n int) []byte { return binary.AppendUvarint(b, uint64(n)) }
	appendS := func(b []byte, n int) []byte {
		for {
			c := byte(n & 127)
			n >>= 7
			if n == 0 && c&64 == 0 || n == -1 && c&64 != 0 {
				return append(b, c)
			}
			b = append(b, c|128)
		}
	}
	section := func(b []byte, code byte, value []byte) []byte {
		return append(appendU(append(b, code), len(value)), value...)
	}
	i32 := func(b []byte, n int) []byte { return appendS(append(b, 0x41), n) }
	b := []byte{0, 97, 115, 109, 1, 0, 0, 0}
	b = section(b, 1, []byte{3, 0x60, 0, 1, 127, 0x60, 3, 127, 127, 127, 1, 127, 0x60, 2, 127, 127, 1, 127})
	b = section(b, 3, []byte{5, 0, 1, 0, 2, 0})
	b = section(b, 5, []byte{1, 1, 1, 1})
	exports := []byte{6}
	for i, name := range []string{"arc_buffer", "arc_event", "arc_cloud_buffer", "arc_cloud_rpc", "arc_cloud_size", "memory"} {
		exports = append(appendU(exports, len(name)), []byte(name)...)
		if i < 5 {
			exports = append(exports, 0, byte(i))
		} else {
			exports = append(exports, 2, 0)
		}
	}
	b = section(b, 7, exports)
	body := []byte{0, 0x20, 1, 0x45, 0x04, 127}
	body = i32(body, 1024)
	body = i32(body, 10000)
	body = i32(body, len(op))
	body = append(body, 0xfc, 10, 0, 0)
	body = i32(body, len(op))
	body = append(body, 0x05, 0x20, 1)
	body = i32(body, 200)
	body = append(body, 0x46, 0x04, 127)
	body = i32(body, 1024)
	body = i32(body, 10100)
	body = i32(body, 4)
	body = append(body, 0xfc, 10, 0, 0)
	body = i32(body, -4)
	body = append(body, 0x05)
	body = i32(body, 1024)
	body = i32(body, 10104)
	body = i32(body, 5)
	body = append(body, 0xfc, 10, 0, 0)
	body = i32(body, -5)
	body = append(body, 0x0b, 0x0b, 0x0b)
	codes := []byte{5}
	for _, c := range [][]byte{{0, 0x41, 0, 0x0b}, {0, 0x41, 0, 0x0b}, append(i32([]byte{0}, 1024), 0x0b), body, append(i32([]byte{0}, 8192), 0x0b)} {
		codes = append(appendU(codes, len(c)), c...)
	}
	b = section(b, 10, codes)
	data := []byte{2, 0}
	data = i32(data, 10000)
	data = append(data, 0x0b)
	data = append(appendU(data, len(op)), []byte(op)...)
	data = append(data, 0)
	data = i32(data, 10100)
	data = append(data, 0x0b, 9)
	data = append(data, []byte("truefalse")...)
	return section(b, 11, data)
}

type fixtureCloudActor struct{ calls int }

func (a *fixtureCloudActor) Execute(_ context.Context, op clouddata.ModuleOperation) (clouddata.ModuleResult, error) {
	a.calls++
	if op.Operation != "put" || op.Collection != "module-only" || op.Key != "round1" || !json.Valid(op.Document) {
		return clouddata.ModuleResult{}, clouddata.ErrInvalid
	}
	return clouddata.ModuleResult{Revision: 1}, nil
}

func TestCloudModuleMailbox(t *testing.T) {
	actor := &fixtureCloudActor{}
	got, err := executeCloudModule(t.Context(), actor, mailboxWasm(fixtureModuleOperation), 1, cloudModuleInvocation{Method: "award"})
	if err != nil || string(got) != "true" || actor.calls != 1 {
		t.Fatalf("mailbox: %s %v %d", got, err, actor.calls)
	}
}
