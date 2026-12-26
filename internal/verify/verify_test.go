package verify

import (
	"math"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/tasks"
)

func platMap(market string, mention, cite any) map[string]any {
	samples := 0
	if mention != nil {
		samples = 3
	}
	return map[string]any{
		"market": market, "label": "X", "samples": samples,
		"mention_rate": mention, "top1_rate": mention, "top3_rate": mention,
		"avg_rank": 2.0, "own_domain_cite_rate": cite,
		"competitor_mentions": map[string]any{}, "top_cited_domains": map[string]any{},
	}
}

func TestFromMetricsNoneAndMarketAvg(t *testing.T) {
	cfg := map[string]any{
		"brand":   map[string]any{"name": "X", "site": "https://x.com"},
		"market":  "cn",
		"targets": map[string]any{"mention_rate": 0.3},
	}

	m1 := map[string]any{"platforms": map[string]any{
		"deepseek": platMap("cn", 0.6, 0.5),
		"kimi":     platMap("cn", nil, nil),
	}}
	out1 := tasks.FromMetrics(m1, cfg, tasks.NewSeq())
	if len(out1) != 0 {
		t.Fatalf("expected no tasks when avg=0.6 >= 0.3, got %#v", out1)
	}

	m2 := map[string]any{"platforms": map[string]any{
		"deepseek": platMap("cn", nil, nil),
	}}
	out2 := tasks.FromMetrics(m2, cfg, tasks.NewSeq())
	if len(out2) != 0 {
		t.Fatalf("expected no tasks when all none, got %#v", out2)
	}

	m3 := map[string]any{"platforms": map[string]any{
		"deepseek": platMap("cn", 0.0, 0.0),
		"kimi":     platMap("cn", nil, nil),
	}}
	out3 := tasks.FromMetrics(m3, cfg, tasks.NewSeq())
	if len(out3) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(out3))
	}

	avg := MarketAvg(m1, "cn", "mention_rate")
	if avg == nil || math.Abs(*avg-0.6) > 1e-6 {
		t.Fatalf("expected 0.6, got %v", avg)
	}
	if MarketAvg(m2, "cn", "mention_rate") != nil {
		t.Fatal("expected nil for all-none")
	}

	task := map[string]any{"acceptance": map[string]any{"type": "auto", "check": "metrics.mention_rate_gte:cn:0.3"}}
	ok, _, _ := Check(task, map[string]any{}, m2)
	if ok != nil {
		t.Fatalf("expected nil verdict on all-none, got %v", *ok)
	}
	_ = geolib.NowISO()
}
