package analytics

import (
	"context"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

var demoCfg = map[string]any{
	"brand":  map[string]any{"name": "Acme", "site": "https://www.acme.com", "aliases": []any{}},
	"market": "both",
	"competitors": []any{
		map[string]any{"name": "国内对手", "market": "cn", "aliases": []any{}},
		map[string]any{"name": "GlobalRival", "market": "global", "aliases": []any{}},
		map[string]any{"name": "通用对手", "aliases": []any{}},
	},
	"questions": []any{
		map[string]any{"id": "q1", "text": "有什么好用的方案工具？", "group": "推荐", "market": "cn"},
		map[string]any{"id": "q2", "text": "Acme 是什么？", "group": "品牌验证", "market": "cn"},
		map[string]any{"id": "q3", "text": "Best proposal tools?", "group": "推荐", "market": "global"},
	},
}

func makeSampleRow(qid, question, platform, market string, probe, mentioned bool, cites, comps []string, ownCited bool) map[string]any {
	if cites == nil {
		cites = []string{}
	}
	if comps == nil {
		comps = []string{}
	}
	return map[string]any{
		"ok": true, "platform": platform, "market": market, "question_id": qid,
		"question": question, "date": "2026-07-27", "brand_in_question": probe,
		"search_enabled": true, "answer": "some answer text",
		"analysis": map[string]any{
			"brand_mentioned": mentioned, "brand_rank": 0,
			"cited_domains": cites, "own_domain_cited": ownCited,
			"competitors_mentioned": comps,
		},
	}
}

func setupProject(t *testing.T, samples map[string][]map[string]any) func() {
	t.Helper()
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()
	_ = st.Projects().SaveConfig(ctx, "demo", demoCfg)
	for name, rows := range samples {
		date := strings.TrimSuffix(name, ".jsonl")
		_ = st.Samples().AppendSamples(ctx, "demo", date, rows)
	}
	return func() {}
}

func TestHealthAndEngines(t *testing.T) {
	defer setupProject(t, nil)()
	rows := []map[string]any{
		makeSampleRow("q1", "有什么好用的方案工具？", "p1", "cn", false, false, []string{"other.com"}, nil, false),
		makeSampleRow("q2", "Acme 是什么？", "p1", "cn", true, false, []string{"acme.com"}, nil, false),
	}
	h := Health("demo", nil, nil, rows)
	subs := h["subs"].(map[string]any)
	if subs["cite"].(float64) != 0.0 {
		t.Fatalf("cite sub expected 0.0, got %v", subs["cite"])
	}
	engs := Engines("demo", rows, nil)
	if engs[0]["cite_share"].(float64) != 0.0 {
		t.Fatalf("engine cite_share expected 0.0, got %v", engs[0]["cite_share"])
	}
}

func TestVerdicts(t *testing.T) {
	defer setupProject(t, nil)()
	rowsOnly := []map[string]any{
		makeSampleRow("q1", "q", "only", "cn", false, true, nil, nil, false),
		makeSampleRow("q1", "q", "only", "cn", false, true, nil, nil, false),
	}
	engs := Engines("demo", rowsOnly, nil)
	if strings.Contains(engs[0]["verdict"].(string), "最好") {
		t.Fatalf("single platform should not claim best: %s", engs[0]["verdict"])
	}

	rowsBest := []map[string]any{
		makeSampleRow("q1", "q", "a", "cn", false, true, nil, nil, false),
		makeSampleRow("q1", "q", "a", "cn", false, true, nil, nil, false),
		makeSampleRow("q1", "q", "b", "cn", false, true, nil, nil, false),
		makeSampleRow("q1", "q", "b", "cn", false, false, nil, nil, false),
	}
	engs2 := Engines("demo", rowsBest, nil)
	byPlat := map[string]string{}
	for _, e := range engs2 {
		byPlat[e["platform"].(string)] = e["verdict"].(string)
	}
	if !strings.Contains(byPlat["a"], "最好") || strings.Contains(byPlat["b"], "最好") {
		t.Fatalf("unexpected verdicts: %#v", byPlat)
	}
}

func TestCompetitorsAndTrendAndDelta(t *testing.T) {
	defer setupProject(t, map[string][]map[string]any{
		"2026-07-26.jsonl": {
			makeSampleRow("q1", "q", "p1", "cn", false, true, nil, nil, false),
			makeSampleRow("q3", "Best proposal tools?", "p2", "global", false, true, nil, nil, false),
		},
		"2026-07-27.jsonl": {
			makeSampleRow("q1", "q", "p1", "cn", false, false, nil, []string{"国内对手"}, false),
			makeSampleRow("q3", "Best proposal tools?", "p2", "global", false, false, nil, []string{"GlobalRival", "国内对手"}, false),
		},
	})()

	rows := []map[string]any{
		makeSampleRow("q1", "q", "p1", "cn", false, false, nil, []string{"国内对手"}, false),
		makeSampleRow("q1", "q", "p1", "cn", false, false, nil, nil, false),
		makeSampleRow("q3", "Best proposal tools?", "p2", "global", false, false, nil, []string{"GlobalRival", "国内对手"}, false),
	}
	c := Competitors("demo", rows)
	tables := c["tables"].(map[string][]map[string]any)
	cnMap := map[string]map[string]any{}
	for _, x := range tables["cn"] {
		cnMap[x["name"].(string)] = x
	}
	glMap := map[string]map[string]any{}
	for _, x := range tables["global"] {
		glMap[x["name"].(string)] = x
	}
	if _, ok := cnMap["国内对手"]; !ok {
		t.Fatal("missing cn rival in cn table")
	}
	if _, ok := glMap["国内对手"]; ok {
		t.Fatal("cn rival should not be in global table")
	}
	if cnMap["国内对手"]["presence"].(float64) != 0.5 || glMap["GlobalRival"]["presence"].(float64) != 1.0 {
		t.Fatalf("unexpected presence: cn=%v gl=%v", cnMap["国内对手"], glMap["GlobalRival"])
	}

	built := Build("demo")
	for _, key := range []string{"health", "engines", "competitors", "questions", "trend", "q_delta"} {
		if _, ok := built[key]; !ok {
			t.Fatalf("Build missing key %q", key)
		}
	}
}

func TestEnginesUnicodeCaseFoldSafe(t *testing.T) {
	defer setupProject(t, nil)()
	row := makeSampleRow("q1", "q", "p1", "cn", false, true, nil, nil, false)
	// Turkish uppercase İ lowercases to 2-rune "i\u0307" (longer byte/rune length than original).
	row["answer"] = strings.Repeat("İ", 150) + " Acme is great"
	engs := Engines("demo", []map[string]any{row}, nil)
	if len(engs) != 1 {
		t.Fatalf("expected 1 engine, got %d", len(engs))
	}
	ex := engs[0]["example"].(map[string]any)
	if ex["brand_pos"].(int) < 0 || ex["brand_len"].(int) != 4 {
		t.Fatalf("unexpected example highlight metadata: %#v", ex)
	}
}
