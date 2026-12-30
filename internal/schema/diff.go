package schema

import (
	"fmt"
	"sort"
)

// Event change classifications.
const (
	ChangeAdded      = "added"
	ChangeCompatible = "compatible"
	ChangeBreaking   = "breaking"
	ChangeRemoved    = "removed"
)

// FieldChange describes one validation-relevant difference for a field.
type FieldChange struct {
	Field    string `json:"field"`
	Change   string `json:"change"`
	Breaking bool   `json:"breaking"`
	Detail   string `json:"detail"`
}

// EventChange groups all field changes for one event type.
type EventChange struct {
	Change  string        `json:"change"`
	Changes []FieldChange `json:"changes"`
}

// ChangeSet is the pure compatibility comparison of two schemas.
type ChangeSet struct {
	Breaking bool                   `json:"breaking"`
	Events   map[string]EventChange `json:"events"`
}

// EventPreview adds data-retention consequences to an EventChange.
type EventPreview struct {
	Change       string        `json:"change"`
	Changes      []FieldChange `json:"changes"`
	EventsKept   int           `json:"events_kept"`
	EventsPurged int           `json:"events_purged"`
}

// SchemaPreview is returned before and after applying a schema revision.
type SchemaPreview struct {
	BaseRevision int                     `json:"base_revision"`
	NextRevision int                     `json:"next_revision"`
	Breaking     bool                    `json:"breaking"`
	Events       map[string]EventPreview `json:"events"`
	EventsKept   int                     `json:"events_kept"`
	EventsPurged int                     `json:"events_purged"`
}

// Compare classifies the change from old to proposed. A nil old schema means revision 0.
// A change is breaking when some payload accepted by the old schema is rejected or
// purged by the proposed schema, or when an event type disappears.
func Compare(old, proposed *Schema) ChangeSet {
	cs := ChangeSet{Events: make(map[string]EventChange)}
	names := make(map[string]struct{})
	if old != nil {
		for name := range old.Events {
			names[name] = struct{}{}
		}
	}
	for name := range proposed.Events {
		names[name] = struct{}{}
	}

	for _, name := range sortedKeys(names) {
		var oldEvent EventType
		var hasOld bool
		if old != nil {
			oldEvent, hasOld = old.Events[name]
		}
		newEvent, hasNew := proposed.Events[name]

		switch {
		case !hasOld && hasNew:
			cs.Events[name] = EventChange{Change: ChangeAdded, Changes: []FieldChange{}}
		case hasOld && !hasNew:
			cs.Events[name] = EventChange{Change: ChangeRemoved, Changes: []FieldChange{}}
			cs.Breaking = true
		default:
			changes := compareEvent(oldEvent, newEvent)
			change := ChangeCompatible
			breaking := false
			for _, c := range changes {
				if c.Breaking {
					breaking = true
					break
				}
			}
			if breaking {
				change = ChangeBreaking
				cs.Breaking = true
			}
			cs.Events[name] = EventChange{Change: change, Changes: changes}
		}
	}
	return cs
}

func compareEvent(oldEvent, newEvent EventType) []FieldChange {
	changes := []FieldChange{}
	names := make(map[string]struct{})
	for name := range oldEvent.Fields {
		names[name] = struct{}{}
	}
	for name := range newEvent.Fields {
		names[name] = struct{}{}
	}
	fieldNames := make([]string, 0, len(names))
	for name := range names {
		fieldNames = append(fieldNames, name)
	}
	sort.Strings(fieldNames)

	for _, name := range fieldNames {
		of, hasOld := oldEvent.Fields[name]
		nf, hasNew := newEvent.Fields[name]
		switch {
		case !hasOld && hasNew:
			breaking := nf.Required
			detail := "optional field added"
			if breaking {
				detail = "required field added"
			}
			changes = append(changes, FieldChange{Field: name, Change: "field_added", Breaking: breaking, Detail: detail})
		case hasOld && !hasNew:
			changes = append(changes, FieldChange{Field: name, Change: "field_removed", Breaking: true, Detail: "field removed; payloads containing it are rejected"})
		default:
			changes = append(changes, compareField(name, of, nf)...)
		}
	}
	return changes
}

func compareField(name string, of, nf Field) []FieldChange {
	changes := []FieldChange{}
	add := func(change string, breaking bool, detail string) {
		changes = append(changes, FieldChange{Field: name, Change: change, Breaking: breaking, Detail: detail})
	}

	switch {
	case !of.Required && nf.Required:
		add("required_added", true, "field became required")
	case of.Required && !nf.Required:
		add("required_removed", false, "field became optional")
	}

	if of.Type != nf.Type {
		switch {
		case of.Type == TypeInteger && nf.Type == TypeNumber:
			add("type_changed", false, "integer widened to number; existing integer values remain valid")
		default:
			add("type_changed", true, fmt.Sprintf("type changed from %s to %s", of.Type, nf.Type))
		}
	}

	if of.IsNumeric() && nf.IsNumeric() {
		compareNumericBounds(of, nf, add)
	}
	if of.Type == TypeString && nf.Type == TypeString {
		compareEnum(of, nf, add)
		compareStringLengthBounds(of, nf, add)
	}
	return changes
}

