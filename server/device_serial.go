package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
)

const serialAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func serialKey() []byte {
	// Optional 256-bit deployment secret. Never derive it from user data or
	// reuse an authentication, signing or database credential.
	raw := os.Getenv("ARCLET_DEVICE_SERIAL_KEY")
	if len(raw) != 64 {
		return nil
	}
	key, err := hex.DecodeString(raw)
	if err != nil {
		return nil
	}
	return key
}

func deviceSerial(key []byte, factoryMAC string) string {
	if len(key) != 32 || len(factoryMAC) != 12 {
		return ""
	}
	mac, err := hex.DecodeString(factoryMAC)
	if err != nil || mac[0]&1 != 0 || equal(mac, []byte{0, 0, 0, 0, 0, 0}) {
		return ""
	}
	// The protocol accepts only the 6-byte ESP factory eFuse base MAC. Include
	// a versioned domain to keep this derivation distinct from other IDs.
	h := hmac.New(sha256.New, key)
	h.Write([]byte("arclet/device-serial/v1/esp-factory-mac\x00"))
	h.Write(mac)
	digest := h.Sum(nil)
	var bits uint64
	for _, b := range digest[:8] {
		bits = (bits << 8) | uint64(b)
	}
	bits >>= 4
	serial := []byte("ARC-0000-0000-0000")
	for i := len(serial) - 1; i >= 4; i-- {
		if serial[i] != '-' {
			serial[i] = serialAlphabet[bits&31]
			bits >>= 5
		}
	}
	return string(serial)
}
