package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/generate"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestHomepageFirstAndFactsAndDraft(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()

	slug := "boottest"
	_ = st.Projects().SaveConfig(ctx, slug, map[string]any{
		"slug":  slug,
		"brand": map[string]any{"name": "测试品牌", "aliases": []any{}, "site": "https://t.example.com"},
		"competitors": []any{
			map[string]any{"name": "竞品A", "aliases": []any{}, "market": "cn", "confirmed": false},
			map[string]any{"name": "老牌竞品", "aliases": []any{}, "market": "cn"},
		},
		"market":    "cn",
		"questions": []any{map[string]any{"id": "q001", "group": "推荐", "market": "cn", "text": "有什么好用的工具？"}},
	})
	home := "https://t.example.com/"
	deep := "https://t.example.com/blog/hot-article"
	_ = st.Crawl().ReplacePages(ctx, slug, []map[string]any{
		{"url": home, "title": "首页", "text": strings.Repeat("首页正文 ", 50), "word_count": 100},
		{"url": deep, "title": "高分页", "text": strings.Repeat("高分页正文 ", 50), "word_count": 100},
	})
	_ = st.States().SetState(ctx, slug, store.StateAudit, map[string]any{
		"pages": []map[string]any{{"url": home, "score": 1}, {"url": deep, "score": 99}},
	})

	digest := SiteDigest(slug)
	blocks := strings.Split(digest, "## 页面：")
	if len(blocks) < 2 || !strings.Contains(blocks[1], home) || strings.Contains(blocks[1], deep) {
		t.Fatalf("first block must be home: %v", blocks)
	}

	md := RenderFacts(slug, map[string]any{"name": "测试品牌"})
	if !strings.Contains(md, "未经采样确认") {
		t.Fatal("expected unconfirmed marker in facts.md")
	}

	origKey, hadKey := os.LookupEnv("DEEPSEEK_API_KEY")
	defer func() {
		if hadKey {
			_ = os.Setenv("DEEPSEEK_API_KEY", origKey)
		} else {
			_ = os.Unsetenv("DEEPSEEK_API_KEY")
		}
	}()
	_ = os.Setenv("DEEPSEEK_API_KEY", "test")
	origPost := sample.HTTPPostFunc
	defer func() { sample.HTTPPostFunc = origPost }()
	var capturedPrompt string
	sample.HTTPPostFunc = func(req *http.Request, _ int) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		msgs := body["messages"].([]any)
		capturedPrompt = msgs[0].(map[string]any)["content"].(string)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"choices":[{"message":{"content":"# 初稿"}}]}`)))}, nil
	}
	outline := map[string]any{
		"market": "cn", "target_question": "有什么好用的工具？", "type": "对比",
		"facts_to_use": []string{}, "sections": []string{"开头", "对比"},
		"requirements": map[string]any{"min_words": 800, "min_h2": 3},
	}
	generate.Draft(slug, outline, "deepseek")
	if strings.Contains(capturedPrompt, "竞品A") || !strings.Contains(capturedPrompt, "老牌竞品") {
		t.Fatalf("unexpected competitors in draft prompt: %s", capturedPrompt)
	}
}
