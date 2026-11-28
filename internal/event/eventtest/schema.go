// Package eventtest checks encoded envelopes against schema.json in tests. It
// supports only the JSON Schema keywords that file uses, and rejects any other
// so that nothing can pass unchecked.
package eventtest

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// Validate checks an encoded envelope against event.Schema.
func Validate(document []byte) error {
	var schema map[string]any
	if err := json.Unmarshal(event.Schema, &schema); err != nil {
		return fmt.Errorf("decode schema: %w", err)
	}
	var value any
	if err := json.Unmarshal(document, &value); err != nil {
		return fmt.Errorf("decode document: %w", err)
	}
	defs, _ := schema["$defs"].(map[string]any)
	return check(defs, schema, value, "$")
}

func check(defs, schema map[string]any, value any, at string) error {
	object, isObject := value.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	for keyword, want := range schema {
		switch keyword {
		case "$schema", "$id", "$defs", "title", "properties":
		case "$ref":
			def, ok := defs[strings.TrimPrefix(want.(string), "#/$defs/")].(map[string]any)
			if !ok {
				return fmt.Errorf("%s: unresolved %v", at, want)
			}
			if err := check(defs, def, value, at); err != nil {
				return err
			}
		case "type":
			types, ok := want.([]any)
			if !ok {
				types = []any{want}
			}
			if !slices.ContainsFunc(types, func(t any) bool { return hasType(value, t.(string)) }) {
				return fmt.Errorf("%s: %v is not of type %v", at, value, want)
			}
		case "const":
			if !reflect.DeepEqual(value, want) {
				return fmt.Errorf("%s: %v is not %v", at, value, want)
			}
		case "enum":
			if !slices.ContainsFunc(want.([]any), func(e any) bool { return reflect.DeepEqual(value, e) }) {
				return fmt.Errorf("%s: %v is not one of %v", at, value, want)
			}
		case "pattern":
			if s, ok := value.(string); ok && !regexp.MustCompile(want.(string)).MatchString(s) {
				return fmt.Errorf("%s: %q does not match %v", at, s, want)
			}
		case "minLength":
			if s, ok := value.(string); ok && float64(len(s)) < want.(float64) {
				return fmt.Errorf("%s: %q is too short", at, s)
			}
		case "minimum":
			if n, ok := value.(float64); ok && n < want.(float64) {
				return fmt.Errorf("%s: %v is below %v", at, n, want)
			}
		case "required":
			for _, key := range want.([]any) {
				if _, ok := object[key.(string)]; isObject && !ok {
					return fmt.Errorf("%s: missing %v", at, key)
				}
			}
		case "additionalProperties":
			if want != false {
				return fmt.Errorf("%s: only additionalProperties:false is supported", at)
			}
			for key := range object {
				if _, ok := properties[key]; !ok {
					return fmt.Errorf("%s: unexpected property %q", at, key)
				}
			}
		case "items":
			list, _ := value.([]any)
			for i, item := range list {
				if err := check(defs, want.(map[string]any), item, fmt.Sprintf("%s[%d]", at, i)); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("%s: unsupported schema keyword %q", at, keyword)
		}
	}
	for key, sub := range properties {
		if child, ok := object[key]; ok {
			if err := check(defs, sub.(map[string]any), child, at+"."+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasType(value any, name string) bool {
	switch v := value.(type) {
	case nil:
		return name == "null"
	case bool:
		return name == "boolean"
	case string:
		return name == "string"
	case float64:
		return name == "number" || (name == "integer" && v == math.Trunc(v))
	case []any:
		return name == "array"
	default:
		return name == "object"
	}
}
