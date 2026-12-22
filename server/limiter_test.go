package main

import (
	"strconv"
	"testing"
	"time"
)

func TestLimiterSeparatesKeys(t *testing.T) {
	var l limiter
	for i := 0; i < 3; i++ {
		if !l.allow("a", 3) {
			t.Fatal("refused within the rate")
		}
	}
	if l.allow("a", 3) || !l.allow("b", 3) {
		t.Fatal("one key must not use another's share")
	}
	l.start = time.Now().Add(-time.Minute)
	if !l.allow("a", 3) {
		t.Fatal("a new minute did not start")
	}
	for i := 0; i < limiterKeys; i++ {
		l.allow(strconv.Itoa(i), 3)
	}
	if len(l.used) > limiterKeys || l.allow("new", 3) || !l.allow("a", 3) {
		t.Fatal("key memory is not bounded")
	}
}
