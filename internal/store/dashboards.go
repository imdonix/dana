package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/imdonix/dana/internal/auth"
	"github.com/imdonix/dana/internal/timeutil"
)

// Dashboard is the non-secret metadata of a published dashboard.
type Dashboard struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Path      string `json:"path"`
	UpdatedAt string `json:"updated_at"`
}

// DashboardPublishResult includes the raw read token when one was created or rotated.
type DashboardPublishResult struct {
	Dashboard Dashboard
	Token     string
	Created   bool
}

// PublishDashboard creates or updates an application's single dashboard.
// The raw read token is returned only when the dashboard is first created or
// when rotateToken is true.
func (s *Store) PublishDashboard(ctx context.Context, appID, html string, rotateToken bool) (*DashboardPublishResult, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin publish dashboard: %w", err)
	}
	defer tx.Rollback()

	if err := requireAppTx(ctx, tx, appID); err != nil {
		return nil, err
	}

	now := timeutil.Format(time.Now())
	var existingID, currentHash string
	var currentVersion int
	err = tx.QueryRowContext(ctx,
		`SELECT id, version, read_token_hash FROM dashboards WHERE app_id = ?`, appID).
		Scan(&existingID, &currentVersion, &currentHash)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		id, err := auth.NewID("dsh_", 12)
		if err != nil {
			return nil, fmt.Errorf("generate dashboard id: %w", err)
		}
		token, err := auth.NewSecret("drd_", 32)
		if err != nil {
			return nil, fmt.Errorf("generate read token: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO dashboards (app_id, id, html, version, read_token_hash, created_at, updated_at)
			 VALUES (?, ?, ?, 1, ?, ?, ?)`,
			appID, id, html, auth.Hash(token), now, now); err != nil {
			return nil, fmt.Errorf("insert dashboard: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit dashboard: %w", err)
		}
		return &DashboardPublishResult{
			Dashboard: Dashboard{ID: id, Version: 1, Path: "/d/" + id, UpdatedAt: now},
			Token:     token,
			Created:   true,
		}, nil

	case err != nil:
		return nil, fmt.Errorf("load dashboard: %w", err)
	}

	nextVersion := currentVersion + 1
	newHash := currentHash
	token := ""
	if rotateToken {
		token, err = auth.NewSecret("drd_", 32)
		if err != nil {
			return nil, fmt.Errorf("generate read token: %w", err)
		}
		newHash = auth.Hash(token)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE dashboards SET html = ?, version = ?, read_token_hash = ?, updated_at = ? WHERE app_id = ?`,
		html, nextVersion, newHash, now, appID); err != nil {
		return nil, fmt.Errorf("update dashboard: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit dashboard: %w", err)
	}
	return &DashboardPublishResult{
		Dashboard: Dashboard{ID: existingID, Version: nextVersion, Path: "/d/" + existingID, UpdatedAt: now},
		Token:     token,
		Created:   false,
	}, nil
}

// RotateDashboardToken replaces the dashboard read token and returns the new raw token.
func (s *Store) RotateDashboardToken(ctx context.Context, appID string) (*DashboardPublishResult, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin rotate dashboard token: %w", err)
	}
	defer tx.Rollback()

	var id string
	var version int
	err = tx.QueryRowContext(ctx, `SELECT id, version FROM dashboards WHERE app_id = ?`, appID).Scan(&id, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load dashboard: %w", err)
	}
	token, err := auth.NewSecret("drd_", 32)
	if err != nil {
		return nil, fmt.Errorf("generate read token: %w", err)
	}
	now := timeutil.Format(time.Now())
	if _, err := tx.ExecContext(ctx,
		`UPDATE dashboards SET read_token_hash = ?, updated_at = ? WHERE app_id = ?`,
		auth.Hash(token), now, appID); err != nil {
		return nil, fmt.Errorf("update read token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rotate dashboard token: %w", err)
	}
	return &DashboardPublishResult{
		Dashboard: Dashboard{ID: id, Version: version, Path: "/d/" + id, UpdatedAt: now},
		Token:     token,
	}, nil
}

// GetDashboardHTML returns the current HTML document for a dashboard ID.
func (s *Store) GetDashboardHTML(ctx context.Context, dashboardID string) (string, error) {
	var html string
	err := s.db.QueryRowContext(ctx, `SELECT html FROM dashboards WHERE id = ?`, dashboardID).Scan(&html)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("load dashboard html: %w", err)
	}
	return html, nil
}

// DashboardExists verifies that a dashboard ID exists without loading its HTML.
func (s *Store) DashboardExists(ctx context.Context, dashboardID string) error {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM dashboards WHERE id = ?`, dashboardID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check dashboard: %w", err)
	}
	return nil
}

// GetAppByReadTokenHash resolves a dashboard read token hash to its application.
func (s *Store) GetAppByReadTokenHash(ctx context.Context, tokenHash string) (*App, error) {
	return scanApp(s.db.QueryRowContext(ctx, appSelect+` WHERE d.read_token_hash = ?`, tokenHash))
}

func requireAppTx(ctx context.Context, tx *sql.Tx, appID string) error {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM apps WHERE id = ?`, appID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check app: %w", err)
	}
	return nil
}
