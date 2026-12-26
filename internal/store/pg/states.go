package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/jackc/pgx/v5"
)

type stateStore struct {
	s *Store
}

func (st *stateStore) GetState(ctx context.Context, slug, key string) (any, bool, error) {
	var raw []byte
	err := st.s.pool.QueryRow(ctx,
		`SELECT payload FROM project_states WHERE project_slug = $1 AND state_key = $2`,
		slug, key,
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	v, err := decodeAny(raw)
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

func (st *stateStore) SetState(ctx context.Context, slug, key string, val any) error {
	payload, err := json.Marshal(val)
	if err != nil {
		return err
	}
	_, err = st.s.pool.Exec(ctx, `
		INSERT INTO project_states (project_slug, state_key, payload, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (project_slug, state_key) DO UPDATE SET
			payload = EXCLUDED.payload,
			updated_at = now()
	`, slug, key, payload)
	return err
}

func (st *stateStore) SaveTasks(ctx context.Context, slug string, data map[string]any) error {
	if data == nil {
		data = map[string]any{"tasks": []any{}}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	tx, err := st.s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevRaw []byte
	err = tx.QueryRow(ctx,
		`SELECT payload FROM project_states WHERE project_slug = $1 AND state_key = $2 FOR UPDATE`,
		slug, store.StateTasks,
	).Scan(&prevRaw)
	if err == nil && len(prevRaw) > 0 {
		if _, err := tx.Exec(ctx,
			`INSERT INTO project_revisions (project_slug, kind, payload) VALUES ($1, $2, $3)`,
			slug, store.RevisionTasks, prevRaw,
		); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM project_revisions
			WHERE id IN (
				SELECT id FROM project_revisions
				WHERE project_slug = $1 AND kind = $2
				ORDER BY id DESC
				OFFSET 10
			)
		`, slug, store.RevisionTasks); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO project_states (project_slug, state_key, payload, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (project_slug, state_key) DO UPDATE SET
			payload = EXCLUDED.payload,
			updated_at = now()
	`, slug, store.StateTasks, payload); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
