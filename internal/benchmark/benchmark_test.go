package benchmark

import (
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
)

func TestCompare(t *testing.T) {
	cited := map[string]int{
		"www.qq.com":         5,
		"zhuanlan.zhihu.com": 3,
		"maigoo.com":         2,
		"sm.cn":              1,
	}
	res := Compare(cited)

	covered := res["cross_platform_covered"].([]map[string]any)
	if len(covered) != 2 || geolib.Str(covered[0], "domain") != "qq.com" || geolib.Str(covered[1], "domain") != "maigoo.com" {
		t.Fatalf("unexpected cross_platform_covered: %#v", covered)
	}
	missing := res["cross_platform_missing"].([]map[string]any)
	if len(missing) != len(CrossPlatform)-2 {
		t.Fatalf("expected %d missing rows, got %d", len(CrossPlatform)-2, len(missing))
	}
	for _, m := range missing {
		if m["domain"] == "qq.com" || m["domain"] == "maigoo.com" {
			t.Fatalf("covered domain should not be in missing: %v", m)
		}
	}
	if covRate, _ := res["coverage_rate"].(float64); covRate <= 0 {
		t.Fatalf("expected positive coverage_rate, got %v", res["coverage_rate"])
	}
	eco := res["ecosystem_gaps"].([]map[string]any)
	if len(eco) != 3 {
		t.Fatalf("expected 3 ecosystem gaps (baidu/iesdouyin/toutiao), got %d: %#v", len(eco), eco)
	}
	strong := res["high_position_hits"].([]map[string]any)
	if len(strong) != 2 {
		t.Fatalf("expected 2 high position hits (sm.cn, maigoo.com), got %d", len(strong))
	}
	cats := res["category_share"].([][]any)
	if len(cats) != len(CategoryShare) {
		t.Fatalf("expected %d category rows, got %d", len(CategoryShare), len(cats))
	}
}
