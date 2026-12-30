package store

import (
	"context"
	"fmt"
	"strings"
)

// DeleteEvents permanently removes up to the given event IDs of one event type
// from an application. IDs belonging to another application or event type are
// ignored. It returns the number of rows actually deleted.
func (s *Store) DeleteEvents(ctx context.Context, appID, eventType string, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+2)
	args = append(args, appID, eventType)
	for _, id := range ids {
		args = append(args, id)
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM events WHERE app_id = ? AND type = ? AND id IN (`+placeholders+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("delete events: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete events: %w", err)
	}
	return deleted, nil
}
