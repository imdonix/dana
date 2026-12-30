package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/imdonix/dana/internal/auth"
	"github.com/imdonix/dana/internal/schema"
	"github.com/imdonix/dana/internal/timeutil"
)

// Application statuses.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// DashboardInfo is the non-secret dashboard metadata attached to an App.
type DashboardInfo struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Path      string `json:"path"`
	UpdatedAt string `json:"updated_at"`
}

// App is an analytics application.
type App struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	PublicKey      string         `json:"public_key"`
	Status         string         `json:"status"`
	SchemaRevision int            `json:"schema_revision"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
	Dashboard      *DashboardInfo `json:"dashboard"`
}

const appSelect = `SELECT a.id, a.name, a.public_key, a.status, a.schema_revision,
	a.created_at, a.updated_at, d.id, d.version, d.updated_at
	FROM apps a LEFT JOIN dashboards d ON d.app_id = a.id`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanApp(row rowScanner) (*App, error) {
	var a App
	var dID, dUpdated sql.NullString
	var dVersion sql.NullInt64
	err := row.Scan(&a.ID, &a.Name, &a.PublicKey, &a.Status, &a.SchemaRevision,
		&a.CreatedAt, &a.UpdatedAt, &dID, &dVersion, &dUpdated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan app: %w", err)
	}
	if dID.Valid {
		id := dID.String
		a.Dashboard = &DashboardInfo{
			ID:        id,
			Version:   int(dVersion.Int64),
			Path:      "/d/" + id,
			UpdatedAt: dUpdated.String,
		}
	}
	return &a, nil
}

// CreateApp inserts a new application with a generated public key.
func (s *Store) CreateApp(ctx context.Context, name string) (*App, error) {
	id, err := auth.NewID("app_", 10)
	if err != nil {
		return nil, fmt.Errorf("generate app id: %w", err)
	}
	key, err := auth.NewSecret("dpk_", 24)
	if err != nil {
		return nil, fmt.Errorf("generate public key: %w", err)
	}
	now := timeutil.Format(time.Now())
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO apps (id, name, public_key, status, schema_revision, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 0, ?, ?)`,
		id, name, key, StatusActive, now, now); err != nil {
		return nil, fmt.Errorf("insert app: %w", err)
	}
	return &App{
		ID:             id,
		Name:           name,
		PublicKey:      key,
		Status:         StatusActive,
		SchemaRevision: 0,
		CreatedAt:      now,
		UpdatedAt:      now,
	}, nil
}

// ListApps returns all applications ordered by creation time.
func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, appSelect+` ORDER BY a.created_at, a.id`)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	defer rows.Close()
	apps := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		apps = append(apps, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	return apps, nil
}

// GetApp returns an application by ID.
func (s *Store) GetApp(ctx context.Context, id string) (*App, error) {
	return scanApp(s.db.QueryRowContext(ctx, appSelect+` WHERE a.id = ?`, id))
}

// GetAppByPublicKey returns an application by its ingestion public key.
func (s *Store) GetAppByPublicKey(ctx context.Context, publicKey string) (*App, error) {
	return scanApp(s.db.QueryRowContext(ctx, appSelect+` WHERE a.public_key = ?`, publicKey))
}

// UpdateApp changes an application's name and/or status.
func (s *Store) UpdateApp(ctx context.Context, id string, name, status *string) (*App, error) {
	var nameArg, statusArg any
	if name != nil {
		nameArg = *name
	}
	if status != nil {
		statusArg = *status
	}
	now := timeutil.Format(time.Now())
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update app: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE apps SET name = COALESCE(?, name), status = COALESCE(?, status), updated_at = ? WHERE id = ?`,
		nameArg, statusArg, now, id)
	if err != nil {
		return nil, fmt.Errorf("update app: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("update app: %w", err)
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update app: %w", err)
	}
	return s.GetApp(ctx, id)
}

// RotatePublicKey replaces an application's ingestion public key.
func (s *Store) RotatePublicKey(ctx context.Context, id string) (*App, error) {
	key, err := auth.NewSecret("dpk_", 24)
	if err != nil {
		return nil, fmt.Errorf("generate public key: %w", err)
	}
	now := timeutil.Format(time.Now())
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin rotate public key: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE apps SET public_key = ?, updated_at = ? WHERE id = ?`, key, now, id)
	if err != nil {
		return nil, fmt.Errorf("rotate public key: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("rotate public key: %w", err)
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rotate public key: %w", err)
	}
	return s.GetApp(ctx, id)
}

// GetCurrentSchema returns the active schema and revision for an application.
// A newly created application has revision 0 and a nil schema.
func (s *Store) GetCurrentSchema(ctx context.Context, appID string) (*schema.Schema, int, error) {
	var rev int
	if err := s.db.QueryRowContext(ctx, `SELECT schema_revision FROM apps WHERE id = ?`, appID).Scan(&rev); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, fmt.Errorf("load schema revision: %w", err)
	}
	if rev == 0 {
		return nil, 0, nil
	}
	sc, err := loadSchemaRevision(ctx, s.db, appID, rev)
	if err != nil {
		return nil, 0, err
	}
	return sc, rev, nil
}

func loadSchemaRevision(ctx context.Context, q queryer, appID string, revision int) (*schema.Schema, error) {
	var raw string
	err := q.QueryRowContext(ctx,
		`SELECT schema_json FROM schema_revisions WHERE app_id = ? AND revision = ?`, appID, revision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load schema revision %d: %w", revision, err)
	}
	var sc schema.Schema
	if err := json.Unmarshal([]byte(raw), &sc); err != nil {
		return nil, fmt.Errorf("decode schema revision %d: %w", revision, err)
	}
	return &sc, nil
}
