package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/imdonix/dana/internal/auth"
	"github.com/imdonix/dana/internal/schema"
	"github.com/imdonix/dana/internal/timeutil"
)

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// IngestEvent is one event in an ingestion batch.
type IngestEvent struct {
	ID         string          `json:"id,omitempty"`
	Type       string          `json:"type"`
	DeviceID   string          `json:"device_id"`
	OccurredAt string          `json:"occurred_at,omitempty"`
	Data       json.RawMessage `json:"data"`
}

// IngestRequest is the public ingestion batch envelope.
type IngestRequest struct {
	Events []IngestEvent `json:"events"`
}

// IngestResult is the per-event outcome, in input order.
type IngestResult struct {
	Index     int    `json:"index"`
	Status    string `json:"status"`
	EventID   string `json:"event_id,omitempty"`
	Duplicate bool   `json:"duplicate,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	Details   any    `json:"details,omitempty"`
}

// IngestResponse is returned for every valid batch envelope.
type IngestResponse struct {
	SchemaRevision int            `json:"schema_revision"`
	Accepted       int            `json:"accepted"`
	Rejected       int            `json:"rejected"`
	Results        []IngestResult `json:"results"`
}

// IngestOptions holds per-request time window settings.
type IngestOptions struct {
	MaxFutureSkew time.Duration
	MaxEventAge   time.Duration
}

// Ingest validates a batch against the current schema, stores accepted events,
// and returns per-event outcomes. Validation and insertion are serialized as one
// write transaction.
func (s *Store) Ingest(ctx context.Context, appID string, events []IngestEvent, now time.Time, opts IngestOptions) (*IngestResponse, error) {
	now = now.UTC()
	receivedAt := timeutil.Format(now)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin ingest: %w", err)
	}
	defer tx.Rollback()

	var currentRev int
	err = tx.QueryRowContext(ctx, `SELECT schema_revision FROM apps WHERE id = ?`, appID).Scan(&currentRev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load app revision: %w", err)
	}
	if currentRev == 0 {
		return nil, ErrSchemaNotPublished
	}
	currentSchema, err := loadSchemaRevision(ctx, tx, appID, currentRev)
	if err != nil {
		return nil, err
	}

	response := &IngestResponse{
		SchemaRevision: currentRev,
		Results:        make([]IngestResult, 0, len(events)),
	}

	for i, ev := range events {
		res := IngestResult{Index: i}
		reject := func(code, message string, details any) {
			res.Status = "rejected"
			res.Code = code
			res.Message = message
			res.Details = details
			response.Rejected++
			response.Results = append(response.Results, res)
		}

		eventType := strings.TrimSpace(ev.Type)
		if eventType == "" {
			reject("invalid_event", "type is required", map[string]any{"field": "type"})
			continue
		}
		et, exists := currentSchema.Events[eventType]
		if !exists {
			previous, err := previousEventTypes(ctx, tx, appID, currentRev, eventType)
			if err != nil {
				return nil, err
			}
			if len(previous) > 0 {
				reject("event_type_removed", "this event type was removed from the current schema", map[string]any{"current_revision": currentRev})
			} else {
				reject("unknown_event_type", "event type is not defined by the current schema", map[string]any{"current_revision": currentRev})
			}
			continue
		}

		deviceID, ok := normalizeDeviceID(ev.DeviceID)
		if !ok {
			reject("invalid_device_id", "device_id must be a non-empty string of at most 128 characters without control characters", map[string]any{"field": "device_id"})
			continue
		}

		if ev.ID != "" && !idempotencyKeyPattern.MatchString(ev.ID) {
			reject("invalid_event_id", "event id must match ^[A-Za-z0-9_.:-]{1,128}$", map[string]any{"field": "id"})
			continue
		}

		occurredAt := now
		if ev.OccurredAt != "" {
			parsed, err := timeutil.Parse(ev.OccurredAt)
			if err != nil {
				reject("invalid_occurred_at", "occurred_at must be an RFC3339 timestamp", map[string]any{"field": "occurred_at"})
				continue
			}
			occurredAt = parsed.UTC()
		}
		if occurredAt.After(now.Add(opts.MaxFutureSkew)) {
			reject("occurred_at_in_future", "occurred_at is too far in the future", map[string]any{"field": "occurred_at"})
			continue
		}
		if opts.MaxEventAge > 0 && occurredAt.Before(now.Add(-opts.MaxEventAge)) {
			reject("occurred_at_too_old", "occurred_at is older than the accepted event age limit", map[string]any{"field": "occurred_at"})
			continue
		}

		dataMap, ok := decodeDataObject(ev.Data)
		if !ok {
			reject("invalid_event", "data is required and must be a JSON object", map[string]any{"field": "data"})
			continue
		}

		normalized, issues := et.ValidateData(dataMap)
		if len(issues) > 0 {
			previous, err := previousEventTypes(ctx, tx, appID, currentRev, eventType)
			if err != nil {
				return nil, err
			}
			matchesOld := false
			for _, oldEvent := range previous {
				if _, oldIssues := oldEvent.ValidateData(dataMap); len(oldIssues) == 0 {
					matchesOld = true
					break
				}
			}
			details := map[string]any{"current_revision": currentRev, "issues": issues}
			if matchesOld {
				details["hint"] = "This payload matches an older schema revision. Update the client to the current schema."
				reject("schema_outdated", "event matches an older schema revision and is no longer accepted", details)
			} else {
				reject("schema_violation", "event data does not satisfy the current schema", details)
			}
			continue
		}

		if ev.ID != "" {
			var existingID string
			err := tx.QueryRowContext(ctx,
				`SELECT id FROM events WHERE app_id = ? AND idempotency_key = ?`, appID, ev.ID).Scan(&existingID)
			switch {
			case err == nil:
				res.Status = "accepted"
				res.EventID = existingID
				res.Duplicate = true
				response.Accepted++
				response.Results = append(response.Results, res)
				continue
			case !errors.Is(err, sql.ErrNoRows):
				return nil, fmt.Errorf("check idempotency key: %w", err)
			}
		}

		eventID, err := auth.NewID("evt_", 16)
		if err != nil {
			return nil, fmt.Errorf("generate event id: %w", err)
		}
		payload, err := json.Marshal(normalized)
		if err != nil {
			return nil, fmt.Errorf("encode event payload: %w", err)
		}
		var idemArg any
		if ev.ID != "" {
			idemArg = ev.ID
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO events (id, app_id, type, device_id, occurred_at, received_at, schema_revision, idempotency_key, payload_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			eventID, appID, eventType, deviceID, timeutil.Format(occurredAt), receivedAt, currentRev, idemArg, string(payload)); err != nil {
			return nil, fmt.Errorf("insert event: %w", err)
		}

		res.Status = "accepted"
		res.EventID = eventID
		response.Accepted++
		response.Results = append(response.Results, res)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit ingest: %w", err)
	}
	return response, nil
}

func normalizeDeviceID(raw string) (string, bool) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", false
	}
	if utf8.RuneCountInString(id) > 128 {
		return "", false
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return id, true
}

func decodeDataObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &data); err != nil || data == nil {
		return nil, false
	}
	return data, true
}

// previousEventTypes returns definitions of eventType from revisions older than
// currentRev, newest first.
func previousEventTypes(ctx context.Context, q queryer, appID string, currentRev int, eventType string) ([]schema.EventType, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT schema_json FROM schema_revisions WHERE app_id = ? AND revision < ? ORDER BY revision DESC`,
		appID, currentRev)
	if err != nil {
		return nil, fmt.Errorf("load previous schemas: %w", err)
	}
	defer rows.Close()
	var result []schema.EventType
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan previous schema: %w", err)
		}
		var sc schema.Schema
		if err := json.Unmarshal([]byte(raw), &sc); err != nil {
			return nil, fmt.Errorf("decode previous schema: %w", err)
		}
		if et, ok := sc.Events[eventType]; ok {
			result = append(result, et)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load previous schemas: %w", err)
	}
	return result, nil
}
