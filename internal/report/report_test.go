package report

import (
	"strings"
	"testing"
)

func testPlat(market string, mention any, label string) map[string]any {
	d := map[string]any{
		"market": market, "mention_rate": mention, "samples": 5,
		"top1_rate": 0.0, "top3_rate": 0.0, "avg_rank": nil,
		"own_domain_cite_rate": nil, "probe": map[string]any{},
		"competitor_mentions": map[string]any{}, "top_cited_domains": map[string]any{},
	}
	if label != "" {
		d["label"] = label
	}
	return d
}

func TestBestWorstAndMarketCards(t *testing.T) {
	cfg := map[string]any{"brand": map[string]any{"name": "Acme", "site": "https://www.acme.com"}, "market": "both"}
	aud := map[string]any{
		"page_count": 10, "avg_score": 60,
		"site":               map[string]any{"has_sitemap": true, "sitemap_url_count": 5, "has_llms_txt": false, "ai_bots_blocked": []any{}, "pages_ok": 10, "pages_crawled": 10},
		"site_issues":        []any{},
		"language_coverage":  map[string]any{},
		"grade_distribution": map[string]any{"A": 2, "B": 4, "C": 3, "D": 1},
		"pages":              []any{},
		"block_gap":          []any{},
	}
	metrics := func(p map[string]any) map[string]any {
		return map[string]any{"date": "2026-07-27", "sample_count": 20, "question_count": 5, "platforms": p}
	}

	m1 := BuildMarkdown(cfg, aud, metrics(map[string]any{"qwen": testPlat("cn", 0.0, "千问"), "deepseek": testPlat("cn", 0.0, "DeepSeek")}), nil, nil, nil)
	if !strings.Contains(m1, "不下结论") || strings.Contains(m1, "最好") {
		t.Fatalf("all zero should not conclude best")
	}

	m2 := BuildMarkdown(cfg, aud, metrics(map[string]any{"qwen": testPlat("cn", 0.5, "千问"), "deepseek": testPlat("cn", 0.1, "DeepSeek")}), nil, nil, nil)
	if !strings.Contains(m2, "最好") || !strings.Contains(m2, "最弱") || strings.Contains(m2, "不下结论") {
		t.Fatalf("expected best/worst in %s", m2)
	}

	m3 := BuildMarkdown(cfg, aud, metrics(map[string]any{"qwen": testPlat("cn", 0.5, "千问"), "deepseek": testPlat("cn", nil, "DeepSeek"), "perplexity": testPlat("global", nil, "Perplexity")}), nil, nil, nil)
	if !strings.Contains(m3, "海外：未测") || !strings.Contains(m3, "不下结论") {
		t.Fatalf("expected untested global and single cn")
	}

	cards := MarketAvgCards(metrics(map[string]any{
		"qwen": testPlat("cn", 0.5, ""), "perplexity": testPlat("global", nil, ""),
	}))
	if len(cards) != 2 || cards[0].V != "50%" || cards[1].V != "未测" {
		t.Fatalf("unexpected cards: %#v", cards)
	}
}

func TestMDToHTMLBlocksAndSanitization(t *testing.T) {
	md := "> quoted line\n\n1. step one\n2. step two\n\n```\ncode <tag>\n```\n\n[click](javascript:alert(1))\n"
	out := MDToHTML(md)
	for _, want := range []string{
		"<blockquote><p>quoted line</p></blockquote>",
		"<ol><li>step one</li><li>step two</li></ol>",
		"<pre><code>code &lt;tag&gt;</code></pre>",
		`<a href="#">click</a>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in MDToHTML output:\n%s", want, out)
		}
	}
}
