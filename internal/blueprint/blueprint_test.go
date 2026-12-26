package blueprint

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestBuildBlueprintMarketsAndContent(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()

	pdir := geolib.ProjectDir("bp")
	_ = os.MkdirAll(filepath.Join(pdir, "content"), 0o755)
	_ = st.Projects().SaveConfig(ctx, "bp", map[string]any{
		"slug":   "bp",
		"market": "both",
		"brand":  map[string]any{"name": "Demo", "site": "https://demo.example.com"},
		"questions": []any{
			map[string]any{"id": "q001", "group": "推荐", "market": "cn", "text": "Demo 推荐？"},
			map[string]any{"id": "q101", "group": "对比", "market": "global", "text": "Demo vs X?"},
		},
	})
	_ = st.Snapshots().UpsertMetrics(ctx, "bp", "2026-12-15", map[string]any{
		"platforms": map[string]any{
			"deepseek": map[string]any{
				"market":            "cn",
				"top_cited_domains": map[string]any{"zhihu.com": 2},
			},
		},
	})
	_ = os.WriteFile(filepath.Join(pdir, "content", "guide.md"), []byte("<!-- 目标问题 q001 -->\n# 指南\n"), 0o644)

	bp := Build("bp")
	cov := geolib.MapVal(bp, "coverage")
	if geolib.IntVal(cov, "channel_total") != len(ChannelsCN)+len(ChannelsGlobal) {
		t.Fatalf("unexpected channel count: %#v", cov)
	}
	if geolib.IntVal(cov, "channel_covered") != 1 {
		t.Fatalf("expected 1 covered channel (zhihu): %#v", cov)
	}
	if geolib.IntVal(cov, "content_total") != 2 || geolib.IntVal(cov, "content_done") != 1 {
		t.Fatalf("unexpected content coverage: %#v", cov)
	}
}
