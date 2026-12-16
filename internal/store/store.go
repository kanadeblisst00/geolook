package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
)

const (
	StateAudit        = "audit"
	StateTasks        = "tasks"
	StateBlueprint    = "blueprint"
	StateDistribution = "distribution"
	StateExpand       = "expand"
	StateFactcheck    = "factcheck"
	StatePublish      = "publish"
	StateTodos        = "todos"
	StateSite         = "site"
	StateLint         = "lint"

	RevisionGeo   = "geo"
	RevisionTasks = "tasks"
)

var BootstrapEnvKeys = map[string]bool{
	"DATABASE_URL":  true,
	"GEOLOOK_ROOT":  true,
	"GEOLOOK_WORK":  true,
	"GEOLOOK_HOST":  true,
	"GEOLOOK_PORT":  true,
	"GEOLOOK_TOKEN": true,
}

type ProjectSummary struct {
	Slug   string
	Name   string
	Site   string
	Market string
	Config map[string]any
	Audit  map[string]any
	Tasks  map[string]any
}

type DatedDoc struct {
	Date string
	Data map[string]any
}

type Store interface {
	Close() error
	Ping(ctx context.Context) error
	WithProjectLock(ctx context.Context, slug string, fn func(ctx context.Context) error) error
	Projects() ProjectStore
	States() StateStore
	Crawl() CrawlStore
	Samples() SampleStore
	Snapshots() SnapshotStore
	Jobs() JobStore
	Settings() SettingsStore
}

type ProjectStore interface {
	List(ctx context.Context) ([]map[string]any, error)
	ListSummaries(ctx context.Context) ([]ProjectSummary, error)
	Exists(ctx context.Context, slug string) (bool, error)
	GetConfig(ctx context.Context, slug string) (map[string]any, error)
	SaveConfig(ctx context.Context, slug string, cfg map[string]any) error
	ListRevisions(ctx context.Context, slug, kind string, limit int) ([]map[string]any, error)
}

type StateStore interface {
	GetState(ctx context.Context, slug, key string) (any, bool, error)
	SetState(ctx context.Context, slug, key string, val any) error
	SaveTasks(ctx context.Context, slug string, data map[string]any) error
}

type CrawlStore interface {
	ReplacePages(ctx context.Context, slug string, pages []map[string]any) error
	ListPages(ctx context.Context, slug string) ([]map[string]any, error)
}

type SampleStore interface {
	AppendSamples(ctx context.Context, slug, date string, rows []map[string]any) error
	ReplaceSamplesForDate(ctx context.Context, slug, date string, rows []map[string]any) error
	ListSampleDates(ctx context.Context, slug string) ([]string, error)
	ListSamplesByDate(ctx context.Context, slug, date string) ([]map[string]any, error)
	FindByKey(ctx context.Context, slug, sampleKey string) (date string, row map[string]any, found bool, err error)
	UpdateByKey(ctx context.Context, slug, sampleKey string, mutator func(row map[string]any) (deleteRow bool)) (targetDate string, found bool, err error)
}

type SnapshotStore interface {
	UpsertMetrics(ctx context.Context, slug, date string, data map[string]any) error
	GetMetrics(ctx context.Context, slug, date string) (map[string]any, bool, error)
	LatestMetrics(ctx context.Context, slug string) (string, map[string]any, bool, error)
	ListMetrics(ctx context.Context, slug string) ([]DatedDoc, error)
	SaveVerify(ctx context.Context, slug, stamp string, data map[string]any) error
	ListVerify(ctx context.Context, slug string) ([]DatedDoc, error)
	LatestVerify(ctx context.Context, slug string) (string, map[string]any, bool, error)
	UpsertAuditHistory(ctx context.Context, slug, date string, data map[string]any) error
	ListAuditHistory(ctx context.Context, slug string) ([]DatedDoc, error)
}

type JobStore interface {
	UpsertJob(ctx context.Context, job map[string]any) error
	GetJob(ctx context.Context, id string) (map[string]any, bool, error)
	RecentJobs(ctx context.Context, slug string, limit int) ([]map[string]any, error)
	ListRunningJobs(ctx context.Context) ([]map[string]any, error)
}

type SettingsStore interface {
	List(ctx context.Context) (map[string]string, error)
	SeedIfEmpty(ctx context.Context, initial map[string]string) (seeded bool, err error)
	SetBatch(ctx context.Context, updates map[string]string) error
}

var (
	defaultMu    sync.RWMutex
	defaultStore Store
)

func Default() Store {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultStore
}

func MustDefault() Store {
	s := Default()
	if s == nil {
		panic("store: PostgreSQL storage is not initialized")
	}
	return s
}

func SetDefault(s Store) Store {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	prev := defaultStore
	defaultStore = s
	return prev
}

// ParseEnvFile parses key=value pairs from a .env file without modifying os.Environ.
func ParseEnvFile(path string) map[string]string {
	out := make(map[string]string)
	if strings.TrimSpace(path) == "" {
		return out
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export"))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		v = strings.Trim(v, "'\"")
		if k == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// SyncSettings seeds app_settings from envPath when empty (excluding bootstrap keys)
// and exports stored settings into process env if not already set.
func SyncSettings(ctx context.Context, st Store, envPath string) error {
	if st == nil {
		return fmt.Errorf("store is nil")
	}
	rawEnv := ParseEnvFile(envPath)
	filtered := make(map[string]string, len(rawEnv))
	for k, v := range rawEnv {
		if BootstrapEnvKeys[k] || strings.HasPrefix(k, "GEOLOOK_") || strings.TrimSpace(v) == "" {
			continue
		}
		filtered[k] = v
	}
	if _, err := st.Settings().SeedIfEmpty(ctx, filtered); err != nil {
		return err
	}
	vals, err := st.Settings().List(ctx)
	if err != nil {
		return err
	}
	for k, v := range vals {
		if BootstrapEnvKeys[k] || strings.HasPrefix(k, "GEOLOOK_") || v == "" {
			continue
		}
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
	return nil
}

// SampleKey returns the canonical deduplication key for a sample row.
func SampleKey(r map[string]any) string {
	parts := make([]string, 5)
	for i, k := range []string{"date", "platform", "question_id", "round", "sample_mode"} {
		if v, exists := r[k]; exists && v != nil {
			parts[i] = fmt.Sprintf("%v", v)
		}
	}
	return strings.Join(parts, "|")
}

// CloneJSON performs a JSON round-trip copy so numeric types remain float64 and callers cannot mutate stored maps.
func CloneJSON[T any](v T) (T, error) {
	var zero T
	b, err := json.Marshal(v)
	if err != nil {
		return zero, err
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		return zero, err
	}
	return out, nil
}
