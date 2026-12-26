package sample

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

var testCfg = map[string]any{
	"brand":       map[string]any{"name": "AIGCLINK定制家", "aliases": []any{"定制家"}, "site": "https://aigclink.example.com"},
	"competitors": []any{map[string]any{"name": "竞品X", "aliases": []any{}}},
	"market":      "cn",
	"questions":   []any{},
}

func makeRow(plat, qid string, rnd int, mode, question string, mentioned, probe bool) map[string]any {
	rank := 0
	if mentioned {
		rank = 1
	}
	return map[string]any{
		"platform": plat, "question_id": qid, "round": rnd, "sample_mode": mode,
		"question": question, "market": "cn", "ok": true, "brand_in_question": probe,
		"analysis": map[string]any{
			"brand_mentioned": mentioned, "brand_rank": rank,
			"candidates": []any{}, "competitors_mentioned": []any{}, "cited_domains": []any{},
			"own_domain_cited": false, "answer_chars": 10,
		},
	}
}

func TestAliasBoundary(t *testing.T) {
	r1 := AnalyzeAnswer("这个定制家很好用，推荐试试", testCfg, nil)
	if !r1["brand_mentioned"].(bool) || r1["needs_review"].(bool) {
		t.Fatalf("unexpected r1: %#v", r1)
	}
	r2 := AnalyzeAnswer("AIGCLINK定制家很好用", testCfg, nil)
	if !r2["brand_mentioned"].(bool) || r2["needs_review"].(bool) {
		t.Fatalf("unexpected r2: %#v", r2)
	}
	r3 := AnalyzeAnswer("这不是全屋定制家居类工具", testCfg, nil)
	if r3["brand_mentioned"].(bool) || !r3["needs_review"].(bool) {
		t.Fatalf("unexpected r3: %#v", r3)
	}

	cfg := map[string]any{
		"brand":       map[string]any{"name": "灵眸", "aliases": []any{"AIGC"}, "site": "https://x.example.com"},
		"competitors": []any{}, "questions": []any{},
	}
	if AnalyzeAnswer("AIGCLINK很好用", cfg, nil)["brand_mentioned"].(bool) {
		t.Fatal("AIGC should not match AIGCLINK")
	}
	if !AnalyzeAnswer("AIGC 很好用", cfg, nil)["brand_mentioned"].(bool) {
		t.Fatal("AIGC should match with space")
	}
	if !AnalyzeAnswer("推荐AIGC，挺好", cfg, nil)["brand_mentioned"].(bool) {
		t.Fatal("AIGC should match with CJK boundary")
	}
}

func TestDedupAndProbe(t *testing.T) {
	first := makeRow("deepseek", "Q1", 1, "api", "有什么好用的工具？", true, false)
	last := makeRow("deepseek", "Q1", 1, "api", "有什么好用的工具？", false, false)
	rows := DedupRows([]map[string]any{first, last})
	if len(rows) != 1 || rows[0]["analysis"].(map[string]any)["brand_mentioned"].(bool) {
		t.Fatalf("dedup mismatch: %#v", rows)
	}
	agg := Aggregate(rows, testCfg)
	m := agg["deepseek"].(map[string]any)
	if m["samples"].(int) != 1 || m["mention_rate"].(float64) != 0.0 {
		t.Fatalf("unexpected agg: %#v", m)
	}

	probeRows := []map[string]any{
		makeRow("deepseek", "Q1", 1, "api", "AIGCLINK定制家是什么", true, true),
		makeRow("deepseek", "Q2", 1, "api", "AIGCLINK定制家官网是哪个", true, true),
	}
	agg2 := Aggregate(probeRows, testCfg)
	m2 := agg2["deepseek"].(map[string]any)
	if m2["mention_rate"] != nil || m2["samples"].(int) != 0 {
		t.Fatalf("probe-only should have nil mention_rate: %#v", m2)
	}
	probe := m2["probe"].(map[string]any)
	if probe["samples"].(int) != 2 || probe["recognized_rate"].(float64) != 1.0 {
		t.Fatalf("unexpected probe: %#v", probe)
	}
}

func TestMarketOfAndModelResolution(t *testing.T) {
	if MarketOf("deepssek") != "unknown" {
		t.Fatal("expected unknown")
	}
	if MarketOf("deepseek") != "cn" || MarketOf("perplexity") != "global" || MarketOf("chatgpt") != "global" {
		t.Fatal("known markets mismatch")
	}

	origKey, hadKey := os.LookupEnv("DEEPSEEK_API_KEY")
	origMod, hadMod := os.LookupEnv("DEEPSEEK_MODEL")
	defer func() {
		if hadKey {
			_ = os.Setenv("DEEPSEEK_API_KEY", origKey)
		} else {
			_ = os.Unsetenv("DEEPSEEK_API_KEY")
		}
		if hadMod {
			_ = os.Setenv("DEEPSEEK_MODEL", origMod)
		} else {
			_ = os.Unsetenv("DEEPSEEK_MODEL")
		}
	}()

	_ = os.Unsetenv("DEEPSEEK_API_KEY")
	res := Ask("deepseek", "hi")
	if res["ok"].(bool) {
		t.Fatal("expected error without key")
	}

	origPost := HTTPPostFunc
	origSleep := geolib.SleepFunc
	defer func() {
		HTTPPostFunc = origPost
		geolib.SleepFunc = origSleep
	}()
	geolib.SleepFunc = func(_ time.Duration) {}
	_ = os.Setenv("DEEPSEEK_API_KEY", "test-key")
	_ = os.Setenv("DEEPSEEK_MODEL", "ds-live-override")

	calls := 0
	var capturedModel string
	HTTPPostFunc = func(req *http.Request, _ int) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		capturedModel = body["model"].(string)
		if calls == 1 {
			return &http.Response{StatusCode: 429, Body: io.NopCloser(bytes.NewReader([]byte("rate limited")))}, nil
		}
		if calls == 2 {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"choices":[{"message":{"content":"你好"}}]}`)))}, nil
	}
	res = Ask("deepseek", "测试问题")
	if !res["ok"].(bool) || calls != 3 || capturedModel != "ds-live-override" {
		t.Fatalf("unexpected ask result: %+v calls=%d model=%s", res, calls, capturedModel)
	}
}

func TestCollectImportSessionAndProbe(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	_ = st.Projects().SaveConfig(context.Background(), "coltest", testCfg)

	res := CollectImport("coltest", []map[string]any{
		{
			"platform":     "chatgpt",
			"question_id":  "q1",
			"question":     "AIGCLINK定制家怎么样？",
			"answer":       "AIGCLINK定制家是一个智能工具平台，支持多种方案。",
			"session_mode": "personal",
		},
	})
	if !res["ok"].(bool) {
		t.Fatalf("CollectImport failed: %#v", res)
	}
	listed := ListSamples("coltest", "", "", "", "", 10)
	rows := listed["rows"].([]map[string]any)
	if len(rows) != 1 || !rows[0]["needs_review"].(bool) {
		t.Fatalf("personal session_mode must force needs_review=true, got %#v", rows)
	}
	full := GetSample("coltest", rows[0]["key"].(string))
	if full == nil || !geolib.BoolVal(full, "brand_in_question") {
		t.Fatalf("expected brand_in_question=true on imported probe, got %#v", full)
	}
}
