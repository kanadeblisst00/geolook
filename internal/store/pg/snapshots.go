package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/jackc/pgx/v5"
)

type snapshotStore struct {
	s *Store
}

func (sn *snapshotStore) UpsertMetrics(ctx context.Context, slug, date string, data map[string]any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = sn.s.pool.Exec(ctx, `
		INSERT INTO daily_metrics (project_slug, metric_date, question_count, sample_count, payload, generated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (project_slug, metric_date) DO UPDATE SET
			question_count = EXCLUDED.question_count,
			sample_count = EXCLUDED.sample_count,
			payload = EXCLUDED.payload,
			generated_at = now()
	`, slug, date, intField(data, "question_count"), intField(data, "sample_count"), payload)
	return err
}

func (sn *snapshotStore) GetMetrics(ctx context.Context, slug, date string) (map[string]any, bool, error) {
	var raw []byte
	err := sn.s.pool.QueryRow(ctx,
		`SELECT payload FROM daily_metrics WHERE project_slug = $1 AND metric_date = $2`,
		slug, date,
	).Scan(&raw)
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

func (sn *snapshotStore) LatestMetrics(ctx context.Context, slug string) (string, map[string]any, bool, error) {
	var date string
	var raw []byte
	err := sn.s.pool.QueryRow(ctx, `
		SELECT metric_date, payload FROM daily_metrics
		WHERE project_slug = $1
		ORDER BY metric_date DESC
		LIMIT 1
	`, slug).Scan(&date, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	m, err := decodeMap(raw)
	if err != nil {
		return "", nil, false, err
	}
	return date, m, true, nil
}

func (sn *snapshotStore) ListMetrics(ctx context.Context, slug string) ([]store.DatedDoc, error) {
	rows, err := sn.s.pool.Query(ctx, `
		SELECT metric_date, payload FROM daily_metrics
		WHERE project_slug = $1
		ORDER BY metric_date ASC
	`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]store.DatedDoc, 0)
	for rows.Next() {
		var d string
		var raw []byte
		if err := rows.Scan(&d, &raw); err != nil {
			return nil, err
		}
		m, err := decodeMap(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, store.DatedDoc{Date: d, Data: m})
	}
	return out, rows.Err()
}

func (sn *snapshotStore) SaveVerify(ctx context.Context, slug, stamp string, data map[string]any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = sn.s.pool.Exec(ctx, `
		INSERT INTO verify_records (project_slug, stamp, payload, created_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (project_slug, stamp) DO UPDATE SET
			payload = EXCLUDED.payload
	`, slug, stamp, payload)
	return err
}

func (sn *snapshotStore) ListVerify(ctx context.Context, slug string) ([]store.DatedDoc, error) {
	rows, err := sn.s.pool.Query(ctx, `
		SELECT stamp, payload FROM verify_records
		WHERE project_slug = $1
		ORDER BY stamp ASC
	`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]store.DatedDoc, 0)
	for rows.Next() {
		var d string
		var raw []byte
		if err := rows.Scan(&d, &raw); err != nil {
			return nil, err
		}
		m, err := decodeMap(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, store.DatedDoc{Date: d, Data: m})
	}
	return out, rows.Err()
}

func (sn *snapshotStore) LatestVerify(ctx context.Context, slug string) (string, map[string]any, bool, error) {
	var stamp string
	var raw []byte
	err := sn.s.pool.QueryRow(ctx, `
		SELECT stamp, payload FROM verify_records
		WHERE project_slug = $1
		ORDER BY stamp DESC
		LIMIT 1
	`, slug).Scan(&stamp, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	m, err := decodeMap(raw)
	if err != nil {
		return "", nil, false, err
	}
	return stamp, m, true, nil
}

func (sn *snapshotStore) UpsertAuditHistory(ctx context.Context, slug, date string, data map[string]any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = sn.s.pool.Exec(ctx, `
		INSERT INTO audit_history (project_slug, audit_date, payload, created_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (project_slug, audit_date) DO UPDATE SET
			payload = EXCLUDED.payload
	`, slug, date, payload)
	return err
}

func (sn *snapshotStore) ListAuditHistory(ctx context.Context, slug string) ([]store.DatedDoc, error) {
	rows, err := sn.s.pool.Query(ctx, `
		SELECT audit_date, payload FROM audit_history
		WHERE project_slug = $1
		ORDER BY audit_date ASC
	`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]store.DatedDoc, 0)
	for rows.Next() {
		var d string
		var raw []byte
		if err := rows.Scan(&d, &raw); err != nil {
			return nil, err
		}
		m, err := decodeMap(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, store.DatedDoc{Date: d, Data: m})
	}
	return out, rows.Err()
}
