package tasks

import (
	"context"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestFromMetricsAndProbeSkip(t *testing.T) {
	cfg := map[string]any{
		"brand":   map[string]any{"name": "X", "site": "https://x.com"},
		"market":  "cn",
		"targets": map[string]any{"mention_rate": 0.3, "own_domain_cite_rate": 0.1},
	}
	plat := func(mention, cite any) map[string]any {
		samples := 0
		if mention != nil {
			samples = 3
		}
		return map[string]any{
			"market": "cn", "label": "P", "samples": samples,
			"mention_rate": mention, "own_domain_cite_rate": cite,
		}
	}

	mAllNone := map[string]any{"platforms": map[string]any{"deepseek": plat(nil, nil)}}
	if out := FromMetrics(mAllNone, cfg, NewSeq()); len(out) != 0 {
		t.Fatalf("expected no tasks when all nil, got %d", len(out))
	}

	mLow := map[string]any{"platforms": map[string]any{
		"deepseek": plat(0.0, 0.0),
		"kimi":     plat(nil, nil),
	}}
	out := FromMetrics(mLow, cfg, NewSeq())
	if len(out) != 2 {
		t.Fatalf("expected 2 metric tasks, got %d", len(out))
	}
	if RiskOf(map[string]any{"acceptance": map[string]any{"check": "site.no_ai_bot_block"}}) != "high" {
		t.Fatal("expected high risk for ai bot block check")
	}
	if RiskOf(map[string]any{"acceptance": map[string]any{"check": "site.has_llms_txt"}}) != "low" {
		t.Fatal("expected low risk for llms.txt check")
	}
}

func TestBuildNoPythonCommandAndSetStatus(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()

	_ = st.Projects().SaveConfig(ctx, "demo", map[string]any{
		"slug":   "demo",
		"market": "cn",
		"brand":  map[string]any{"name": "测试品牌", "site": "https://demo.example.com"},
	})
	_ = st.States().SetState(ctx, "demo", store.StateAudit, map[string]any{
		"has_site":    true,
		"page_count":  1,
		"avg_score":   40.0,
		"site":        map[string]any{"has_llms_txt": false, "has_robots": true, "has_sitemap": true},
		"pages":       []any{map[string]any{"url": "https://demo.example.com/", "status": 200, "score": 40.0, "issues": []any{"NO_SCHEMA"}, "jsonld_types": []any{}}},
		"top_issues":  []any{},
		"page_scores": []any{},
	})

	data := Build("demo")
	list := TasksSlice(data)
	if len(list) == 0 {
		t.Fatal("expected generated tasks")
	}
	for _, tk := range list {
		action := geolib.Str(tk, "action")
		if strings.Contains(action, "geo.py") {
			t.Fatalf("task still references geo.py: %s", action)
		}
	}

	firstID := geolib.Str(list[0], "id")
	updated, err := SetStatus("demo", firstID, "done", "已上线")
	if err != nil {
		t.Fatal(err)
	}
	if geolib.Str(updated, "status") != "done" {
		t.Fatalf("unexpected updated task status: %#v", updated)
	}
	ev, _ := updated["evidence"].([]any)
	if len(ev) == 0 {
		t.Fatalf("expected evidence entry on SetStatus: %#v", updated)
	}
}
