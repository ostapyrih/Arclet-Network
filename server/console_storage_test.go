package main

import (
	"encoding/json"
	"testing"
)

func TestCompanionStorageBounds(t *testing.T) {
	t.Run("optional", func(t *testing.T) {
		var snapshot *companionStorage
		if !snapshot.valid() {
			t.Fatal("old firmware rejected")
		}
	})
	type sample struct {
		state string
		ok    bool
	}
	for _, tc := range []sample{
		{`{"state":"mounted","total":34359738368,"free":21474836480}`, true},
		{`{"state":"mounted","total":8,"free":0}`, true},
		{`{"state":"needs_format"}`, true}, {`{"state":"unavailable"}`, true},
		{`{"state":"unknown"}`, true}, {`{"state":"unavailable","free":0}`, false},
		{`{"state":"mounted","total":8}`, false}, {`{"state":"mounted","total":8,"free":9}`, false},
		{`{"state":"mounted","total":9,"free":-1}`, false},
		{`{"state":"mounted","total":0,"free":0}`, false}, {`{"state":"mounted","total":9007199254740992,"free":0}`, false},
	} {
		var vol companionVolume
		if e := json.Unmarshal([]byte(tc.state), &vol); e != nil {
			t.Fatal(e)
		}
		if validCompanionVolume(&vol, true) != tc.ok {
			t.Error(tc.state)
		}
	}
	if (&companionStorage{Internal: &companionVolume{State: "needs_format"}, SD: &companionVolume{State: "unavailable"}}).valid() {
		t.Fatal("invalid internal state accepted")
	}
}
