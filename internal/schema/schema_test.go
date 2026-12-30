package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func mustParse(t *testing.T, raw string) *Schema {
	t.Helper()
	s, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return s
}

func TestParseRejectsInvalidSchemas(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", ``, "invalid JSON"},
		{"unknown root key", `{"events":{},"extra":true}`, "unknown field"},
		{"missing events", `{}`, "events is required"},
		{"empty events", `{"events":{}}`, "at least one event type"},
		{"bad event name", `{"events":{"Bad-Name":{"fields":{}}}}`, "event name must match"},
		{"missing fields", `{"events":{"ping":{}}}`, "fields is required"},
		{"null fields", `{"events":{"ping":{"fields":null}}}`, "fields is required"},
		{"unknown field key", `{"events":{"ping":{"fields":{"x":{"type":"string","pattern":"a"}}}}}`, "unknown field"},
		{"bad field name", `{"events":{"ping":{"fields":{"X":{"type":"string"}}}}}`, "field name must match"},
		{"unknown type", `{"events":{"ping":{"fields":{"x":{"type":"array"}}}}}`, "type must be one of"},
		{"enum on number", `{"events":{"ping":{"fields":{"x":{"type":"number","enum":["a"]}}}}}`, "enum is only valid for string"},
		{"empty enum", `{"events":{"ping":{"fields":{"x":{"type":"string","enum":[]}}}}}`, "enum must contain at least one"},
		{"duplicate enum", `{"events":{"ping":{"fields":{"x":{"type":"string","enum":["a","a"]}}}}}`, "duplicate enum value"},
		{"min above max", `{"events":{"ping":{"fields":{"x":{"type":"number","min":10,"max":2}}}}}`, "must not exceed max"},
		{"length inverted", `{"events":{"ping":{"fields":{"x":{"type":"string","min_length":5,"max_length":2}}}}}`, "must not exceed max_length"},
		{"length too large", `{"events":{"ping":{"fields":{"x":{"type":"string","max_length":99999}}}}}`, "must be between 0 and 4096"},
		{"min on boolean", `{"events":{"ping":{"fields":{"x":{"type":"boolean","min":0}}}}}`, "min/max are only valid"},
		{"fractional integer bound", `{"events":{"ping":{"fields":{"x":{"type":"integer","min":1.5}}}}}`, "whole numbers"},
		{"enum value too long", `{"events":{"ping":{"fields":{"x":{"type":"string","enum":["` + strings.Repeat("a", MaxStringLength+1) + `"]}}}}}`, "at most 4096"},
		{"long description", `{"events":{"ping":{"description":"` + strings.Repeat("x", MaxDescriptionLen+1) + `","fields":{}}}}`, "at most 500"},
		{"blank display name", `{"events":{"ping":{"display_name":"   ","fields":{}}}}`, "must not be blank"},
		{"long display name", `{"events":{"ping":{"display_name":"` + strings.Repeat("x", MaxDisplayNameLen+1) + `","fields":{}}}}`, "at most 80"},
		{"long unit", `{"events":{"ping":{"fields":{"x":{"type":"number","unit":"` + strings.Repeat("u", MaxUnitLen+1) + `"}}}}}`, "at most 32"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.raw))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			var verr *ValidationError
			if !asValidationError(err, &verr) || len(verr.Issues) == 0 {
				t.Fatalf("expected ValidationError with issues, got %T", err)
			}
		})
	}
}

func asValidationError(err error, target **ValidationError) bool {
	ve, ok := err.(*ValidationError)
	if ok {
		*target = ve
	}
	return ok
}

func TestParseValidSchemaAndNormalize(t *testing.T) {
	raw := `{
		"events": {
			"fps_sample": {
				"display_name": "Frame rate sample",
				"description": "Frames",
				"fields": {
					"fps": {"type":"number","required":true,"min":0,"max":1000,"unit":"fps"},
					"platform": {"type":"string","required":true,"enum":["windows","macos"]},
					"level": {"type":"string","max_length":64},
					"seq": {"type":"integer"},
					"ok": {"type":"boolean"},
					"at": {"type":"timestamp"}
				}
			},
			"ping": {"fields": {}}
		}
	}`
	s := mustParse(t, raw)
	if len(s.Events) != 2 {
		t.Fatalf("events = %d, want 2", len(s.Events))
	}
	if _, ok := s.Events["ping"].Fields["nothing"]; ok {
		t.Fatal("unexpected field")
	}
	n := s.Normalize()
	if n.Events["fps_sample"].Fields["level"].Required {
		t.Fatal("optional field unexpectedly required")
	}
	if got := n.Events["fps_sample"].DisplayName; got != "Frame rate sample" {
		t.Fatalf("normalized display_name = %q", got)
	}
	if got := n.Events["ping"].DisplayName; got != "" {
		t.Fatalf("missing display_name should stay empty, got %q", got)
	}
	// Round-trip the normalized form must remain valid.
	encoded, err := json.Marshal(n)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	mustParse(t, string(encoded))
}

