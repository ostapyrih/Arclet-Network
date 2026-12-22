package main

import (
	"bytes"
	"testing"
)

func TestRoomsShareCompiledCodeOnly(t *testing.T) {
	code := serviceWASMFixture(false, false)
	a, err := newVM(code)
	if err != nil {
		t.Fatal(err)
	}
	b, err := newVM(bytes.Clone(code))
	if err != nil {
		t.Fatal(err)
	}
	if a.compiled != b.compiled || a.compiled.users != 2 {
		t.Fatal("the module was compiled twice")
	}
	if !a.module.Memory().Write(a.ptr, []byte("mine")) {
		t.Fatal("no memory")
	}
	if other, _ := b.module.Memory().Read(b.ptr, 4); string(other) == "mine" {
		t.Fatal("rooms share memory")
	}
	if _, ok := a.module.Memory().Grow(serviceMemoryPages); ok {
		t.Fatal("unbounded memory")
	}
	a.close()
	a.close()
	if b.module.IsClosed() || b.compiled.users != 1 {
		t.Fatal("closing one room touched another")
	}
	if _, err := b.call(3, 0, nil); err != nil {
		t.Fatal(err)
	}
	b.close()
}

func TestIdleModulesAreDropped(t *testing.T) {
	code := serviceWASMFixture(false, false)
	pad := func(tag byte) []byte { // a custom section makes a different module
		body := append([]byte{1, 'x', tag}, make([]byte, serviceModuleBytes-len(code)-8)...)
		n := len(body)
		return append(append(bytes.Clone(code), 0, byte(n&127|128), byte(n>>7&127|128), byte(n>>14)), body...)
	}
	for i := range byte(4) {
		v, err := newVM(pad(i))
		if err != nil {
			t.Fatal(err)
		}
		v.close()
	}
	total := 0
	for _, m := range serviceModules.idle {
		total += m.bytes
	}
	if total > idleModuleBytes || len(serviceModules.idle) == 0 {
		t.Fatalf("%d bytes of idle code", total)
	}
}
