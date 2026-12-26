package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/jackc/pgx/v5"
)

type sampleStore struct {
	s *Store
}

func sampleColumns(date string, r map[string]any) (sampleDate, sampleKey, platform, qid string, okVal, needsRev, manOver bool, evLevel string, payload []byte, err error) {
	sampleDate = date
	if sampleDate == "" {
		sampleDate = strField(r, "date")
	}
	if r != nil && strField(r, "date") == "" && sampleDate != "" {
		cp := make(map[string]any, len(r)+1)
		for k, v := range r {
			cp[k] = v
		}
		cp["date"] = sampleDate
		r = cp
	}
	sampleKey = store.SampleKey(r)
	platform = strField(r, "platform")
	qid = strField(r, "question_id")
	okVal = boolField(r, "ok")
	needsRev = boolField(r, "needs_review")
	manOver = boolField(r, "manual_override")
	evLevel = strField(r, "evidence_level")
	payload, err = json.Marshal(r)
	return
}

func (ss *sampleStore) AppendSamples(ctx context.Context, slug, date string, rows []map[string]any) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := ss.s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &pgx.Batch{}
	for _, r := range rows {
		sd, sk, plat, qid, okV, nr, mo, ev, raw, err := sampleColumns(date, r)
		if err != nil {
			return err
		}
		batch.Queue(`
			INSERT INTO samples (
				project_slug, sample_date, sample_key, platform, question_id,
				ok, needs_review, manual_override, evidence_level, payload, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now(), now())
		`, slug, sd, sk, plat, qid, okV, nr, mo, ev, raw)
	}
	br := tx.SendBatch(ctx, batch)
	for range rows {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return err
		}
	}
	if err := br.Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (ss *sampleStore) ReplaceSamplesForDate(ctx context.Context, slug, date string, rows []map[string]any) error {
	tx, err := ss.s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM samples WHERE project_slug = $1 AND sample_date = $2`, slug, date); err != nil {
		return err
	}
	if len(rows) > 0 {
		batch := &pgx.Batch{}
		for _, r := range rows {
			sd, sk, plat, qid, okV, nr, mo, ev, raw, err := sampleColumns(date, r)
			if err != nil {
				return err
			}
			batch.Queue(`
				INSERT INTO samples (
					project_slug, sample_date, sample_key, platform, question_id,
					ok, needs_review, manual_override, evidence_level, payload, created_at, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now(), now())
			`, slug, sd, sk, plat, qid, okV, nr, mo, ev, raw)
		}
		br := tx.SendBatch(ctx, batch)
		for range rows {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return err
			}
		}
		if err := br.Close(); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (ss *sampleStore) ListSampleDates(ctx context.Context, slug string) ([]string, error) {
	rows, err := ss.s.pool.Query(ctx, `
		SELECT DISTINCT sample_date FROM samples
		WHERE project_slug = $1
		ORDER BY sample_date ASC
	`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (ss *sampleStore) ListSamplesByDate(ctx context.Context, slug, date string) ([]map[string]any, error) {
	rows, err := ss.s.pool.Query(ctx, `
		SELECT payload FROM samples
		WHERE project_slug = $1 AND sample_date = $2
		ORDER BY id ASC
	`, slug, date)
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

func (ss *sampleStore) FindByKey(ctx context.Context, slug, sampleKey string) (string, map[string]any, bool, error) {
	var date string
	var raw []byte
	err := ss.s.pool.QueryRow(ctx, `
		SELECT sample_date, payload FROM samples
		WHERE project_slug = $1 AND sample_key = $2
		ORDER BY id DESC
		LIMIT 1
	`, slug, sampleKey).Scan(&date, &raw)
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

func (ss *sampleStore) UpdateByKey(ctx context.Context, slug, sampleKey string, mutator func(row map[string]any) (deleteRow bool)) (string, bool, error) {
	tx, err := ss.s.pool.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id int64
	var date string
	var raw []byte
	err = tx.QueryRow(ctx, `
		SELECT id, sample_date, payload FROM samples
		WHERE project_slug = $1 AND sample_key = $2
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE
	`, slug, sampleKey).Scan(&id, &date, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	row, err := decodeMap(raw)
	if err != nil {
		return "", false, err
	}
	deleteRow := mutator(row)
	if deleteRow {
		if _, err := tx.Exec(ctx, `DELETE FROM samples WHERE project_slug = $1 AND sample_key = $2`, slug, sampleKey); err != nil {
			return "", false, err
		}
	} else {
		_, _, _, _, okV, nr, mo, ev, newRaw, err := sampleColumns(date, row)
		if err != nil {
			return "", false, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE samples SET
				ok = $1,
				needs_review = $2,
				manual_override = $3,
				evidence_level = $4,
				payload = $5,
				updated_at = now()
			WHERE id = $6
		`, okV, nr, mo, ev, newRaw, id); err != nil {
			return "", false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, err
	}
	return date, true, nil
}
