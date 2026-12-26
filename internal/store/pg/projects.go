package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/jackc/pgx/v5"
)

type projectStore struct {
	s *Store
}

func (p *projectStore) List(ctx context.Context) ([]map[string]any, error) {
	rows, err := p.s.pool.Query(ctx, `SELECT config FROM projects ORDER BY slug ASC`)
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

func (p *projectStore) ListSummaries(ctx context.Context) ([]store.ProjectSummary, error) {
	rows, err := p.s.pool.Query(ctx, `
		SELECT p.slug, p.name, p.site, p.market, p.config, sa.payload, st.payload
		FROM projects p
		LEFT JOIN project_states sa ON sa.project_slug = p.slug AND sa.state_key = $1
		LEFT JOIN project_states st ON st.project_slug = p.slug AND st.state_key = $2
		ORDER BY p.slug ASC
	`, store.StateAudit, store.StateTasks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]store.ProjectSummary, 0)
	for rows.Next() {
		var item store.ProjectSummary
		var cfgRaw, audRaw, taskRaw []byte
		if err := rows.Scan(&item.Slug, &item.Name, &item.Site, &item.Market, &cfgRaw, &audRaw, &taskRaw); err != nil {
			return nil, err
		}
		var err2 error
		if item.Config, err2 = decodeMap(cfgRaw); err2 != nil {
			return nil, err2
		}
		if len(audRaw) > 0 {
			if item.Audit, err2 = decodeMap(audRaw); err2 != nil {
				return nil, err2
			}
		} else {
			item.Audit = map[string]any{}
		}
		if len(taskRaw) > 0 {
			if item.Tasks, err2 = decodeMap(taskRaw); err2 != nil {
				return nil, err2
			}
		} else {
			item.Tasks = map[string]any{}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (p *projectStore) Exists(ctx context.Context, slug string) (bool, error) {
	var ok bool
	err := p.s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE slug = $1)`, slug).Scan(&ok)
	return ok, err
}

func (p *projectStore) GetConfig(ctx context.Context, slug string) (map[string]any, error) {
	var raw []byte
	err := p.s.pool.QueryRow(ctx, `SELECT config FROM projects WHERE slug = $1`, slug).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeMap(raw)
}

func (p *projectStore) SaveConfig(ctx context.Context, slug string, cfg map[string]any) error {
	if cfg == nil {
		cfg = map[string]any{}
	}
	payload, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	brand, _ := cfg["brand"].(map[string]any)
	name := strField(brand, "name")
	if name == "" {
		name = slug
	}
	site := strField(brand, "site")
	market := strField(cfg, "market")
	if market == "" {
		market = "cn"
	}

	tx, err := p.s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevRaw []byte
	err = tx.QueryRow(ctx, `SELECT config FROM projects WHERE slug = $1 FOR UPDATE`, slug).Scan(&prevRaw)
	if err == nil && len(prevRaw) > 0 {
		if _, err := tx.Exec(ctx,
			`INSERT INTO project_revisions (project_slug, kind, payload) VALUES ($1, $2, $3)`,
			slug, store.RevisionGeo, prevRaw,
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
		`, slug, store.RevisionGeo); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO projects (slug, name, site, market, config, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, now(), now())
		ON CONFLICT (slug) DO UPDATE SET
			name = EXCLUDED.name,
			site = EXCLUDED.site,
			market = EXCLUDED.market,
			config = EXCLUDED.config,
			updated_at = now()
	`, slug, name, site, market, payload); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *projectStore) ListRevisions(ctx context.Context, slug, kind string, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := p.s.pool.Query(ctx, `
		SELECT payload FROM project_revisions
		WHERE project_slug = $1 AND kind = $2
		ORDER BY id DESC
		LIMIT $3
	`, slug, kind, limit)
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
