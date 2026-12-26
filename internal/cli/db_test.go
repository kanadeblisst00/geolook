package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestDBImportExportAndSubcommands(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()

	srcWork := t.TempDir()
	srcJobs := t.TempDir()
	pdir := filepath.Join(srcWork, "demo")
	_ = geolib.WriteJSON(filepath.Join(pdir, "geo.json"), map[string]any{
		"slug":   "demo",
		"market": "cn",
		"brand":  map[string]any{"name": "DemoBrand", "site": "https://demo.example"},
	})
	_ = geolib.WriteJSON(filepath.Join(pdir, "audit.json"), map[string]any{"avg_score": 88.0, "page_count": 2})
	_ = geolib.WriteJSON(filepath.Join(pdir, "tasks.json"), map[string]any{"tasks": []any{map[string]any{"id": "T-001", "status": "done"}}})
	_ = geolib.WriteJSONL(filepath.Join(pdir, "evidence", "pages.jsonl"), []map[string]any{
		{"url": "https://demo.example/", "status": 200},
	})
	_ = geolib.WriteJSONL(filepath.Join(pdir, "samples", "2026-07-01.jsonl"), []map[string]any{
		{"date": "2026-07-01", "platform": "deepseek", "question_id": "q001", "round": 1, "sample_mode": "api", "ok": true},
	})
	_ = geolib.WriteJSON(filepath.Join(pdir, "metrics", "2026-07-01.json"), map[string]any{"date": "2026-07-01", "question_count": 1, "sample_count": 1})
	_ = geolib.WriteJSON(filepath.Join(pdir, "verify", "2026-07-01-120000.json"), map[string]any{"verified_at": "2026-07-01T12:00:00"})
	_ = geolib.WriteJSON(filepath.Join(pdir, "history", "audit-2026-07-01.json"), map[string]any{"date": "2026-07-01", "avg_score": 88.0})
	_ = geolib.WriteJSON(filepath.Join(srcJobs, "job001.json"), map[string]any{"id": "job001", "slug": "demo", "action": "audit", "status": "done"})

	origStdout := geolib.Stdout
	origStderr := geolib.Stderr
	var outBuf, errBuf bytes.Buffer
	geolib.Stdout = &outBuf
	geolib.Stderr = &errBuf
	defer func() {
		geolib.Stdout = origStdout
		geolib.Stderr = origStderr
	}()

	if rc := Run([]string{"db", "import", "--from-work", srcWork, "--from-jobs", srcJobs}); rc != 0 {
		t.Fatalf("db import failed rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "项目 1") || !strings.Contains(outBuf.String(), "样本 1") {
		t.Fatalf("unexpected import output: %s", outBuf.String())
	}

	// Idempotent re-import
	stats, err := ImportWorkDir(ctx, st, srcWork, srcJobs)
	if err != nil || stats.Projects != 1 || stats.Samples != 1 || stats.Jobs != 1 {
		t.Fatalf("unexpected idempotent import stats: %+v err=%v", stats, err)
	}

	outWork := t.TempDir()
	outJobs := t.TempDir()
	outBuf.Reset()
	if rc := Run([]string{"db", "export", "--to-work", outWork, "--to-jobs", outJobs}); rc != 0 {
		t.Fatalf("db export failed rc=%d stderr=%s", rc, errBuf.String())
	}
	expCfg := geolib.ReadJSON(filepath.Join(outWork, "demo", "geo.json"), nil).(map[string]any)
	if geolib.Str(geolib.MapVal(expCfg, "brand"), "name") != "DemoBrand" {
		t.Fatalf("exported geo.json mismatch: %#v", expCfg)
	}
	expAud := geolib.ReadJSON(filepath.Join(outWork, "demo", "audit.json"), nil).(map[string]any)
	if expAud["avg_score"].(float64) != 88.0 {
		t.Fatalf("exported audit.json mismatch: %#v", expAud)
	}
	expRows := geolib.ReadJSONL(filepath.Join(outWork, "demo", "samples", "2026-07-01.jsonl"))
	if len(expRows) != 1 || store.SampleKey(expRows[0]) == "" {
		t.Fatalf("exported samples mismatch: %#v", expRows)
	}

	outBuf.Reset()
	if rc := Run([]string{"db", "status"}); rc != 0 {
		t.Fatalf("db status failed rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "projects") {
		t.Fatalf("unexpected db status output: %s", outBuf.String())
	}
}
