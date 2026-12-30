package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imdonix/dana/internal/timeutil"
)

// ValueIssue describes why a single JSON value does not satisfy a field.
type ValueIssue struct {
	Code    string
	Message string
}

// FieldIssue is a ValueIssue tied to a payload field path.
type FieldIssue struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ParseValue validates and normalizes one JSON value against f. Valid values are
// returned as string, float64, int64, bool, or canonical timestamp string.
func (f Field) ParseValue(raw json.RawMessage) (any, *ValueIssue) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, &ValueIssue{Code: "invalid_type", Message: "field value is missing"}
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, &ValueIssue{Code: "null", Message: "null is not allowed; omit optional fields or provide a value"}
	}
	switch f.Type {
	case TypeString:
		var v string
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected a string"}
		}
		if f.Enum != nil {
			found := false
			for _, allowed := range f.Enum {
				if v == allowed {
					found = true
					break
				}
			}
			if !found {
				return nil, &ValueIssue{Code: "enum", Message: fmt.Sprintf("must be one of %s", enumList(f.Enum))}
			}
		}
		n := utf8.RuneCountInString(v)
		if f.MinLength != nil && n < *f.MinLength {
			return nil, &ValueIssue{Code: "min_length", Message: fmt.Sprintf("must be at least %d characters long", *f.MinLength)}
		}
		if f.MaxLength != nil && n > *f.MaxLength {
			return nil, &ValueIssue{Code: "max_length", Message: fmt.Sprintf("must be at most %d characters long", *f.MaxLength)}
		}
		return v, nil

	case TypeTimestamp:
		var v string
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected an RFC3339 timestamp string"}
		}
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return nil, &ValueIssue{Code: "invalid_timestamp", Message: "must be an RFC3339 timestamp such as 2026-12-30T12:00:00Z"}
		}
		return timeutil.Format(t), nil

	case TypeBoolean:
		var v bool
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected true or false"}
		}
		return v, nil

	case TypeNumber:
		var v float64
		if err := json.Unmarshal(trimmed, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected a finite number"}
		}
		if f.Min != nil && v < *f.Min {
			return nil, &ValueIssue{Code: "min", Message: fmt.Sprintf("must be at least %s", formatNumber(*f.Min))}
		}
		if f.Max != nil && v > *f.Max {
			return nil, &ValueIssue{Code: "max", Message: fmt.Sprintf("must be at most %s", formatNumber(*f.Max))}
		}
		return v, nil

	case TypeInteger:
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var decoded any
		if err := dec.Decode(&decoded); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected an integer"}
		}
		num, ok := decoded.(json.Number)
		if !ok {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected an integer"}
		}
		v, err := strconv.ParseFloat(num.String(), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, &ValueIssue{Code: "out_of_range", Message: "integer is outside the supported range"}
		}
		if math.Trunc(v) != v {
			return nil, &ValueIssue{Code: "not_integer", Message: "expected a whole number"}
		}
		if math.Abs(v) > MaxSafeInteger {
			return nil, &ValueIssue{Code: "out_of_range", Message: "integer must be within the safe integer range"}
		}
		if f.Min != nil && v < *f.Min {
			return nil, &ValueIssue{Code: "min", Message: fmt.Sprintf("must be at least %s", formatNumber(*f.Min))}
		}
		if f.Max != nil && v > *f.Max {
			return nil, &ValueIssue{Code: "max", Message: fmt.Sprintf("must be at most %s", formatNumber(*f.Max))}
		}
		return int64(v), nil

	default:
		return nil, &ValueIssue{Code: "invalid_type", Message: "unsupported field type"}
	}
}

// ParseFilterValue validates only a value's type shape for use in a query filter.
// Field constraints such as enum, bounds, and string lengths are intentionally not
// applied, so filters can probe for values that are outside the schema's domain.
func (f Field) ParseFilterValue(raw json.RawMessage) (any, *ValueIssue) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, &ValueIssue{Code: "invalid_type", Message: "filter value is missing"}
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, &ValueIssue{Code: "null", Message: "null is not allowed as a filter value"}
	}
	switch f.Type {
	case TypeString:
		var v string
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected a string"}
		}
		return v, nil
	case TypeTimestamp:
		var v string
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected an RFC3339 timestamp string"}
		}
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return nil, &ValueIssue{Code: "invalid_timestamp", Message: "must be an RFC3339 timestamp such as 2026-12-30T12:00:00Z"}
		}
		return timeutil.Format(t), nil
	case TypeBoolean:
		var v bool
		if err := json.Unmarshal(trimmed, &v); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected true or false"}
		}
		return v, nil
	case TypeNumber:
		var v float64
		if err := json.Unmarshal(trimmed, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected a finite number"}
		}
		return v, nil
	case TypeInteger:
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var decoded any
		if err := dec.Decode(&decoded); err != nil {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected an integer"}
		}
		num, ok := decoded.(json.Number)
		if !ok {
			return nil, &ValueIssue{Code: "invalid_type", Message: "expected an integer"}
		}
		v, err := strconv.ParseFloat(num.String(), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > MaxSafeInteger {
			return nil, &ValueIssue{Code: "out_of_range", Message: "integer is outside the supported range"}
		}
		if math.Trunc(v) != v {
			return nil, &ValueIssue{Code: "not_integer", Message: "expected a whole number"}
		}
		return int64(v), nil
	default:
		return nil, &ValueIssue{Code: "invalid_type", Message: "unsupported field type"}
	}
}

// ValidateData validates a raw event data object against the event definition.
// It returns the canonical object (without unknown fields) and every field issue.
func (et EventType) ValidateData(data map[string]json.RawMessage) (map[string]any, []FieldIssue) {
	var issues []FieldIssue
	normalized := make(map[string]any, len(data))

	dataKeys := make([]string, 0, len(data))
	for k := range data {
		dataKeys = append(dataKeys, k)
	}
	sortStrings(dataKeys)
	for _, k := range dataKeys {
		if _, ok := et.Fields[k]; !ok {
			issues = append(issues, FieldIssue{Field: "data." + k, Code: "unknown_field", Message: "field is not defined by the schema"})
		}
	}

	fieldNames := make([]string, 0, len(et.Fields))
	for k := range et.Fields {
		fieldNames = append(fieldNames, k)
	}
	sortStrings(fieldNames)
	for _, name := range fieldNames {
		f := et.Fields[name]
		raw, present := data[name]
		if !present {
			if f.Required {
				issues = append(issues, FieldIssue{Field: "data." + name, Code: "required", Message: "required field is missing"})
			}
			continue
		}
		value, vi := f.ParseValue(raw)
		if vi != nil {
			issues = append(issues, FieldIssue{Field: "data." + name, Code: vi.Code, Message: vi.Message})
			continue
		}
		normalized[name] = value
	}
	return normalized, issues
}

// ValidateStoredPayload checks a stored canonical payload against the event definition.
func ValidateStoredPayload(et EventType, payload []byte) []FieldIssue {
	var data map[string]json.RawMessage
	if err := json.Unmarshal(payload, &data); err != nil {
		return []FieldIssue{{Field: "data", Code: "invalid_type", Message: "payload is not a JSON object"}}
	}
	if data == nil {
		return []FieldIssue{{Field: "data", Code: "invalid_type", Message: "payload must be an object"}}
	}
	_, issues := et.ValidateData(data)
	return issues
}

func enumList(values []string) string {
	if len(values) > 8 {
		return strings.Join(values[:8], ", ") + ", …"
	}
	return strings.Join(values, ", ")
}

func sortStrings(s []string) {
	// Insertion sort is plenty for short field lists and avoids importing sort here.
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
