package main

import (
	"testing"
	"time"
)

func TestUsageAcrossMonths(t *testing.T) {
	var m meter
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	m.add("a", 1, consumption{in: 31}, feb.Add(-time.Minute))
	m.add("b", 1, consumption{out: 55}, feb)
	m.add("a", 1, consumption{calls: 1}, feb.Add(time.Minute))
	m.add("a", -1, consumption{writes: 1}, feb.Add(2*time.Minute))
	m.add("a", -1, consumption{}, feb.Add(3*time.Minute))
	jan := m.totals[period{"a", "2026-01-01"}]
	next := m.totals[period{"a", "2026-02-01"}]
	if jan.playerNS != int64(time.Minute) || jan.peak != 1 || jan.in != 31 || jan.calls != 0 || next.peak != 2 || next.playerNS != int64(4*time.Minute) || next.writes != 1 || next.calls != 1 || next.out != 0 || next.in != 0 || len(m.live) != 1 {
		t.Fatal(jan, next, m.live)
	}
}
