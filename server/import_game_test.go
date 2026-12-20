package main

import (
	"bytes"
	"testing"
)

func TestImportPackageFormat(t *testing.T) {
	raw := javaMediaFixture(7)
	entry, ok := inspectImportPackage(raw)
	if !ok || entry.id != suite(raw) || entry.title != "Private Java" || entry.format != "j2p" || entry.runtime != "j2me" {
		t.Fatalf("Java content classified incorrectly: %+v %v", entry, ok)
	}
	unknown := bytes.Clone(raw)
	copy(unknown, "PK\x03\x04")
	corrupt := bytes.Clone(raw)
	corrupt[len(corrupt)-1] ^= 0x80
	invalidSuiteFlag := bytes.Clone(raw)
	le.PutUint32(invalidSuiteFlag[116:], 2)
	legacySuite := bytes.Clone(raw)
	le.PutUint32(legacySuite[116:], 0)
	if old, ok := inspectImportPackage(legacySuite); !ok || old.format != "j2p" {
		t.Fatal("legacy 0 suite flag was rejected")
	}
	for _, data := range [][]byte{nil, raw[:24], unknown, corrupt, invalidSuiteFlag} {
		if _, ok := inspectImportPackage(data); ok {
			t.Fatalf("accepted invalid package (%d bytes)", len(data))
		}
	}
}
