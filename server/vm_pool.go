package main

import (
	"context"
	"crypto/sha256"
	"sync"

	"github.com/tetratelabs/wazero"
)

const (
	serviceModuleBytes = 1 << 20
	serviceMemoryPages = 16 // 1 MiB, taken only as the module grows into it
	// Compiled code takes up to forty times its size in memory, so modules
	// nobody runs are dropped beyond this much code.
	idleModuleBytes = 2 << 20
)

type compiledModule struct {
	key   [32]byte
	bytes int
	users int
	ready sync.Once
	rt    wazero.Runtime
	code  wazero.CompiledModule
	err   error
}

// vmPool compiles a module once for all its rooms and calls. Every VM is still
// a separate instance with its own memory and globals.
type vmPool struct {
	sync.Mutex
	modules map[[32]byte]*compiledModule
	idle    []*compiledModule // least recently used first
}

var serviceModules = vmPool{modules: map[[32]byte]*compiledModule{}}

func (p *vmPool) take(ctx context.Context, code []byte) (*compiledModule, error) {
	key := sha256.Sum256(code)
	p.Lock()
	m := p.modules[key]
	if m == nil {
		m = &compiledModule{key: key, bytes: len(code)}
		p.modules[key] = m
	}
	for i, other := range p.idle {
		if other == m {
			p.idle = append(p.idle[:i], p.idle[i+1:]...)
			break
		}
	}
	m.users++
	p.Unlock()
	m.ready.Do(func() {
		config := wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(serviceMemoryPages).WithCloseOnContextDone(true)
		m.rt = wazero.NewRuntimeWithConfig(ctx, config)
		m.code, m.err = m.rt.CompileModule(ctx, code)
	})
	if m.err != nil {
		p.release(m)
		return nil, m.err
	}
	return m, nil
}

func (p *vmPool) release(m *compiledModule) {
	p.Lock()
	defer p.Unlock()
	if m.users--; m.users > 0 {
		return
	}
	if m.err != nil {
		p.drop(m)
		return
	}
	p.idle = append(p.idle, m)
	total := 0
	for _, i := range p.idle {
		total += i.bytes
	}
	for total > idleModuleBytes {
		old := p.idle[0]
		p.idle = p.idle[1:]
		total -= old.bytes
		p.drop(old)
	}
}

func (p *vmPool) drop(m *compiledModule) {
	delete(p.modules, m.key)
	m.rt.Close(context.Background())
}
