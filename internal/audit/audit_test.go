package audit

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func makePage(url, text string, extra ...func(map[string]any)) map[string]any {
	p := map[string]any{
		"url":            url,
		"title":          "",
		"status":         200,
		"meta_robots":    "",
		"canonical":      url,
		"h1":             []string{"t"},
		"h2":             []string{"a", "a", "a", "a", "a", "a"},
		"para_count":     10,
		"li_count":       5,
		"table_count":    0,
		"jsonld_types":   []string{"WebSite"},
		"jsonld_raw":     []any{},
		"external_links": 5,
		"text":           text,
		"word_count":     geolib.WordCount(text),
	}
	for _, fn := range extra {
		fn(p)
	}
	return p
}

const spaText = "加载中"

func TestIssueCodes(t *testing.T) {
	r := ScorePage(makePage("https://example.com/", spaText), nil)
	codes := geolib.SliceStr(r["issue_codes"])
	issues := geolib.SliceStr(r["issues"])
	if !slices.Contains(codes, "SPA_SHELL") {
		t.Fatalf("expected SPA_SHELL in %v", codes)
	}
	if len(codes) != len(issues) {
		t.Fatalf("codes vs issues len mismatch")
	}

	rLogin := ScorePage(makePage("https://example.com/login", spaText), nil)
	loginCodes := geolib.SliceStr(rLogin["issue_codes"])
	if slices.Contains(loginCodes, "SPA_SHELL") || !slices.Contains(loginCodes, "LOW_CONTENT_PAGE") {
		t.Fatalf("unexpected login codes: %v", loginCodes)
	}

	rAuth := ScorePage(makePage("https://example.com/Auth/SignIn", spaText), nil)
	if !slices.Contains(geolib.SliceStr(rAuth["issue_codes"]), "LOW_CONTENT_PAGE") {
		t.Fatal("expected case-insensitive functional page exemption")
	}

	rProd := ScorePage(makePage("https://example.com/products", spaText), nil)
	if !slices.Contains(geolib.SliceStr(rProd["issue_codes"]), "SPA_SHELL") {
		t.Fatal("expected normal low page to be SPA_SHELL")
	}
}

func TestHowtoAndJapaneseBlocks(t *testing.T) {
	txtSoft := strings.Repeat("如何选择合适的方案？这是很多用户关心的问题。", 10)
	r := ScorePage(makePage("https://example.com/", txtSoft, func(m map[string]any) { m["li_count"] = 0 }), nil)
	if r["blocks"].(map[string]bool)["操作步骤"] {
		t.Fatal("soft howto without list should be false")
	}

	txtSteps := strings.Repeat("第一步：注册账号。第二步：填写资料。第三步：提交审核。", 5)
	r2 := ScorePage(makePage("https://example.com/", txtSteps, func(m map[string]any) { m["li_count"] = 0 }), nil)
	if !r2["blocks"].(map[string]bool)["操作步骤"] {
		t.Fatal("numbered steps should be howto")
	}

	jaDef := strings.Repeat("GeoLookとは、生成エンジン最適化のための診断ツールです。", 5)
	if !ScorePage(makePage("https://example.com/", jaDef), nil)["blocks"].(map[string]bool)["定义"] {
		t.Fatal("ja definition not detected")
	}
	jaNum := strings.Repeat("導入企業は 300社、月間 5億回 の処理、平均 24時間 で稼働開始。", 3)
	if !ScorePage(makePage("https://example.com/", jaNum), nil)["blocks"].(map[string]bool)["数字事实"] {
		t.Fatal("ja numbers not detected")
	}
}

func TestKeywordsAndLanguageRecompute(t *testing.T) {
	cfg := map[string]any{
		"brand":     map[string]any{"name": "甲工智能", "aliases": []any{"甲工"}, "products": []any{"甲工云"}},
		"questions": []any{map[string]any{"text": "智能体平台怎么选？有哪些好用的替代品？"}},
	}
	kws := KeywordsFromConfig(cfg)
	if slices.Contains(kws, "甲工智能") || slices.Contains(kws, "甲工") || slices.Contains(kws, "甲工云") {
		t.Fatalf("brand terms should be excluded: %v", kws)
	}
	if !slices.Contains(kws, "智能体平台怎么选") || !slices.Contains(kws, "有哪些好用的替代品") {
		t.Fatalf("missing expected keywords: %v", kws)
	}

	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()
	_ = st.Projects().SaveConfig(ctx, "langtest", map[string]any{
		"slug":   "langtest",
		"brand":  map[string]any{"name": "T", "site": "https://example.com"},
		"market": "cn",
	})
	jaText := strings.Repeat("これはテストページです。私たちは最高のサービスを提供します。詳細についてはお問い合わせください。", 3)
	zhText := strings.Repeat("这是一个中文页面，介绍我们的产品和服务，帮助客户解决问题。", 5)
	pages := []map[string]any{
		makePage("https://example.com/ja/", jaText, func(m map[string]any) { m["language"] = "zh"; m["word_count"] = 200 }),
		makePage("https://example.com/zh/", zhText, func(m map[string]any) { m["language"] = "zh"; m["word_count"] = 200 }),
	}
	_ = st.Crawl().ReplacePages(ctx, "langtest", pages)
	_ = st.States().SetState(ctx, "langtest", store.StateSite, map[string]any{"has_sitemap": true, "has_llms_txt": true})
	out := Run("langtest")
	lc := out["language_coverage"].(map[string]any)
	if lc["ja_pages"].(int) != 1 || lc["zh_pages"].(int) != 1 {
		t.Fatalf("unexpected lang coverage: %#v", lc)
	}
}
