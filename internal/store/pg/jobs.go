package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

type jobStore struct {
	s *Store
}

func (j *jobStore) UpsertJob(ctx context.Context, job map[string]any) error {
	payload, err := json.Marshal(job)
	if err != nil {
		return err
	}
	_, err = j.s.pool.Exec(ctx, `
		INSERT INTO jobs (id, project_slug, action, status, pid, payload, started_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now(), now())
		ON CONFLICT (id) DO UPDATE SET
			project_slug = EXCLUDED.project_slug,
			action = EXCLUDED.action,
			status = EXCLUDED.status,
			pid = EXCLUDED.pid,
			payload = EXCLUDED.payload,
			updated_at = now()
	`, strField(job, "id"), strField(job, "slug"), strField(job, "action"), strField(job, "status"), intField(job, "pid"), payload)
	return err
}

func (j *jobStore) GetJob(ctx context.Context, id string) (map[string]any, bool, error) {
	var raw []byte
	err := j.s.pool.QueryRow(ctx, `SELECT payload FROM jobs WHERE id = $1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m, err := decodeMap(raw)
	if err != nil {
		return nil, false, err
	}
	return m, true, nil
}

func (j *jobStore) RecentJobs(ctx context.Context, slug string, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 12
	}
	var (
		rows pgx.Rows
		err  error
	)
	if slug != "" {
		rows, err = j.s.pool.Query(ctx, `
			SELECT payload FROM jobs
			WHERE project_slug = $1
			ORDER BY updated_at DESC, started_at DESC
			LIMIT $2
		`, slug, limit)
	} else {
		rows, err = j.s.pool.Query(ctx, `
			SELECT payload FROM jobs
			ORDER BY updated_at DESC, started_at DESC
			LIMIT $1
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		m, err := decodeMap(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (j *jobStore) ListRunningJobs(ctx context.Context) ([]map[string]any, error) {
	rows, err := j.s.pool.Query(ctx, `
		SELECT payload FROM jobs
		WHERE status = 'running'
		ORDER BY started_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		m, err := decodeMap(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
