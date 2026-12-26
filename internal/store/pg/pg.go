package pg

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool *pgxpool.Pool
}

type projectLockCtxKey struct{}

func Open(ctx context.Context, dsn string, maxConns int32) (*Store, error) {
	return openWithSchema(ctx, dsn, "", maxConns)
}

func OpenWithSchema(ctx context.Context, dsn, schema string, maxConns int32) (*Store, error) {
	return openWithSchema(ctx, dsn, schema, maxConns)
}

func openWithSchema(ctx context.Context, dsn, schema string, maxConns int32) (*Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("DATABASE_URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	if schema != "" {
		if cfg.ConnConfig.RuntimeParams == nil {
			cfg.ConnConfig.RuntimeParams = make(map[string]string)
		}
		cfg.ConnConfig.RuntimeParams["search_path"] = schema
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect PostgreSQL: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() error {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

func (s *Store) WithProjectLock(ctx context.Context, slug string, fn func(ctx context.Context) error) error {
	held, _ := ctx.Value(projectLockCtxKey{}).(map[string]bool)
	if held != nil && held[slug] {
		return fn(ctx)
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	lockKey := "geolook:project:" + slug
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, lockKey)
	}()

	nextHeld := make(map[string]bool, len(held)+1)
	for k, v := range held {
		nextHeld[k] = v
	}
	nextHeld[slug] = true
	nextCtx := context.WithValue(ctx, projectLockCtxKey{}, nextHeld)
	return fn(nextCtx)
}

func (s *Store) Projects() store.ProjectStore   { return &projectStore{s: s} }
func (s *Store) States() store.StateStore       { return &stateStore{s: s} }
func (s *Store) Crawl() store.CrawlStore        { return &crawlStore{s: s} }
func (s *Store) Samples() store.SampleStore     { return &sampleStore{s: s} }
func (s *Store) Snapshots() store.SnapshotStore { return &snapshotStore{s: s} }
func (s *Store) Jobs() store.JobStore           { return &jobStore{s: s} }
func (s *Store) Settings() store.SettingsStore  { return &settingsStore{s: s} }

func (s *Store) TableCounts(ctx context.Context) (map[string]int64, error) {
	tables := []string{
		"projects", "project_revisions", "project_states",
		"crawl_pages", "samples", "daily_metrics",
		"verify_records", "audit_history", "jobs", "app_settings",
	}
	out := make(map[string]int64, len(tables))
	for _, tbl := range tables {
		var cnt int64
		q := fmt.Sprintf("SELECT COUNT(*) FROM %s", pgx.Identifier{tbl}.Sanitize())
		if err := s.pool.QueryRow(ctx, q).Scan(&cnt); err != nil {
			return nil, err
		}
		out[tbl] = cnt
	}
	return out, nil
}

func decodeMap(raw []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func decodeAny(raw []byte) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func strField(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprintf("%v", v))
}

func intField(m map[string]any, k string) int {
	if m == nil {
		return 0
	}
	switch v := m[k].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

func boolField(m map[string]any, k string) bool {
	if m == nil {
		return false
	}
	b, _ := m[k].(bool)
	return b
}
