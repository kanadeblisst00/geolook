CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS projects (
    slug TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    site TEXT NOT NULL DEFAULT '',
    market TEXT NOT NULL DEFAULT 'cn',
    config JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS project_revisions (
    id BIGSERIAL PRIMARY KEY,
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_project_revisions_lookup
    ON project_revisions (project_slug, kind, id DESC);

CREATE TABLE IF NOT EXISTS project_states (
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    state_key TEXT NOT NULL,
    payload JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_slug, state_key)
);

CREATE TABLE IF NOT EXISTS crawl_pages (
    id BIGSERIAL PRIMARY KEY,
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    seq INT NOT NULL,
    url TEXT NOT NULL DEFAULT '',
    status INT NOT NULL DEFAULT 0,
    payload JSONB NOT NULL,
    crawled_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_crawl_pages_project_seq
    ON crawl_pages (project_slug, seq);

CREATE TABLE IF NOT EXISTS samples (
    id BIGSERIAL PRIMARY KEY,
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    sample_date TEXT NOT NULL,
    sample_key TEXT NOT NULL,
    platform TEXT NOT NULL DEFAULT '',
    question_id TEXT NOT NULL DEFAULT '',
    ok BOOLEAN NOT NULL DEFAULT false,
    needs_review BOOLEAN NOT NULL DEFAULT false,
    manual_override BOOLEAN NOT NULL DEFAULT false,
    evidence_level TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_samples_project_date_id
    ON samples (project_slug, sample_date, id);
CREATE INDEX IF NOT EXISTS idx_samples_project_key_id
    ON samples (project_slug, sample_key, id);

CREATE TABLE IF NOT EXISTS daily_metrics (
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    metric_date TEXT NOT NULL,
    question_count INT NOT NULL DEFAULT 0,
    sample_count INT NOT NULL DEFAULT 0,
    payload JSONB NOT NULL,
    generated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_slug, metric_date)
);

CREATE TABLE IF NOT EXISTS verify_records (
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    stamp TEXT NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_slug, stamp)
);

CREATE TABLE IF NOT EXISTS audit_history (
    project_slug TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
    audit_date TEXT NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_slug, audit_date)
);

CREATE TABLE IF NOT EXISTS jobs (
    id TEXT PRIMARY KEY,
    project_slug TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    pid INT NOT NULL DEFAULT 0,
    payload JSONB NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_jobs_slug_updated
    ON jobs (project_slug, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_jobs_status
    ON jobs (status);

CREATE TABLE IF NOT EXISTS app_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
