package main

import (
	"bytes"
	"testing"
)

func TestCloudFormat(t *testing.T) {
	good := []byte("ARCS\x01\x01\x03rms\x02\x00hi")
	valid := func(b []byte) bool { return readSave(bytes.NewReader(b)) }
	if !valid(good) || valid(append(good, 1)) {
		t.Fatal("ARCS framing")
	}
	for i := range good {
		if valid(good[:i]) {
			t.Fatal("partial save", i)
		}
	}
	large := append([]byte("ARCS\x02\x01\x00\x00\x00\x01x\x01\x00\x01\x00"), make([]byte, 65537)...)
	if !valid(large) || valid(large[:len(large)-1]) {
		t.Fatal("large record or interrupted transfer")
	}
}
