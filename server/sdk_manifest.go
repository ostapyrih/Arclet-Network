package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

var sdkVersion = regexp.MustCompile(`^[0-9]{1,3}([.][0-9]{1,3}){2}$`)
var sdkServer = regexp.MustCompile(`^server/([A-Za-z0-9_-]+/)*[A-Za-z0-9_.-]+[.]cpp$`)
var sdkAward = regexp.MustCompile(`^[a-z][a-z0-9_]{0,23}$`)

func sdkInt(v any, min, max int64) bool {
	n, ok := v.(float64)
	return ok && n >= float64(min) && n <= float64(max) && float64(int64(n)) == n
}

func sdkList(v any, allowed string) bool {
	items, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		s, ok := item.(string)
		if !ok || s == "" || strings.Contains(s, " ") || !strings.Contains(" "+allowed+" ", " "+s+" ") {
			return false
		}
	}
	return true
}

func sdkPolicy(v any, fields []string) bool {
	obj, ok := v.(map[string]any)
	if !ok || len(obj) != len(fields)+1 || !sdkInt(obj["max_players"], 1, 32) {
		return false
	}
	for _, k := range fields {
		if _, ok := obj[k].(bool); !ok {
			return false
		}
	}
	return true
}

// Only public SDK settings. Never accept privileged kind, source or game identity.
func validSDKManifest(raw json.RawMessage) bool {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return false
	}
	server, _ := m["server"].(string)
	for k, v := range m {
		switch k {
		case "type":
			if v != "native" && v != "arduboy" {
				return false
			}
		case "version", "min_system":
			s, _ := v.(string)
			if !sdkVersion.MatchString(s) {
				return false
			}
			for _, part := range strings.Split(s, ".") {
				if len(part) == 3 && part > "255" {
					return false
				}
			}
		case "per_arch_download":
			if _, ok := v.(bool); !ok {
				return false
			}
		case "author", "license", "source_url", "genre":
			s, ok := v.(string)
			if !ok || len(s) > 1024 || k == "author" && len(s) > 31 || strings.ContainsRune(s, 0) {
				return false
			}
		case "server":
			if !sdkServer.MatchString(server) {
				return false
			}
		case "sessions":
			if m["world"] != nil || !sdkPolicy(v, []string{"relay", "wasm", "player_create", "save"}) {
				return false
			}
			s := v.(map[string]any)
			if s["wasm"] != (server != "") || s["wasm"] == false && (s["save"] == true || s["relay"] == false) {
				return false
			}
		case "world":
			if server == "" || !sdkPolicy(v, []string{"player_servers"}) {
				return false
			}
		case "ram", "ram_wanted":
			if !sdkInt(v, 0, 4294967295) {
				return false
			}
		case "display":
			if !sdkList(v, "color mono") || len(v.([]any)) == 0 {
				return false
			}
		case "requires", "uses":
			caps, ok := v.(map[string]any)
			if !ok {
				return false
			}
			for name, val := range caps {
				switch name {
				case "axes":
					if val != float64(0) && val != float64(2) && val != float64(4) {
						return false
					}
				case "buttons":
					if !sdkList(val, "core dpad up down left right a b x y l1 r1 l2 r2 l3 r3 start select") {
						return false
					}
				case "features":
					if !sdkList(val, "audio net sd rumble local match server cloud-database cloud-files") {
						return false
					}
				default:
					return false
				}
			}
		case "net":
			net, ok := v.(map[string]any)
			if !ok || len(net) != 1 {
				return false
			}
			hosts, ok := net["hosts"].([]any)
			if !ok {
				return false
			}
			var names []string
			for _, host := range hosts {
				s, ok := host.(string)
				if !ok || s == "" || strings.ContainsAny(s, ",/ \n\r\x00") {
					return false
				}
				names = append(names, s)
			}
			if len(strings.Join(names, ",")) > 63 {
				return false
			}
		case "achievements":
			entries, ok := v.([]any)
			if !ok {
				return false
			}
			seen := map[string]bool{}
			for _, item := range entries {
				a, ok := item.(map[string]any)
				if !ok {
					return false
				}
				id, _ := a["id"].(string)
				title, _ := a["title"].(string)
				if !sdkAward.MatchString(id) || seen[id] || strings.TrimSpace(title) == "" || len(title) > 48 {
					return false
				}
				for _, r := range title {
					if !unicode.IsPrint(r) {
						return false
					}
				}
				for field := range a {
					if field != "id" && field != "title" && field != "goal" {
						return false
					}
				}
				if goal, present := a["goal"]; present && !sdkInt(goal, 1, 2147483647) {
					return false
				}
				seen[id] = true
			}
		default:
			return false
		}
	}
	return true
}

func validListingGenre(genre string) bool {
	switch genre {
	case "action", "adventure", "arcade", "puzzle", "platformer", "rpg", "racing", "simulation", "sports", "strategy", "other":
		return true
	}
	return false
}

type sdkListing struct {
	Genre       *string           `json:"genre,omitempty"`
	Name        map[string]string `json:"name"`
	Description map[string]string `json:"description"`
	Assets      map[string]string `json:"assets"`
}

func (l *sdkListing) valid() bool {
	if l.Genre != nil && !validListingGenre(*l.Genre) || l.Assets == nil || strings.TrimSpace(l.Name["en"]+l.Name["uk"]) == "" {
		return false
	}
	for k, v := range l.Name {
		if (k != "en" && k != "uk") || len(v) > 96 || strings.ContainsRune(v, 0) {
			return false
		}
	}
	for k, v := range l.Description {
		if (k != "en" && k != "uk") || len(v) > 4000 || strings.ContainsRune(v, 0) {
			return false
		}
	}
	for k, v := range l.Assets {
		if !assetSlot.MatchString(k) || !assetName.MatchString(v) {
			return false
		}
	}
	return true
}
