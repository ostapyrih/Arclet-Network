package clouddata

import "testing"

func TestRules(t *testing.T) {
	r, err := CompileRules([]byte(`{"version":1,"read":{"or":["signedIn","isServer"]},"create":"isServer","update":{"and":["signedIn","isOwner",{"not":"isServer"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	player, owner, server := RuleFacts{SignedIn: true}, RuleFacts{SignedIn: true, IsOwner: true}, RuleFacts{IsServer: true}
	for _, v := range []struct {
		op RuleAction
		f  RuleFacts
		ok bool
	}{
		{RuleRead, RuleFacts{}, false}, {RuleRead, player, true}, {RuleRead, server, true},
		{RuleCreate, owner, false}, {RuleCreate, server, true}, {RuleUpdate, player, false},
		{RuleUpdate, owner, true}, {RuleUpdate, server, false}, {RuleDelete, server, false},
	} {
		if got := r.Allows(v.op, v.f); got != v.ok {
			t.Errorf("%s %+v got %v want %v", v.op, v.f, got, v.ok)
		}
	}
}
func TestMalformedRulesDenyBeforeUse(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"version":2}`, `{"version":1,"unexpected":true}`, `{"version":1,"read":"admin"}`,
		`{"version":1,"read":null}`, `{"version":1,"read":true,"read":false}`,
		`{"version":1,"read":{"and":["signedIn"],"and":[true,true]}}`,
		`{"version":1,"read":{"or":[]}}`, `{"version":1,"read":{"not":{"foo":true}}}`,
	} {
		if r, err := CompileRules([]byte(raw)); err == nil || r != nil {
			t.Errorf("accepted %s", raw)
		}
	}
	r, err := CompileRules([]byte(`{"version":1,"read":true}`))
	if err != nil || r.Allows(RuleRead, RuleFacts{}) {
		t.Fatal("allow-all must not bypass authentication")
	}
}

func TestResourceValidation(t *testing.T) {
	doc, err := CompileRules([]byte(`{"version":1,"create":"isServer","validate":{"fields":{"gold":{"type":"integer","required":true,"min":0,"max":100},"name":{"type":"string","maxLength":3}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`{"gold":100,"name":"кіт"}`, `{"gold":0}`} {
		if err := doc.ValidateDocument([]byte(value)); err != nil {
			t.Errorf("%s: %v", value, err)
		}
	}
	for _, value := range []string{`{}`, `{"gold":101}`, `{"gold":1.5}`, `{"gold":0,"admin":true}`, `{"gold":0,"name":"кітик"}`, `{"gold":-1}`, `{"gold":1,"gold":3}`, `{"gold":"1"}`} {
		if err := doc.ValidateDocument([]byte(value)); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
	files, err := CompileRules([]byte(`{"version":1,"create":"isServer","validate":{"file":{"maxBytes":1024,"contentTypes":["image/png"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if files.ValidateFile(1024, "image/png") != nil || files.ValidateFile(1025, "image/png") == nil || files.ValidateFile(2, "text/plain") == nil || doc.Supports(Files) || files.Supports(Database) {
		t.Fatal("mixed resource policy or bypassed validation")
	}
}
