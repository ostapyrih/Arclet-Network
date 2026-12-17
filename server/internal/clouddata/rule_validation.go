package clouddata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ruleValidation struct {
	kind   Kind
	fields map[string]ruleField
	file   *ruleFile
}
type ruleField struct {
	kind      string
	required  bool
	min, max  *big.Rat
	maxLength *int
}
type ruleFile struct {
	maxBytes int
	types    map[string]bool
}

type fieldSpec struct {
	Type      string      `json:"type"`
	Required  bool        `json:"required"`
	Min       json.Number `json:"min"`
	Max       json.Number `json:"max"`
	MaxLength *int        `json:"maxLength"`
}
type fileSpec struct {
	MaxBytes     int      `json:"maxBytes"`
	ContentTypes []string `json:"contentTypes"`
}

func strictRuleJSON(raw json.RawMessage, out any) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return ErrInvalid
	}
	return nil
}

// Numeric comparisons are exact. Bound exponent and mantissa before large-number allocation.
func ruleNumber(n json.Number) (*big.Rat, bool) {
	s := string(n)
	if len(s) == 0 || len(s) > 128 {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(s[i+1:])
		if err != nil || e < -256 || e > 256 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}
func compileRuleValidation(raw json.RawMessage) (*ruleValidation, error) {
	var v map[string]json.RawMessage
	if json.Unmarshal(raw, &v) != nil || len(v) != 1 {
		return nil, ErrInvalid
	}
	if fields, ok := v["fields"]; ok {
		var specs map[string]json.RawMessage
		if strictRuleJSON(fields, &specs) != nil || len(specs) > 32 {
			return nil, ErrInvalid
		}
		out := &ruleValidation{kind: Database, fields: make(map[string]ruleField, len(specs))}
		for key, field := range specs {
			var spec fieldSpec
			if !ruleFieldName.MatchString(key) || strictRuleJSON(field, &spec) != nil {
				return nil, ErrInvalid
			}
			f := ruleField{kind: spec.Type, required: spec.Required, maxLength: spec.MaxLength}
			switch spec.Type {
			case "string", "boolean", "number", "integer", "object", "array":
			default:
				return nil, ErrInvalid
			}
			if f.maxLength != nil && (f.kind != "string" || *f.maxLength < 0 || *f.maxLength > maxDocument) {
				return nil, ErrInvalid
			}
			for _, bound := range []struct {
				n   json.Number
				dst **big.Rat
			}{{spec.Min, &f.min}, {spec.Max, &f.max}} {
				if bound.n == "" {
					continue
				}
				if f.kind != "number" && f.kind != "integer" {
					return nil, ErrInvalid
				}
				b, ok := ruleNumber(bound.n)
				if !ok || f.kind == "integer" && !b.IsInt() {
					return nil, ErrInvalid
				}
				*bound.dst = b
			}
			if f.min != nil && f.max != nil && f.min.Cmp(f.max) > 0 {
				return nil, ErrInvalid
			}
			out.fields[key] = f
		}
		return out, nil
	}
	if file, ok := v["file"]; ok {
		var spec fileSpec
		if strictRuleJSON(file, &spec) != nil || spec.MaxBytes < 1 || len(spec.ContentTypes) > 16 {
			return nil, ErrInvalid
		}
		f := &ruleFile{maxBytes: spec.MaxBytes, types: make(map[string]bool)}
		for _, mime := range spec.ContentTypes {
			p := strings.Split(mime, "/")
			if len(p) != 2 || len(p[0]) == 0 || len(p[1]) == 0 || len(mime) > 100 || strings.ContainsAny(mime, "*;\t\r\n ") {
				return nil, ErrInvalid
			}
			if f.types[mime] {
				return nil, ErrInvalid
			}
			f.types[mime] = true
		}
		return &ruleValidation{kind: Files, file: f}, nil
	}
	return nil, ErrInvalid
}
func (r *Rules) Supports(kind Kind) bool {
	return r != nil && (kind == Database || kind == Files) && (r.validation == nil || r.validation.kind == kind)
}
func (r *Rules) ValidateDocument(raw json.RawMessage) error {
	if !r.Supports(Database) || !validDocument(raw) || !uniqueGameDocument(raw) {
		return ErrInvalid
	}
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&fields) != nil || fields == nil {
		return ErrInvalid
	}
	if r.validation == nil {
		return nil
	}
	for key, value := range fields {
		f, ok := r.validation.fields[key]
		if !ok || !f.matches(value) {
			return fmt.Errorf("field %s: %w", key, ErrInvalid)
		}
	}
	for key, f := range r.validation.fields {
		if _, ok := fields[key]; f.required && !ok {
			return fmt.Errorf("field %s required: %w", key, ErrInvalid)
		}
	}
	return nil
}
func (f ruleField) matches(value any) bool {
	switch f.kind {
	case "string":
		v, ok := value.(string)
		return ok && (f.maxLength == nil || utf8.RuneCountInString(v) <= *f.maxLength)
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "number", "integer":
		v, ok := value.(json.Number)
		if !ok {
			return false
		}
		n, ok := ruleNumber(v)
		return ok && (f.kind != "integer" || n.IsInt()) &&
			(f.min == nil || n.Cmp(f.min) >= 0) && (f.max == nil || n.Cmp(f.max) <= 0)
	}
	return false
}

// Both metadata fields must come from the server-verified upload, not claims
// supplied by a game. The existing hard storage limits still apply.
func (r *Rules) ValidateFile(size int, contentType string) error {
	if !r.Supports(Files) || size < 0 {
		return ErrInvalid
	}
	if r.validation == nil {
		return nil
	}
	f := r.validation.file
	if size > f.maxBytes || len(f.types) > 0 && !f.types[contentType] {
		return ErrInvalid
	}
	return nil
}
