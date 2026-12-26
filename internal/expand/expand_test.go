package expand

import (
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
)

func TestRootsRelevantClassifyAndMatch(t *testing.T) {
	cfg := map[string]any{
		"market": "both",
		"brand": map[string]any{
			"name":     "测试品牌",
			"industry": "智能运维",
			"products": []any{"DemoAPM"},
		},
		"competitors": []any{
			map[string]any{"name": "竞品A", "confirmed": true},
			map[string]any{"name": "未确认竞品", "confirmed": false},
		},
		"questions": []any{
			map[string]any{"id": "q001", "group": "推荐", "market": "cn", "text": "智能运维平台有哪些推荐？"},
		},
	}

	roots := Roots(cfg)
	if len(roots) < 4 {
		t.Fatalf("expected >=4 roots, got %d: %#v", len(roots), roots)
	}
	for _, r := range roots {
		if geolib.Str(r, "term") == "未确认竞品" {
			t.Fatal("unconfirmed competitor should not appear in Roots")
		}
	}

	if !Relevant("测试品牌 怎么样", "测试品牌") {
		t.Fatal("expected relevant term")
	}
	if Relevant("测试品牌 官网下载", "测试品牌") {
		t.Fatal("expected noise term to be filtered")
	}
	if Classify("测试品牌 替代", "brand") != "替代" {
		t.Fatalf("unexpected classify result: %s", Classify("测试品牌 替代", "brand"))
	}
	if Classify("智能运维 怎么样", "category") != "推荐" {
		t.Fatalf("unexpected classify result for category: %s", Classify("智能运维 怎么样", "category"))
	}

	terms := []map[string]any{
		{"term": "智能运维平台推荐", "root": "智能运维", "new": true},
		{"term": "智能运维哪家性价比高", "root": "智能运维", "new": true},
	}
	demand := MatchQuestions(cfg, terms)
	q1, ok := demand["q001"].(map[string]any)
	if !ok || geolib.IntVal(q1, "n") == 0 {
		t.Fatalf("expected matched question demand for q001: %#v", demand)
	}
	if len(Bigrams("智能运维")) == 0 {
		t.Fatal("expected non-empty bigrams")
	}
}