func dataObject(t *testing.T, raw string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("bad test data JSON: %v", err)
	}
	return m
}

func TestValidateData(t *testing.T) {
	et := EventType{Fields: map[string]Field{
		"fps":      {Type: TypeNumber, Required: true, Min: floatPtr(0), Max: floatPtr(1000)},
		"platform": {Type: TypeString, Required: true, Enum: []string{"windows", "macos", "linux"}},
		"level":    {Type: TypeString, MinLength: intPtr(2), MaxLength: intPtr(4)},
		"seq":      {Type: TypeInteger, Min: floatPtr(1), Max: floatPtr(10)},
		"ok":       {Type: TypeBoolean},
		"at":       {Type: TypeTimestamp},
	}}

	t.Run("valid normalizes values", func(t *testing.T) {
		raw := `{
			"fps": 58.5,
			"platform": "windows",
			"level": "éé",
			"seq": 1e1,
			"ok": true,
			"at": "2026-12-30T14:00:00+02:00"
		}`
		got, issues := et.ValidateData(dataObject(t, raw))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %+v", issues)
		}
		if got["fps"] != 58.5 || got["platform"] != "windows" || got["level"] != "éé" {
			t.Fatalf("unexpected normalized values: %#v", got)
		}
		if got["seq"] != int64(10) {
			t.Fatalf("seq = %#v (%T), want int64(10)", got["seq"], got["seq"])
		}
		if got["ok"] != true {
			t.Fatalf("ok = %#v", got["ok"])
		}
		if got["at"] != "2026-12-30T12:00:00.000000000Z" {
			t.Fatalf("at = %#v", got["at"])
		}
	})

	errorCases := []struct {
		name  string
		data  string
		field string
		code  string
	}{
		{"missing required", `{"platform":"windows"}`, "data.fps", "required"},
		{"unknown field", `{"fps":10,"platform":"windows","extra":1}`, "data.extra", "unknown_field"},
		{"null field", `{"fps":null,"platform":"windows"}`, "data.fps", "null"},
		{"wrong fps type", `{"fps":"60","platform":"windows"}`, "data.fps", "invalid_type"},
		{"fps below min", `{"fps":-0.1,"platform":"windows"}`, "data.fps", "min"},
		{"fps above max", `{"fps":1000.1,"platform":"windows"}`, "data.fps", "max"},
		{"bad enum", `{"fps":10,"platform":"ios"}`, "data.platform", "enum"},
		{"level too short", `{"fps":10,"platform":"windows","level":"x"}`, "data.level", "min_length"},
		{"level too long", `{"fps":10,"platform":"windows","level":"abcde"}`, "data.level", "max_length"},
		{"seq fractional", `{"fps":10,"platform":"windows","seq":1.5}`, "data.seq", "not_integer"},
		{"seq above max", `{"fps":10,"platform":"windows","seq":11}`, "data.seq", "max"},
		{"seq string", `{"fps":10,"platform":"windows","seq":"3"}`, "data.seq", "invalid_type"},
		{"seq unsafe", `{"fps":10,"platform":"windows","seq":9007199254740992}`, "data.seq", "out_of_range"},
		{"ok not bool", `{"fps":10,"platform":"windows","ok":1}`, "data.ok", "invalid_type"},
		{"bad timestamp", `{"fps":10,"platform":"windows","at":"yesterday"}`, "data.at", "invalid_timestamp"},
		{"timestamp not string", `{"fps":10,"platform":"windows","at":123}`, "data.at", "invalid_type"},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := et.ValidateData(dataObject(t, tc.data))
			if len(issues) != 1 {
				t.Fatalf("issues = %+v, want exactly 1", issues)
			}
			if issues[0].Field != tc.field || issues[0].Code != tc.code {
				t.Fatalf("issue = %+v, want field=%s code=%s", issues[0], tc.field, tc.code)
			}
		})
	}

	t.Run("optional fields may be omitted", func(t *testing.T) {
		got, issues := et.ValidateData(dataObject(t, `{"fps":10,"platform":"macos"}`))
		if len(issues) != 0 || len(got) != 2 {
			t.Fatalf("got=%#v issues=%+v", got, issues)
		}
	})

	t.Run("rune length counts code points", func(t *testing.T) {
		// "éé" is two runes but four UTF-8 bytes; it satisfies max_length 4.
		if _, issues := et.ValidateData(dataObject(t, `{"fps":10,"platform":"windows","level":"éé"}`)); len(issues) != 0 {
			t.Fatalf("unexpected issues: %+v", issues)
		}
	})

	t.Run("multiple issues collected deterministically", func(t *testing.T) {
		_, issues := et.ValidateData(dataObject(t, `{"fps":-1,"platform":"bogus","z":1,"a":2}`))
		if len(issues) != 4 {
			t.Fatalf("issues = %+v, want 4", issues)
		}
	})

	t.Run("stored payload validation", func(t *testing.T) {
		if issues := ValidateStoredPayload(et, []byte(`{"fps":10,"platform":"windows"}`)); len(issues) != 0 {
			t.Fatalf("unexpected issues: %+v", issues)
		}
		if issues := ValidateStoredPayload(et, []byte(`{"fps":10,"platform":"windows","level":"gone"}`)); len(issues) != 0 {
			// level still exists in this schema.
			t.Fatalf("unexpected issues: %+v", issues)
		}
		if issues := ValidateStoredPayload(et, []byte(`null`)); len(issues) == 0 {
			t.Fatal("expected issue for null payload")
		}
	})
}

