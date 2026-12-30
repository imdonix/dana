package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/imdonix/dana/internal/schema"
	"github.com/imdonix/dana/internal/timeutil"
)

// RevisionConflictError reports that a schema update used a stale base_revision.
type RevisionConflictError struct {
	CurrentRevision int
}

func (e *RevisionConflictError) Error() string {
	return fmt.Sprintf("schema revision conflict: current revision is %d", e.CurrentRevision)
}

// BreakingChangeError reports that applying a schema requires allow_breaking=true.
type BreakingChangeError struct {
	Preview schema.SchemaPreview
}

func (e *BreakingChangeError) Error() string {
	return "schema contains breaking changes; resubmit with allow_breaking=true to apply and purge nonconforming events"
}

// SchemaApplyResult is returned after a schema revision has been applied.
type SchemaApplyResult struct {
	Revision     int                            `json:"revision"`
	Breaking     bool                           `json:"breaking"`
	Schema       *schema.Schema                 `json:"schema"`
	Events       map[string]schema.EventPreview `json:"events"`
	EventsKept   int                            `json:"events_kept"`
	EventsPurged int                            `json:"events_purged"`
}

// PreviewSchema computes the compatibility diff and data purge/keep counts
// without modifying anything.
func (s *Store) PreviewSchema(ctx context.Context, appID string, baseRevision int, proposed *schema.Schema) (*schema.SchemaPreview, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin schema preview: %w", err)
	}
	defer tx.Rollback()

	current, rev, err := currentSchemaInTx(ctx, tx, appID)
	if err != nil {
		return nil, err
	}
	if rev != baseRevision {
		return nil, &RevisionConflictError{CurrentRevision: rev}
	}
	changes := schema.Compare(current, proposed)
	preview, _, err := buildPreview(ctx, tx, appID, rev, rev+1, changes, proposed)
	if err != nil {
		return nil, err
	}
	return preview, nil
}

// ApplySchema atomically installs a new schema revision and purges every existing
// event that does not validate against the new schema. A breaking change requires
// allowBreaking=true.
func (s *Store) ApplySchema(ctx context.Context, appID string, baseRevision int, proposed *schema.Schema, allowBreaking bool) (*SchemaApplyResult, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin schema apply: %w", err)
	}
	defer tx.Rollback()

	current, rev, err := currentSchemaInTx(ctx, tx, appID)
	if err != nil {
		return nil, err
	}
	if rev != baseRevision {
		return nil, &RevisionConflictError{CurrentRevision: rev}
	}

	changes := schema.Compare(current, proposed)
	preview, purgeIDs, err := buildPreview(ctx, tx, appID, rev, rev+1, changes, proposed)
	if err != nil {
		return nil, err
	}
	if preview.Breaking && !allowBreaking {
		return nil, &BreakingChangeError{Preview: *preview}
	}

	now := timeutil.Format(time.Now())
	normalized := proposed.Normalize()
	schemaJSON, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	previewJSON, err := json.Marshal(preview)
	if err != nil {
		return nil, fmt.Errorf("encode schema preview: %w", err)
	}
	breaking := 0
	if preview.Breaking {
		breaking = 1
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_revisions (app_id, revision, schema_json, preview_json, breaking, events_kept, events_purged, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		appID, rev+1, string(schemaJSON), string(previewJSON), breaking, preview.EventsKept, preview.EventsPurged, now); err != nil {
		return nil, fmt.Errorf("insert schema revision: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE apps SET schema_revision = ?, updated_at = ? WHERE id = ?`, rev+1, now, appID); err != nil {
		return nil, fmt.Errorf("update app schema revision: %w", err)
	}
	if len(purgeIDs) > 0 {
		del, err := tx.PrepareContext(ctx, `DELETE FROM events WHERE id = ? AND app_id = ?`)
		if err != nil {
			return nil, fmt.Errorf("prepare purge: %w", err)
		}
		defer del.Close()
		for _, id := range purgeIDs {
			if _, err := del.ExecContext(ctx, id, appID); err != nil {
				return nil, fmt.Errorf("purge event %s: %w", id, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit schema apply: %w", err)
	}

	if preview.Events == nil {
		preview.Events = map[string]schema.EventPreview{}
	}
	return &SchemaApplyResult{
		Revision:     rev + 1,
		Breaking:     preview.Breaking,
		Schema:       normalized,
		Events:       preview.Events,
		EventsKept:   preview.EventsKept,
		EventsPurged: preview.EventsPurged,
	}, nil
}

func currentSchemaInTx(ctx context.Context, q queryer, appID string) (*schema.Schema, int, error) {
	var rev int
	err := q.QueryRowContext(ctx, `SELECT schema_revision FROM apps WHERE id = ?`, appID).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("load schema revision: %w", err)
	}
	if rev == 0 {
		return nil, 0, nil
	}
	sc, err := loadSchemaRevision(ctx, q, appID, rev)
	if err != nil {
		return nil, 0, err
	}
	return sc, rev, nil
}

// buildPreview scans every event of the application and classifies it as kept or
// purged under proposed. It returns the IDs that must be deleted on apply.
func buildPreview(ctx context.Context, q queryer, appID string, baseRev, nextRev int, changes schema.ChangeSet, proposed *schema.Schema) (*schema.SchemaPreview, []string, error) {
	preview := &schema.SchemaPreview{
		BaseRevision: baseRev,
		NextRevision: nextRev,
		Breaking:     changes.Breaking,
		Events:       make(map[string]schema.EventPreview, len(changes.Events)),
	}
	for name, ec := range changes.Events {
		fieldChanges := ec.Changes
		if fieldChanges == nil {
			fieldChanges = []schema.FieldChange{}
		}
		preview.Events[name] = schema.EventPreview{Change: ec.Change, Changes: fieldChanges}
	}

	rows, err := q.QueryContext(ctx, `SELECT id, type, payload_json FROM events WHERE app_id = ?`, appID)
	if err != nil {
		return nil, nil, fmt.Errorf("scan events: %w", err)
	}
	defer rows.Close()

	var purgeIDs []string
	for rows.Next() {
		var id, eventType, payload string
		if err := rows.Scan(&id, &eventType, &payload); err != nil {
			return nil, nil, fmt.Errorf("scan event: %w", err)
		}
		ev, ok := preview.Events[eventType]
		if !ok {
			// An event type that is neither in the current schema nor the proposed schema
			// cannot be validated and is therefore removed.
			ev = schema.EventPreview{Change: schema.ChangeRemoved, Changes: []schema.FieldChange{}}
			preview.Breaking = true
		}
		keep := false
		if et, exists := proposed.Events[eventType]; exists {
			keep = len(schema.ValidateStoredPayload(et, []byte(payload))) == 0
		}
		if keep {
			ev.EventsKept++
			preview.EventsKept++
		} else {
			ev.EventsPurged++
			preview.EventsPurged++
			purgeIDs = append(purgeIDs, id)
		}
		preview.Events[eventType] = ev
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("scan events: %w", err)
	}
	return preview, purgeIDs, nil
}
