package pg

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type crawlStore struct {
	s *Store
}

func (c *crawlStore) ReplacePages(ctx context.Context, slug string, pages []map[string]any) error {
	tx, err := c.s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM crawl_pages WHERE project_slug = $1`, slug); err != nil {
		return err
	}
	if len(pages) > 0 {
		batch := &pgx.Batch{}
		for i, page := range pages {
			raw, err := json.Marshal(page)
			if err != nil {
				return err
			}
			batch.Queue(`
				INSERT INTO crawl_pages (project_slug, seq, url, status, payload, crawled_at)
				VALUES ($1, $2, $3, $4, $5, now())
			`, slug, i, strField(page, "url"), intField(page, "status"), raw)
		}
		br := tx.SendBatch(ctx, batch)
		for range pages {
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

func (c *crawlStore) ListPages(ctx context.Context, slug string) ([]map[string]any, error) {
	rows, err := c.s.pool.Query(ctx, `
		SELECT payload FROM crawl_pages
		WHERE project_slug = $1
		ORDER BY seq ASC, id ASC
	`, slug)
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
