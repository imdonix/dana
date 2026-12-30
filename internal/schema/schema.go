// Package schema defines dana's event schema format, payload validation, and
// compatibility classification.
package schema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	MaxEventTypes     = 100
	MaxFieldsPerEvent = 100
	MaxEnumValues     = 100
	MaxStringLength   = 4096
	MaxDisplayNameLen = 80
	MaxDescriptionLen = 500
	MaxUnitLen        = 32
	MaxSafeInteger    = 9007199254740991
)

// NamePattern is the required shape of event type and field names.
var NamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Field types.
const (
	TypeString    = "string"
	TypeNumber    = "number"
	TypeInteger   = "integer"
	TypeBoolean   = "boolean"
	TypeTimestamp = "timestamp"
)

// Schema is a complete, strict definition of an application's event types.
type Schema struct {
	Events map[string]EventType `json:"events"`
}

// EventType describes one kind of event payload.
type EventType struct {
	DisplayName string           `json:"display_name,omitempty"`
	Description string           `json:"description,omitempty"`
	Fields      map[string]Field `json:"fields"`
}

// Field describes a single flat, scalar payload field.
type Field struct {
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Description string   `json:"description,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	MinLength   *int     `json:"min_length,omitempty"`
	MaxLength   *int     `json:"max_length,omitempty"`
}

// Issue describes a problem with a schema document.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ValidationError is returned when a schema document is not valid.
type ValidationError struct {
	Issues []Issue `json:"issues"`
}

func (e *ValidationError) Error() string {
	if len(e.Issues) == 0 {
		return "invalid schema"
	}
	return fmt.Sprintf("invalid schema: %s: %s", e.Issues[0].Path, e.Issues[0].Message)
}

// Parse strictly decodes and validates a schema document.
func Parse(data []byte) (*Schema, error) {
	var s Schema
	if err := decodeStrict(data, &s); err != nil {
		return nil, &ValidationError{Issues: []Issue{{Path: "$", Message: "invalid JSON: " + err.Error()}}}
	}
	if issues := s.Validate(); len(issues) > 0 {
		return nil, &ValidationError{Issues: issues}
	}
	return &s, nil
}

// Validate checks every structural and type-specific constraint.
func (s *Schema) Validate() []Issue {
	var issues []Issue
	if s.Events == nil {
		return []Issue{{Path: "$.events", Message: "events is required"}}
	}
	if len(s.Events) == 0 {
		issues = append(issues, Issue{Path: "$.events", Message: "at least one event type is required"})
	}
	if len(s.Events) > MaxEventTypes {
		issues = append(issues, Issue{Path: "$.events", Message: fmt.Sprintf("at most %d event types are allowed", MaxEventTypes)})
	}
	for _, eventName := range sortedKeys(s.Events) {
		et := s.Events[eventName]
		eventPath := "$.events." + eventName
		if !NamePattern.MatchString(eventName) {
			issues = append(issues, Issue{Path: eventPath, Message: "event name must match ^[a-z][a-z0-9_]{0,63}$"})
		}
		if utf8.RuneCountInString(et.DisplayName) > MaxDisplayNameLen {
			issues = append(issues, Issue{Path: eventPath + ".display_name", Message: fmt.Sprintf("must be at most %d characters", MaxDisplayNameLen)})
		}
		if et.DisplayName != "" && strings.TrimSpace(et.DisplayName) == "" {
			issues = append(issues, Issue{Path: eventPath + ".display_name", Message: "must not be blank"})
		}
		if utf8.RuneCountInString(et.Description) > MaxDescriptionLen {
			issues = append(issues, Issue{Path: eventPath + ".description", Message: fmt.Sprintf("must be at most %d characters", MaxDescriptionLen)})
		}
		if et.Fields == nil {
			issues = append(issues, Issue{Path: eventPath + ".fields", Message: "fields is required (use {} for an event without payload fields)"})
			continue
		}
		if len(et.Fields) > MaxFieldsPerEvent {
			issues = append(issues, Issue{Path: eventPath + ".fields", Message: fmt.Sprintf("at most %d fields are allowed", MaxFieldsPerEvent)})
		}
		for _, fieldName := range sortedKeys(et.Fields) {
			field := et.Fields[fieldName]
			fieldPath := eventPath + ".fields." + fieldName
			if !NamePattern.MatchString(fieldName) {
				issues = append(issues, Issue{Path: fieldPath, Message: "field name must match ^[a-z][a-z0-9_]{0,63}$"})
			}
			issues = append(issues, validateField(field, fieldPath)...)
		}
	}
	return issues
}

func validateField(f Field, path string) []Issue {
	var issues []Issue
	if utf8.RuneCountInString(f.Description) > MaxDescriptionLen {
		issues = append(issues, Issue{Path: path + ".description", Message: fmt.Sprintf("must be at most %d characters", MaxDescriptionLen)})
	}
	if utf8.RuneCountInString(f.Unit) > MaxUnitLen {
		issues = append(issues, Issue{Path: path + ".unit", Message: fmt.Sprintf("must be at most %d characters", MaxUnitLen)})
	}
	add := func(sub, msg string) {
		issues = append(issues, Issue{Path: path + "." + sub, Message: msg})
	}
	switch f.Type {
	case TypeString:
		if f.Min != nil || f.Max != nil {
			add("min", "min/max are only valid for number and integer fields")
			if f.Max != nil {
				add("max", "min/max are only valid for number and integer fields")
			}
		}
		if f.Enum != nil {
			if len(f.Enum) == 0 {
				add("enum", "enum must contain at least one value when present")
			}
			if len(f.Enum) > MaxEnumValues {
				add("enum", fmt.Sprintf("at most %d enum values are allowed", MaxEnumValues))
			}
			seen := make(map[string]struct{}, len(f.Enum))
			for i, v := range f.Enum {
				if v == "" {
					add(fmt.Sprintf("enum[%d]", i), "enum values must not be empty")
				}
				if utf8.RuneCountInString(v) > MaxStringLength {
					add(fmt.Sprintf("enum[%d]", i), fmt.Sprintf("enum values must be at most %d characters", MaxStringLength))
				}
				if _, dup := seen[v]; dup {
					add("enum", fmt.Sprintf("duplicate enum value %q", v))
				}
				seen[v] = struct{}{}
			}
		}
		if f.MinLength != nil || f.MaxLength != nil {
			if f.MinLength != nil && (*f.MinLength < 0 || *f.MinLength > MaxStringLength) {
				add("min_length", fmt.Sprintf("must be between 0 and %d", MaxStringLength))
			}
			if f.MaxLength != nil && (*f.MaxLength < 0 || *f.MaxLength > MaxStringLength) {
				add("max_length", fmt.Sprintf("must be between 0 and %d", MaxStringLength))
			}
			if f.MinLength != nil && f.MaxLength != nil && *f.MinLength > *f.MaxLength {
				add("min_length", "must not exceed max_length")
			}
		}
	case TypeNumber, TypeInteger:
		if f.Enum != nil {
			add("enum", "enum is only valid for string fields")
		}
		if f.MinLength != nil {
			add("min_length", "min_length/max_length are only valid for string fields")
		}
		if f.MaxLength != nil {
			add("max_length", "min_length/max_length are only valid for string fields")
		}
		if f.Min != nil {
			if math.IsNaN(*f.Min) || math.IsInf(*f.Min, 0) {
				add("min", "must be a finite number")
			} else if f.Type == TypeInteger && (math.Trunc(*f.Min) != *f.Min || math.Abs(*f.Min) > MaxSafeInteger) {
				add("min", "integer field bounds must be whole numbers within the safe integer range")
			}
		}
		if f.Max != nil {
			if math.IsNaN(*f.Max) || math.IsInf(*f.Max, 0) {
				add("max", "must be a finite number")
			} else if f.Type == TypeInteger && (math.Trunc(*f.Max) != *f.Max || math.Abs(*f.Max) > MaxSafeInteger) {
				add("max", "integer field bounds must be whole numbers within the safe integer range")
			}
		}
		if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			add("min", "must not exceed max")
		}
	case TypeBoolean, TypeTimestamp:
		if f.Enum != nil {
			add("enum", "enum is only valid for string fields")
		}
		if f.Min != nil || f.Max != nil {
			add("min", "min/max are only valid for number and integer fields")
			if f.Max != nil {
				add("max", "min/max are only valid for number and integer fields")
			}
		}
		if f.MinLength != nil {
			add("min_length", "min_length/max_length are only valid for string fields")
		}
		if f.MaxLength != nil {
			add("max_length", "min_length/max_length are only valid for string fields")
		}
	default:
		add("type", "type must be one of string, number, integer, boolean, timestamp")
	}
	return issues
}

// Normalize returns a copy containing only effective values: empty optional
// metadata and false flags are omitted.
func (s *Schema) Normalize() *Schema {
	if s == nil || s.Events == nil {
		return s
	}
	out := &Schema{Events: make(map[string]EventType, len(s.Events))}
	for name, et := range s.Events {
		fields := make(map[string]Field, len(et.Fields))
		for fname, f := range et.Fields {
			if len(f.Enum) == 0 {
				f.Enum = nil
			}
			fields[fname] = f
		}
		out.Events[name] = EventType{DisplayName: et.DisplayName, Description: et.Description, Fields: fields}
	}
	return out
}

// IsNumeric reports whether the field type is numeric.
func (f Field) IsNumeric() bool {
	return f.Type == TypeNumber || f.Type == TypeInteger
}

func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("empty request body")
		}
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after JSON value")
	}
	return nil
}

// DecodeStrict decodes one JSON value into dst, rejecting unknown fields and trailing data.
// It is shared by API handlers for request envelopes.
func DecodeStrict(data []byte, dst any) error {
	return decodeStrict(data, dst)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func formatNumber(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", v), "0"), ".")
}
