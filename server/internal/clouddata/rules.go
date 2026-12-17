package clouddata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
)

const maxRulesBytes = 8192

type RuleAction string

const (
	RuleRead   RuleAction = "read"
	RuleCreate RuleAction = "create"
	RuleUpdate RuleAction = "update"
	RuleDelete RuleAction = "delete"
)

// Facts are supplied only by the authenticated server resolver and object lookup,
// never by the client. A shared object has no player owner.
type RuleFacts struct {
	SignedIn, IsOwner, IsServer bool
}

type ruleExpr func(RuleFacts) bool

type Rules struct {
	actions    map[RuleAction]ruleExpr
	validation *ruleValidation
}

var ruleFieldName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,47}$`)

// CompileRules accepts a bounded, versioned JSON language shared by Database
// and Files. Missing operations deny. Data validation is resource-specific
// and is evaluated separately from authorization.
func CompileRules(data []byte) (*Rules, error) {
	if len(data) == 0 || len(data) > maxRulesBytes || !uniqueGameDocument(data) {
		return nil, ErrInvalid
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil || len(obj) < 1 || !bytes.Equal(bytes.TrimSpace(obj["version"]), []byte("1")) {
		return nil, ErrInvalid
	}
	r := &Rules{actions: make(map[RuleAction]ruleExpr)}
	budget := 64
	for _, action := range []RuleAction{RuleRead, RuleCreate, RuleUpdate, RuleDelete} {
		key := string(action)
		if raw, ok := obj[key]; ok {
			expr, err := compileRuleExpr(raw, 0, &budget)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			r.actions[action] = expr
			delete(obj, key)
		}
	}
	delete(obj, "version")
	if raw, ok := obj["validate"]; ok {
		v, err := compileRuleValidation(raw)
		if err != nil {
			return nil, fmt.Errorf("validate: %w", err)
		}
		r.validation = v
		delete(obj, "validate")
	}
	if len(obj) != 0 {
		return nil, ErrInvalid
	}
	return r, nil
}

func (r *Rules) Allows(action RuleAction, facts RuleFacts) bool {
	if r == nil || (!facts.SignedIn && !facts.IsServer) {
		return false
	}
	if expr := r.actions[action]; expr != nil {
		return expr(facts)
	}
	return false
}

func compileRuleExpr(raw json.RawMessage, depth int, budget *int) (ruleExpr, error) {
	raw = bytes.TrimSpace(raw)
	*budget = *budget - 1
	if len(raw) == 0 || depth > 7 || *budget < 0 {
		return nil, ErrInvalid
	}
	switch string(raw) {
	case "true":
		return func(RuleFacts) bool { return true }, nil
	case "false":
		return func(RuleFacts) bool { return false }, nil
	}
	if raw[0] == '"' {
		var atom string
		if json.Unmarshal(raw, &atom) != nil || !ruleFieldName.MatchString(atom) {
			return nil, ErrInvalid
		}
		switch atom {
		case "signedIn":
			return func(f RuleFacts) bool { return f.SignedIn }, nil
		case "isOwner":
			return func(f RuleFacts) bool { return f.SignedIn && f.IsOwner }, nil
		case "isServer":
			return func(f RuleFacts) bool { return f.IsServer }, nil
		default:
			return nil, ErrInvalid
		}
	}
	var obj map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &obj) != nil || len(obj) != 1 {
		return nil, ErrInvalid
	}
	if value, ok := obj["not"]; ok {
		expr, err := compileRuleExpr(value, depth+1, budget)
		if err != nil {
			return nil, err
		}
		return func(f RuleFacts) bool { return !expr(f) }, nil
	}
	for _, op := range []string{"and", "or"} {
		value, ok := obj[op]
		if !ok {
			continue
		}
		var list []json.RawMessage
		if json.Unmarshal(value, &list) != nil || len(list) < 2 || len(list) > 8 {
			return nil, ErrInvalid
		}
		children := make([]ruleExpr, 0, len(list))
		for _, rawChild := range list {
			expr, err := compileRuleExpr(rawChild, depth+1, budget)
			if err != nil {
				return nil, err
			}
			children = append(children, expr)
		}
		want := op == "or"
		return func(f RuleFacts) bool {
			for _, child := range children {
				if child(f) == want {
					return want
				}
			}
			return !want
		}, nil
	}
	return nil, ErrInvalid
}
