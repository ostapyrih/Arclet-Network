package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"
	"time"
)

const testBuildLifetime = 28 * 24 * time.Hour

var errTestTarget = errors.New("This release has no build for that console. Update Arclet OS on it, or check the build status.")
var errTestBuildSigning = errors.New("test build signing is missing or expired")

// This seed is a distinct, optional deployment secret. Never use a Store,
// firmware, publisher, or developer signing key for the test channel.
func testSigningSeed() ([]byte, error) {
	raw := os.Getenv("ARCLET_TEST_SIGNING_SEED")
	if raw == "" {
		return nil, nil
	}
	seed, err := hex.DecodeString(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid test signing seed configuration")
	}
	return seed, nil
}

// AT28 || issued (uint64 LE Unix seconds) || expiry (same) || SHA-512 bytes
// || project (32-byte NUL-padded ASCII) || Ed25519 signature over prior bytes.
// The dedicated public key is trusted only by the firmware's managed test
// loader; the Store/release package signature format is unchanged.
func issueTestPermit(seed []byte, game, hash string, now time.Time) (permit []byte, issued, expires *time.Time, err error) {
	if len(seed) == 0 {
		return nil, nil, nil, nil
	}
	if len(seed) != ed25519.SeedSize || !projectID.MatchString(game) || !buildHash.MatchString(hash) || now.Unix() <= 0 {
		return nil, nil, nil, errTestBuildSigning
	}
	raw, err := hex.DecodeString(hash)
	if err != nil {
		return nil, nil, nil, errTestBuildSigning
	}
	start := now.UTC().Truncate(time.Second)
	end := start.Add(testBuildLifetime)
	msg := make([]byte, 116, 180)
	copy(msg, "AT28")
	le.PutUint64(msg[4:12], uint64(start.Unix()))
	le.PutUint64(msg[12:20], uint64(end.Unix()))
	copy(msg[20:84], raw)
	copy(msg[84:116], game)
	return append(msg, ed25519.Sign(ed25519.NewKeyFromSeed(seed), msg)...), &start, &end, nil
}
