package main

import "testing"

func TestCloudFormat(t *testing.T) {
	good := []byte("ARCS\x01\x01\x03rms\x02\x00hi")
	if !validSave(good) || validSave(append(good, 1)) {
		t.Fatal("ARCS framing")
	}
	for i := range good {
		if validSave(good[:i]) {
			t.Fatal("partial save", i)
		}
	}
	if validSave(append([]byte("ARCS\x01\x01\x01x\x01\x10"), make([]byte, 4097)...)) {
		t.Fatal("quota")
	}
}
