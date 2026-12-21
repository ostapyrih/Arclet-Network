package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// Generated from Arclet-SDK sdk/compatibility.json by tools/export_game_admission.py.
// No network lookup at runtime: every deployment has its reviewed policy alongside the verifier.
//
//go:embed game_admission.json
var gameAdmissionWire []byte

type gameAdmissionPolicy struct {
	Schema     int                          `json:"schema"`
	NativeABI  [2]uint16                    `json:"native_abi"`
	BaseOS     uint32                       `json:"base_os"`
	Preferred  string                       `json:"preferred_sdk"`
	SDKs       []string                     `json:"supported_sdks"`
	Interfaces map[uint16]map[uint16]uint32 `json:"interfaces"`
}

var uploadAdmission = func() gameAdmissionPolicy {
	var p gameAdmissionPolicy
	if err := json.Unmarshal(gameAdmissionWire, &p); err != nil {
		panic(fmt.Errorf("decode SDK admission contract: %w", err))
	}
	if p.Schema != 1 || p.NativeABI[0] == 0 || p.BaseOS == 0 || !p.accepts(p.Preferred) || len(p.Interfaces) == 0 {
		panic("invalid SDK admission contract")
	}
	return p
}()

// The preferred pin, ABI and compatible pins are read from the same generated contract.
var currentGameSDK = uploadAdmission.Preferred
var currentGameSDKRequired = buildCompatibilityError("New uploads and build releases require Arclet SDK " + strings.Join(uploadAdmission.SDKs, " or ") + ".")

func (p gameAdmissionPolicy) accepts(sdk string) bool {
	for _, accepted := range p.SDKs {
		if sdk == accepted {
			return true
		}
	}
	return false
}

func (p gameAdmissionPolicy) minimumFloor(manifest []byte) (uint32, error) {
	floor := p.BaseOS
	count := int(manifest[abiInterfaceCountAt])
	if count > abiMaxInterfaces {
		return 0, buildCompatibilityError("Invalid interface list in the package manifest.")
	}
	for i := 0; i < count; i++ {
		at := abiInterfacesAt + 4*i
		raw := le.Uint16(manifest[at:])
		if raw&abiRequired == 0 {
			continue
		}
		id, requested := raw&^abiRequired, le.Uint16(manifest[at+2:])
		var found uint16
		var first uint32
		for v, os := range p.Interfaces[id] {
			if v>>8 == requested>>8 && v >= requested && (first == 0 || v < found) {
				found, first = v, os
			}
		}
		if first == 0 {
			return 0, buildCompatibilityError(fmt.Sprintf("Unsupported required Arclet interface %d (%d.%d).", id, requested>>8, requested&255))
		}
		floor = max(floor, first)
	}
	return floor, nil
}
