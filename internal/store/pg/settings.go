package pg

import (
	"context"
	"sort"
)

type settingsStore struct {
	s *Store
}

func (st *settingsStore) List(ctx context.Context) (map[string]string, error) {
	rows, err := st.s.pool.Query(ctx, `SELECT key, value FROM app_settings ORDER BY key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (st *settingsStore) SeedIfEmpty(ctx context.Context, initial map[string]string) (bool, error) {
	tx, err := st.s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('geolook:settings_seed', 0))`); err != nil {
		return false, err
	}
	var cnt int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM app_settings`).Scan(&cnt); err != nil {
		return false, err
	}
	if cnt > 0 || len(initial) == 0 {
		return false, tx.Commit(ctx)
	}
	keys := make([]string, 0, len(initial))
	for k := range initial {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := initial[k]
		if v == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO app_settings (key, value, updated_at)
			VALUES ($1, $2, now())
			ON CONFLICT (key) DO NOTHING
		`, k, v); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (st *settingsStore) SetBatch(ctx context.Context, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := st.s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	keys := make([]string, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := updates[k]
		if v == "" {
			if _, err := tx.Exec(ctx, `DELETE FROM app_settings WHERE key = $1`, k); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at)
				VALUES ($1, $2, now())
				ON CONFLICT (key) DO UPDATE SET
					value = EXCLUDED.value,
					updated_at = now()
			`, k, v); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}
