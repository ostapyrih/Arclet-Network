package main

import "errors"

var errLobbyRetired = errors.New("Legacy lobbies retired; use Sessions")

// A compatibility name for the existing JSON response envelope, also used
// by Sessions. No legacy lobby storage here.
type lobbyView struct {
	Code    string `json:"code"`
	Game    string `json:"game"`
	Version int    `json:"version"`
	Host    bool   `json:"host"`
	Public  bool   `json:"public"`
	Started bool   `json:"started"`
}

func legacyLobbyAction(action string) bool {
	switch action {
	case "create", "quick", "join", "current", "leave", "ready", "unready", "start", "ticket":
		return true
	}
	return false
}

var errWorldRetired = errors.New("Arclet Worlds retired; use Sessions and Cloud Database")

func retiredWorldAction(action string) bool {
	switch action {
	case "worldCreate", "worldList", "worldJoin":
		return true
	}
	return false
}
