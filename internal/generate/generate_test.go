package generate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestFactsGenerationLintAndAttribution(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)

	pdir := geolib.ProjectDir("gen")
	_ = os.MkdirAll(filepath.Join(pdir, "content"), 0o755)
	_ = os.MkdirAll(filepath.Join(pdir, "assets", "drafts"), 0o755)
	_ = st.Projects().SaveConfig(context.Background(), "gen", map[string]any{
		"slug":   "gen",
		"market": "both",
		"brand": map[string]any{
			"name": "测试品牌", "aliases": []any{"GenBrand"}, "site": "https://gen.example.com",
			"industry": "智能运维", "target_users": "SRE团队", "products": []any{"GenAPM"},
			"disambiguation": []any{"非同名消费品"},
		},
		"questions": []any{
			map[string]any{"id": "q001", "group": "推荐", "market": "cn", "text": "智能运维平台有哪些推荐？"},
			map[string]any{"id": "q101", "group": "推荐", "market": "global", "text": "Best AIOps tool?"},
		},
	})
	facts := `# 测试品牌 · 品牌事实卡

## 一句话定义

> **测试品牌**是面向 SRE团队 的智能运维平台，提供 99.9% 可用性监控。

## 关键数字

| 事实 | 数值 | 来源 | 证据 |
|---|---|---|---|
| 可用性 | 99.9% | 官网 | A |
| 客户 | 500家 | 官网 | A |

## 适用与不适用

**适合**：
- 中大型研发团队

**不适合**：
- 个人博客
`
	_ = os.WriteFile(filepath.Join(pdir, "content", "facts.md"), []byte(facts), 0o644)
	_ = os.WriteFile(filepath.Join(pdir, "assets", "drafts", "q001.md"), []byte("# 草稿\n\n某某公司于 2021年 接入后提升 88%。"), 0o644)

	parsed := ParseFacts("gen")
	if !strings.Contains(geolib.Str(parsed, "definition"), "99.9%") {
		t.Fatalf("unexpected parsed facts: %#v", parsed)
	}

	idx := Run("gen", nil, false, 3)
	assets := geolib.SliceStr(idx["assets"])
	if len(assets) < 8 {
		t.Fatalf("expected generated assets, got %v", assets)
	}

	llmsData, err := os.ReadFile(filepath.Join(pdir, "assets", "llms.txt"))
	if err != nil || !strings.Contains(string(llmsData), "测试品牌") {
		t.Fatalf("llms.txt missing or invalid: %v", err)
	}

	attr := GenAttribution("gen")
	if !strings.Contains(attr["log-count.sh"], "GPTBot") || !strings.Contains(attr["ga4-channel.txt"], "deepseek") {
		t.Fatalf("unexpected attribution files: %#v", attr)
	}

	lint := LintAll("gen")
	if geolib.IntVal(lint, "high") != 1 || geolib.IntVal(lint, "total_issues") != 3 {
		t.Fatalf("expected high=1 total_issues=3, got %#v", lint)
	}
	filesMap := lint["files"].(map[string][]map[string]any)
	for _, it := range filesMap["q001.md"] {
		excerpt := geolib.Str(it, "excerpt")
		if strings.ContainsRune(excerpt, '\ufffd') {
			t.Fatalf("excerpt contains invalid UTF-8 replacement char: %q", excerpt)
		}
	}
}
