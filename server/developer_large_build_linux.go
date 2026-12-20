//go:build linux

package main

import (
	"os"
	"syscall"
)

const largeBuildMappingSupported = true

// The normal immutable parser and Ed25519 verifier require a contiguous view
// of the exact signed bytes. Map the bounded spool read-only; do not make a
// full package []byte heap copy or change the signature scheme.
func mapStagedBuild(f *os.File, n int64) ([]byte, func(), error) {
	b, err := syscall.Mmap(int(f.Fd()), 0, int(n), syscall.PROT_READ, syscall.MAP_PRIVATE)
	return b, func() {
		if b != nil {
			_ = syscall.Munmap(b)
		}
	}, err
}