func TestCompare(t *testing.T) {
	const baseDoc = `{
		"events": {
			"fps": {
				"fields": {
					"fps": {"type":"number","required":true,"min":0,"max":1000},
					"platform": {"type":"string","required":true,"enum":["windows","macos"]},
					"level": {"type":"string","max_length":64},
					"count": {"type":"integer"},
					"flag": {"type":"boolean"}
				}
			},
			"legacy": {"fields": {}}
		}
	}`
	base := mustParse(t, baseDoc)

	decode := func(raw string) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("bad test document: %v", err)
		}
		return m
	}
	events := func(m map[string]any) map[string]any { return m["events"].(map[string]any) }
	fpsFields := func(m map[string]any) map[string]any {
		return events(m)["fps"].(map[string]any)["fields"].(map[string]any)
	}
	fld := func(m map[string]any, name string) map[string]any {
		return fpsFields(m)[name].(map[string]any)
	}

	findChange := func(cs ChangeSet, event, field, change string) *FieldChange {
		t.Helper()
		ev, ok := cs.Events[event]
		if !ok {
			t.Fatalf("missing event %s in %+v", event, cs.Events)
		}
		for i := range ev.Changes {
			if ev.Changes[i].Field == field && ev.Changes[i].Change == change {
				return &ev.Changes[i]
			}
		}
		t.Fatalf("missing change %s.%s in %+v", field, change, ev.Changes)
		return nil
	}

	cases := []struct {
		name        string
		mutate      func(m map[string]any)
		event       string
		change      string
		field       string
		fieldChange string
		breaking    bool
		fieldBreaks bool
	}{
		{"identical", func(m map[string]any) {}, "fps", ChangeCompatible, "", "", false, false},
		{"optional field added", func(m map[string]any) {
			fpsFields(m)["extra"] = map[string]any{"type": "string"}
		}, "fps", ChangeCompatible, "extra", "field_added", false, false},
		{"required field added", func(m map[string]any) {
			fpsFields(m)["extra"] = map[string]any{"type": "string", "required": true}
		}, "fps", ChangeBreaking, "extra", "field_added", true, true},
		{"field removed", func(m map[string]any) {
			delete(fpsFields(m), "level")
		}, "fps", ChangeBreaking, "level", "field_removed", true, true},
		{"required added to field", func(m map[string]any) {
			fld(m, "level")["required"] = true
		}, "fps", ChangeBreaking, "level", "required_added", true, true},
		{"required removed from field", func(m map[string]any) {
			fld(m, "fps")["required"] = false
		}, "fps", ChangeCompatible, "fps", "required_removed", false, false},
		{"integer widened to number", func(m map[string]any) {
			fld(m, "count")["type"] = "number"
		}, "fps", ChangeCompatible, "count", "type_changed", false, false},
		{"number narrowed to integer", func(m map[string]any) {
			fld(m, "fps")["type"] = "integer"
		}, "fps", ChangeBreaking, "fps", "type_changed", true, true},
		{"type changed string to boolean", func(m map[string]any) {
			fpsFields(m)["level"] = map[string]any{"type": "boolean"}
		}, "fps", ChangeBreaking, "level", "type_changed", true, true},
		{"min removed", func(m map[string]any) {
			delete(fld(m, "fps"), "min")
		}, "fps", ChangeCompatible, "fps", "min_removed", false, false},
		{"min loosened", func(m map[string]any) {
			fld(m, "fps")["min"] = -5
		}, "fps", ChangeCompatible, "fps", "min_loosened", false, false},
		{"min tightened", func(m map[string]any) {
			fld(m, "fps")["min"] = 30
		}, "fps", ChangeBreaking, "fps", "min_tightened", true, true},
		{"max loosened", func(m map[string]any) {
			fld(m, "fps")["max"] = 2000
		}, "fps", ChangeCompatible, "fps", "max_loosened", false, false},
		{"max tightened", func(m map[string]any) {
			fld(m, "fps")["max"] = 240
		}, "fps", ChangeBreaking, "fps", "max_tightened", true, true},
		{"max added", func(m map[string]any) {
			fld(m, "count")["max"] = 10
		}, "fps", ChangeBreaking, "count", "max_added", true, true},
		{"enum widened", func(m map[string]any) {
			fld(m, "platform")["enum"] = []any{"windows", "macos", "linux"}
		}, "fps", ChangeCompatible, "platform", "enum_widened", false, false},
		{"enum narrowed", func(m map[string]any) {
			fld(m, "platform")["enum"] = []any{"windows"}
		}, "fps", ChangeBreaking, "platform", "enum_narrowed", true, true},
		{"enum replaced", func(m map[string]any) {
			fld(m, "platform")["enum"] = []any{"windows", "linux"}
		}, "fps", ChangeBreaking, "platform", "enum_narrowed", true, true},
		{"enum removed", func(m map[string]any) {
			delete(fld(m, "platform"), "enum")
		}, "fps", ChangeCompatible, "platform", "enum_removed", false, false},
		{"enum added", func(m map[string]any) {
			fld(m, "level")["enum"] = []any{"a", "b"}
		}, "fps", ChangeBreaking, "level", "enum_added", true, true},
		{"max_length loosened", func(m map[string]any) {
			fld(m, "level")["max_length"] = 128
		}, "fps", ChangeCompatible, "level", "max_length_loosened", false, false},
		{"max_length tightened", func(m map[string]any) {
			fld(m, "level")["max_length"] = 32
		}, "fps", ChangeBreaking, "level", "max_length_tightened", true, true},
		{"min_length added", func(m map[string]any) {
			fld(m, "level")["min_length"] = 1
		}, "fps", ChangeBreaking, "level", "min_length_added", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := decode(baseDoc)
			tc.mutate(doc)
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			proposed := mustParse(t, string(raw))
			cs := Compare(base, proposed)
			ev := cs.Events[tc.event]
			if ev.Change != tc.change {
				t.Fatalf("event change = %q, want %q (%+v)", ev.Change, tc.change, ev.Changes)
			}
			if cs.Breaking != tc.breaking {
				t.Fatalf("breaking = %v, want %v", cs.Breaking, tc.breaking)
			}
			if ev.Changes == nil {
				t.Fatal("Changes must never be nil")
			}
			if tc.field != "" {
				fc := findChange(cs, tc.event, tc.field, tc.fieldChange)
				if fc.Breaking != tc.fieldBreaks {
					t.Fatalf("field breaking = %v, want %v", fc.Breaking, tc.fieldBreaks)
				}
			}
		})
	}

	t.Run("event added and removed", func(t *testing.T) {
		doc := decode(baseDoc)
		delete(events(doc), "legacy")
		events(doc)["fresh"] = map[string]any{"fields": map[string]any{}}
		raw, _ := json.Marshal(doc)
		proposed := mustParse(t, string(raw))
		cs := Compare(base, proposed)
		if cs.Events["fresh"].Change != ChangeAdded || cs.Events["fresh"].Changes == nil {
			t.Fatalf("fresh event change = %+v", cs.Events["fresh"])
		}
		if cs.Events["legacy"].Change != ChangeRemoved || cs.Events["legacy"].Changes == nil {
			t.Fatalf("legacy event change = %+v", cs.Events["legacy"])
		}
		if !cs.Breaking {
			t.Fatal("removing an event type must be breaking")
		}
	})

	t.Run("description, display name, and unit changes are not validation changes", func(t *testing.T) {
		doc := decode(baseDoc)
		fld(doc, "fps")["description"] = "New description"
		fld(doc, "fps")["unit"] = "frames/s"
		events(doc)["fps"].(map[string]any)["display_name"] = "Frame rate"
		raw, _ := json.Marshal(doc)
		cs := Compare(base, mustParse(t, string(raw)))
		ev := cs.Events["fps"]
		if ev.Change != ChangeCompatible || len(ev.Changes) != 0 || cs.Breaking {
			t.Fatalf("metadata-only change = %+v breaking=%v", ev, cs.Breaking)
		}
	})

	t.Run("nil old schema treats everything as added", func(t *testing.T) {
		cs := Compare(nil, base)
		if cs.Breaking || len(cs.Events) != 2 {
			t.Fatalf("Compare(nil, base) = %+v", cs)
		}
		for name, ev := range cs.Events {
			if ev.Change != ChangeAdded || ev.Changes == nil {
				t.Fatalf("event %s = %+v", name, ev)
			}
		}
	})
}
