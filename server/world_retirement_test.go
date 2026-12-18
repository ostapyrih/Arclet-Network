package main

import (
	"encoding/json"
	"testing"
)

func TestWorldRetirementManifest(t *testing.T) {
	if validSDKManifest(json.RawMessage(`{"server":"server/main.cpp","world":{"max_players":8,"player_servers":true}}`)) {
		t.Fatal("accepted retired manifest")
	}
	if !validSDKManifest(json.RawMessage(`{"server":"server/main.cpp","sessions":{"max_players":8,"wasm":true,"relay":false,"player_create":true}}`)) {
		t.Fatal("ordinary Sessions policy was rejected")
	}
	if validSDKManifest(json.RawMessage(`{"server":"server/main.cpp","sessions":{"max_players":8,"wasm":true,"relay":false,"player_create":true,"save":true}}`)) {
		t.Fatal("accepted retired checkpoint policy")
	}
}
