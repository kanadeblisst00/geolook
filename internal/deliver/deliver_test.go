package deliver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/report"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func setupDeliverProj(t *testing.T, auditDate, verifyDate string, reportDirs []string) (string, string) {
	t.Helper()
	st := storetest.UseTestStore(t, &geolib.Work)
	ctx := context.Background()
	d := geolib.Work
	slug := "x"
	pdir := filepath.Join(d, slug)
	_ = os.MkdirAll(pdir, 0o755)
	_ = st.Projects().SaveConfig(ctx, slug, map[string]any{
		"slug": slug, "brand": map[string]any{"name": "X", "site": "https://x.com"}, "market": "cn",
	})
	if auditDate == "" {
		auditDate = geolib.Today()
	}
	_ = st.States().SetState(ctx, slug, store.StateAudit, map[string]any{
		"audited_at": auditDate + "T10:00:00", "page_count": 3, "avg_score": 60,
	})
	_ = st.States().SaveTasks(ctx, slug, map[string]any{
		"tasks": []map[string]any{{
			"id": "T-001", "priority": "P0", "package": "技术底座", "market": "cn",
			"title": "修标题", "why": "w", "action": "a", "owner": "开发",
			"effort": "S", "window": "30 天", "status": "todo",
			"acceptance": map[string]any{"type": "auto", "desc": "d"}, "affected": []string{},
		}},
		"summary": map[string]any{
			"total": 1, "auto_verifiable": 1,
			"by_priority": map[string]any{"P0": 1, "P1": 0, "P2": 0},
			"by_status":   map[string]any{"todo": 1},
		},
	})
	if verifyDate != "" {
		_ = st.Snapshots().SaveVerify(ctx, slug, verifyDate, map[string]any{
			"verified_at": verifyDate + "T09:00:00", "audit_avg_score": 60, "changed": 0,
			"results": []map[string]any{{"id": "T-001", "title": "修标题", "priority": "P0", "verdict": "通过", "note": "ok"}},
		})
	}
	for _, rd := range reportDirs {
		rdir := filepath.Join(pdir, "reports", rd)
		_ = os.MkdirAll(rdir, 0o755)
		_ = os.WriteFile(filepath.Join(rdir, "report.md"), []byte("# 报告 "+rd), 0o644)
	}
	return d, pdir
}

func TestDeliverRebuildAndVerification(t *testing.T) {
	_, pdir := setupDeliverProj(t, "", "", nil)
	stale := filepath.Join(pdir, "delivery", geolib.Today(), "假文件.txt")
	_ = os.MkdirAll(filepath.Dir(stale), 0o755)
	_ = os.WriteFile(stale, []byte("旧"), 0o644)
	out := Run("x")
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale file should be removed")
	}
	vmd, _ := os.ReadFile(filepath.Join(out, "04-验收表.md"))
	if !strings.Contains(string(vmd), "尚无验收记录") {
		t.Fatalf("unexpected 04: %s", vmd)
	}

	setupDeliverProj(t, "2026-07-28", "2026-07-27", nil)
	out2 := Run("x")
	vmd2, _ := os.ReadFile(filepath.Join(out2, "04-验收表.md"))
	if !strings.Contains(string(vmd2), "本期未验收") || strings.Contains(string(vmd2), "| 编号 | 任务 |") {
		t.Fatalf("stale verify should not be reused: %s", vmd2)
	}

	d3, _ := setupDeliverProj(t, "", geolib.Today(), []string{"2026-07-27"})
	origRun := report.RunFunc
	called := 0
	report.RunFunc = func(slug string) string {
		called++
		rdir := filepath.Join(d3, slug, "reports", geolib.Today())
		_ = os.MkdirAll(rdir, 0o755)
		_ = os.WriteFile(filepath.Join(rdir, "report.md"), []byte("# 今日报告"), 0o644)
		return filepath.Join(rdir, "report.html")
	}
	defer func() { report.RunFunc = origRun }()
	out3 := Run("x")
	if called != 1 {
		t.Fatalf("expected report.RunFunc called once, got %d", called)
	}
	rep, _ := os.ReadFile(filepath.Join(out3, "01-诊断报告.md"))
	if string(rep) != "# 今日报告" {
		t.Fatalf("unexpected report: %s", rep)
	}
}
