package main

import (
	"crypto/sha256"
	"sync"
	"time"
)

const limiterKeys = 50000

// limiter counts requests a minute for each key (a player, a nick), so one
// client cannot use up everybody's share. Never pass an address from a
// forwarded header a client can set. Keys are hashed to keep memory bounded.
type limiter struct {
	sync.Mutex
	start time.Time
	used  map[[sha256.Size]byte]int
}

func (l *limiter) allow(key string, perMinute int) bool {
	id := sha256.Sum256([]byte(key))
	l.Lock()
	defer l.Unlock()
	if l.used == nil || time.Since(l.start) >= time.Minute {
		l.start, l.used = time.Now(), make(map[[sha256.Size]byte]int)
	}
	n, known := l.used[id]
	if n >= perMinute || !known && len(l.used) >= limiterKeys {
		return false
	}
	l.used[id] = n + 1
	return true
}
