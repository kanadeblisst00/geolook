package deliverables

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestDeliverablesPlansAndProbeOnlyMetrics(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()

	_ = st.Projects().SaveConfig(ctx, "dlv", map[string]any{
		"slug":   "dlv",
		"market": "cn",
		"brand":  map[string]any{"name": "X", "site": "https://x.com", "industry": "SaaS"},
		"questions": []any{
			map[string]any{"id": "q001", "group": "推荐", "market": "cn", "text": "X 推荐？"},
		},
	})
	_ = st.States().SetState(ctx, "dlv", store.StateAudit, map[string]any{
		"has_site": true, "page_count": 1, "avg_score": 60.0,
		"site":       map[string]any{"has_llms_txt": false, "has_robots": true, "has_sitemap": true},
		"top_issues": []any{map[string]any{"code": "NO_SCHEMA", "title": "无结构化数据", "count": 1}},
		"pages":      []any{},
	})
	_ = st.Snapshots().UpsertMetrics(ctx, "dlv", "2026-12-15", map[string]any{
		"platforms": map[string]any{
			"deepseek": map[string]any{
				"market": "cn", "label": "DeepSeek", "samples": 0,
				"mention_rate": nil, "own_domain_cite_rate": nil,
				"probe": map[string]any{"samples": 2, "recognized_rate": 0.5},
			},
		},
	})
	_ = st.States().SaveTasks(ctx, "dlv", map[string]any{
		"tasks": []any{
			map[string]any{
				"id": "T-001", "priority": "P0", "category": "页面技术",
				"title": "补齐结构化数据", "why": "缺少 JSON-LD", "how": "geolook generate --asset jsonld",
				"owner": "开发", "effort": "S", "status": "open",
				"acceptance": map[string]any{"type": "auto", "desc": "含 JSON-LD"},
			},
		},
		"summary": map[string]any{"total": 1, "by_priority": map[string]any{"P0": 1, "P1": 0, "P2": 0}},
	})

	opt := OptimizationPlan("dlv")
	if !strings.Contains(opt, "优化方案") || !strings.Contains(opt, "无 llms.txt") {
		t.Fatalf("unexpected OptimizationPlan:\n%s", opt)
	}
	exe := ExecutionPlan("dlv")
	if !strings.Contains(exe, "执行方案") || !strings.Contains(exe, "T-001") {
		t.Fatalf("unexpected ExecutionPlan:\n%s", exe)
	}

	outDir := Run("dlv")
	for _, name := range []string{"2-GEO优化方案.html", "3-GEO执行方案.html"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("missing deliverable %s: %v", name, err)
		}
	}
}