func compareNumericBounds(of, nf Field, add func(change string, breaking bool, detail string)) {
	switch {
	case of.Min == nil && nf.Min != nil:
		add("min_added", true, fmt.Sprintf("lower bound %s added", formatNumber(*nf.Min)))
	case of.Min != nil && nf.Min == nil:
		add("min_removed", false, "lower bound removed")
	case of.Min != nil && nf.Min != nil && *nf.Min > *of.Min:
		add("min_tightened", true, fmt.Sprintf("lower bound raised from %s to %s", formatNumber(*of.Min), formatNumber(*nf.Min)))
	case of.Min != nil && nf.Min != nil && *nf.Min < *of.Min:
		add("min_loosened", false, fmt.Sprintf("lower bound lowered from %s to %s", formatNumber(*of.Min), formatNumber(*nf.Min)))
	}

	switch {
	case of.Max == nil && nf.Max != nil:
		add("max_added", true, fmt.Sprintf("upper bound %s added", formatNumber(*nf.Max)))
	case of.Max != nil && nf.Max == nil:
		add("max_removed", false, "upper bound removed")
	case of.Max != nil && nf.Max != nil && *nf.Max < *of.Max:
		add("max_tightened", true, fmt.Sprintf("upper bound lowered from %s to %s", formatNumber(*of.Max), formatNumber(*nf.Max)))
	case of.Max != nil && nf.Max != nil && *nf.Max > *of.Max:
		add("max_loosened", false, fmt.Sprintf("upper bound raised from %s to %s", formatNumber(*of.Max), formatNumber(*nf.Max)))
	}
}

func compareEnum(of, nf Field, add func(change string, breaking bool, detail string)) {
	switch {
	case of.Enum == nil && nf.Enum == nil:
		return
	case of.Enum == nil && nf.Enum != nil:
		add("enum_added", true, fmt.Sprintf("allowed values restricted to %d choices", len(nf.Enum)))
	case of.Enum != nil && nf.Enum == nil:
		add("enum_removed", false, "allowed value restriction removed")
	case of.Enum != nil && nf.Enum != nil:
		oldSet := make(map[string]struct{}, len(of.Enum))
		for _, v := range of.Enum {
			oldSet[v] = struct{}{}
		}
		newSet := make(map[string]struct{}, len(nf.Enum))
		for _, v := range nf.Enum {
			newSet[v] = struct{}{}
		}
		removed, added := 0, 0
		for v := range oldSet {
			if _, ok := newSet[v]; !ok {
				removed++
			}
		}
		for v := range newSet {
			if _, ok := oldSet[v]; !ok {
				added++
			}
		}
		switch {
		case removed > 0:
			add("enum_narrowed", true, fmt.Sprintf("allowed values narrowed (%d removed, %d added)", removed, added))
		case added > 0:
			add("enum_widened", false, fmt.Sprintf("allowed values widened (%d added)", added))
		}
	}
}

func compareStringLengthBounds(of, nf Field, add func(change string, breaking bool, detail string)) {
	switch {
	case of.MinLength == nil && nf.MinLength != nil:
		add("min_length_added", true, fmt.Sprintf("minimum length %d added", *nf.MinLength))
	case of.MinLength != nil && nf.MinLength == nil:
		add("min_length_removed", false, "minimum length removed")
	case of.MinLength != nil && nf.MinLength != nil && *nf.MinLength > *of.MinLength:
		add("min_length_tightened", true, fmt.Sprintf("minimum length raised from %d to %d", *of.MinLength, *nf.MinLength))
	case of.MinLength != nil && nf.MinLength != nil && *nf.MinLength < *of.MinLength:
		add("min_length_loosened", false, fmt.Sprintf("minimum length lowered from %d to %d", *of.MinLength, *nf.MinLength))
	}

	switch {
	case of.MaxLength == nil && nf.MaxLength != nil:
		add("max_length_added", true, fmt.Sprintf("maximum length %d added", *nf.MaxLength))
	case of.MaxLength != nil && nf.MaxLength == nil:
		add("max_length_removed", false, "maximum length removed")
	case of.MaxLength != nil && nf.MaxLength != nil && *nf.MaxLength < *of.MaxLength:
		add("max_length_tightened", true, fmt.Sprintf("maximum length lowered from %d to %d", *of.MaxLength, *nf.MaxLength))
	case of.MaxLength != nil && nf.MaxLength != nil && *nf.MaxLength > *of.MaxLength:
		add("max_length_loosened", false, fmt.Sprintf("maximum length raised from %d to %d", *of.MaxLength, *nf.MaxLength))
	}
}
