package main

import "testing"

func TestServiceFunctionTableIsBounded(t *testing.T) {
	for _, c := range []struct {
		table []byte
		want  bool
	}{
		{[]byte{1, 112, 1, 1, 1}, true}, {[]byte{1, 112, 1, 13, 13}, true}, {[]byte{1, 112, 1, 0x80, 8, 0x80, 8}, true},
		{[]byte{1, 112, 1, 1, 0x81, 0x80, 1}, false}, {[]byte{1, 112, 0, 1, 1}, false}, {[]byte{1, 111, 1, 1, 1}, false},
		{[]byte{2, 112, 1, 1, 1, 112, 1, 1, 1}, false}, {[]byte{1, 112, 1, 1, 1, 0}, false}, {[]byte{1, 112, 1, 2, 1}, false}, {nil, false},
	} {
		if smallFunctionTable(c.table) != c.want {
			t.Fatalf("table % x: want %v", c.table, c.want)
		}
	}
}
