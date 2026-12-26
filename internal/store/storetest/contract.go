package storetest

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kanadeblisst00/geolook/internal/store"
)

func RunContractTests(t *testing.T, newStore func(t *testing.T) store.Store) {
	t.Helper()
	ctx := context.Background()

	t.Run("ProjectsAndRevisions", func(t *testing.T) {
		st := newStore(t)
		for i := 1; i <= 12; i++ {
			cfg := map[string]any{
				"slug":   "demo",
				"market": "cn",
				"brand":  map[string]any{"name": fmt.Sprintf("Demo-%d", i), "site": "https://demo.example.com"},
				"rev":    i,
			}
			if err := st.Projects().SaveConfig(ctx, "demo", cfg); err != nil {
				t.Fatalf("SaveConfig %d: %v", i, err)
			}
		}
		got, err := st.Projects().GetConfig(ctx, "demo")
		if err != nil {
			t.Fatalf("GetConfig: %v", err)
		}
		if got["rev"].(float64) != 12 {
			t.Fatalf("expected rev 12, got %#v", got["rev"])
		}
		revs, err := st.Projects().ListRevisions(ctx, "demo", store.RevisionGeo, 20)
		if err != nil {
			t.Fatalf("ListRevisions: %v", err)
		}
		if len(revs) != 10 {
			t.Fatalf("expected 10 retained revisions, got %d", len(revs))
		}
		if revs[0]["rev"].(float64) != 11 {
			t.Fatalf("expected newest revision rev=11, got %#v", revs[0]["rev"])
		}
		list, err := st.Projects().List(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("List projects failed: len=%d err=%v", len(list), err)
		}
	})

	t.Run("StatesAndTasksRevisions", func(t *testing.T) {
		st := newStore(t)
		if err := st.Projects().SaveConfig(ctx, "demo", map[string]any{"slug": "demo", "brand": map[string]any{"name": "Demo"}}); err != nil {
			t.Fatal(err)
		}
		if err := st.States().SetState(ctx, "demo", store.StateAudit, map[string]any{"avg_score": 82.5}); err != nil {
			t.Fatal(err)
		}
		raw, ok, err := st.States().GetState(ctx, "demo", store.StateAudit)
		if err != nil || !ok {
			t.Fatalf("GetState audit failed: ok=%v err=%v", ok, err)
		}
		if raw.(map[string]any)["avg_score"].(float64) != 82.5 {
			t.Fatalf("unexpected audit: %#v", raw)
		}
		for i := 1; i <= 12; i++ {
			if err := st.States().SaveTasks(ctx, "demo", map[string]any{"tasks": []any{}, "seq": i}); err != nil {
				t.Fatal(err)
			}
		}
		revs, err := st.Projects().ListRevisions(ctx, "demo", store.RevisionTasks, 20)
		if err != nil || len(revs) != 10 || revs[0]["seq"].(float64) != 11 {
			t.Fatalf("unexpected task revisions: len=%d err=%v revs=%#v", len(revs), err, revs)
		}
		summaries, err := st.Projects().ListSummaries(ctx)
		if err != nil || len(summaries) != 1 || summaries[0].Audit["avg_score"].(float64) != 82.5 {
			t.Fatalf("ListSummaries mismatch: %#v err=%v", summaries, err)
		}
	})

	t.Run("CrawlAndSamplesAndSnapshots", func(t *testing.T) {
		st := newStore(t)
		if err := st.Projects().SaveConfig(ctx, "demo", map[string]any{"slug": "demo"}); err != nil {
			t.Fatal(err)
		}
		if err := st.Crawl().ReplacePages(ctx, "demo", []map[string]any{
			{"url": "https://a.example", "status": 200},
			{"url": "https://b.example", "status": 404},
		}); err != nil {
			t.Fatal(err)
		}
		pages, err := st.Crawl().ListPages(ctx, "demo")
		if err != nil || len(pages) != 2 || pages[1]["url"] != "https://b.example" {
			t.Fatalf("ListPages mismatch: %#v err=%v", pages, err)
		}

		r1 := map[string]any{"date": "2026-07-01", "platform": "deepseek", "question_id": "Q1", "round": 1, "sample_mode": "api", "ok": true, "answer": "first"}
		r2 := map[string]any{"date": "2026-07-01", "platform": "deepseek", "question_id": "Q1", "round": 1, "sample_mode": "api", "ok": true, "answer": "second"}
		if err := st.Samples().AppendSamples(ctx, "demo", "2026-07-01", []map[string]any{r1, r2}); err != nil {
			t.Fatal(err)
		}
		rows, err := st.Samples().ListSamplesByDate(ctx, "demo", "2026-07-01")
		if err != nil || len(rows) != 2 || rows[0]["answer"] != "first" || rows[1]["answer"] != "second" {
			t.Fatalf("insertion order violated: %#v err=%v", rows, err)
		}
		key := store.SampleKey(r1)
		d, found, err := st.Samples().UpdateByKey(ctx, "demo", key, func(row map[string]any) bool {
			row["manual_override"] = true
			row["evidence_level"] = "A_override"
			return false
		})
		if err != nil || !found || d != "2026-07-01" {
			t.Fatalf("UpdateByKey failed: d=%s found=%v err=%v", d, found, err)
		}
		_, gotRow, found, err := st.Samples().FindByKey(ctx, "demo", key)
		if err != nil || !found || gotRow["evidence_level"] != "A_override" {
			t.Fatalf("FindByKey failed: %#v found=%v err=%v", gotRow, found, err)
		}
		_, found, err = st.Samples().UpdateByKey(ctx, "demo", key, func(_ map[string]any) bool { return true })
		if err != nil || !found {
			t.Fatalf("Delete via UpdateByKey failed: found=%v err=%v", found, err)
		}
		rowsAfter, _ := st.Samples().ListSamplesByDate(ctx, "demo", "2026-07-01")
		if len(rowsAfter) != 0 {
			t.Fatalf("expected deleted key rows=0, got %d", len(rowsAfter))
		}

		if err := st.Snapshots().UpsertMetrics(ctx, "demo", "2026-07-01", map[string]any{"question_count": 5, "sample_count": 10}); err != nil {
			t.Fatal(err)
		}
		if err := st.Snapshots().UpsertMetrics(ctx, "demo", "2026-07-02", map[string]any{"question_count": 6, "sample_count": 12}); err != nil {
			t.Fatal(err)
		}
		ld, lm, ok, err := st.Snapshots().LatestMetrics(ctx, "demo")
		if err != nil || !ok || ld != "2026-07-02" || lm["sample_count"].(float64) != 12 {
			t.Fatalf("LatestMetrics mismatch: %s %#v ok=%v err=%v", ld, lm, ok, err)
		}
		if err := st.Snapshots().SaveVerify(ctx, "demo", "20260702-100000", map[string]any{"passed": 3}); err != nil {
			t.Fatal(err)
		}
		ls, lv, ok, err := st.Snapshots().LatestVerify(ctx, "demo")
		if err != nil || !ok || ls != "20260702-100000" || lv["passed"].(float64) != 3 {
			t.Fatalf("LatestVerify mismatch: %s %#v ok=%v err=%v", ls, lv, ok, err)
		}
	})

	t.Run("JobsAndSettingsAndLock", func(t *testing.T) {
		st := newStore(t)
		if err := st.Jobs().UpsertJob(ctx, map[string]any{"id": "j1", "slug": "demo", "action": "audit", "status": "running", "pid": 100}); err != nil {
			t.Fatal(err)
		}
		if err := st.Jobs().UpsertJob(ctx, map[string]any{"id": "j2", "slug": "demo", "action": "crawl", "status": "done", "pid": 101}); err != nil {
			t.Fatal(err)
		}
		running, err := st.Jobs().ListRunningJobs(ctx)
		if err != nil || len(running) != 1 || running[0]["id"] != "j1" {
			t.Fatalf("ListRunningJobs mismatch: %#v err=%v", running, err)
		}
		recent, err := st.Jobs().RecentJobs(ctx, "demo", 1)
		if err != nil || len(recent) != 1 || recent[0]["id"] != "j2" {
			t.Fatalf("RecentJobs mismatch: %#v err=%v", recent, err)
		}

		seeded, err := st.Settings().SeedIfEmpty(ctx, map[string]string{"DEEPSEEK_API_KEY": "sk-1", "OPENAI_API_KEY": "sk-2"})
		if err != nil || !seeded {
			t.Fatalf("first SeedIfEmpty failed: seeded=%v err=%v", seeded, err)
		}
		seeded2, err := st.Settings().SeedIfEmpty(ctx, map[string]string{"DEEPSEEK_API_KEY": "sk-overwrite"})
		if err != nil || seeded2 {
			t.Fatalf("second SeedIfEmpty should be no-op: seeded=%v err=%v", seeded2, err)
		}
		if err := st.Settings().SetBatch(ctx, map[string]string{"OPENAI_API_KEY": "", "GEMINI_API_KEY": "gk-1"}); err != nil {
			t.Fatal(err)
		}
		vals, err := st.Settings().List(ctx)
		if err != nil || vals["DEEPSEEK_API_KEY"] != "sk-1" || vals["GEMINI_API_KEY"] != "gk-1" || vals["OPENAI_API_KEY"] != "" {
			t.Fatalf("Settings mismatch: %#v err=%v", vals, err)
		}

		var active, maxSeen int32
		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := st.WithProjectLock(ctx, "demo", func(lctx context.Context) error {
					cur := atomic.AddInt32(&active, 1)
					if cur > atomic.LoadInt32(&maxSeen) {
						atomic.StoreInt32(&maxSeen, cur)
					}
					// Re-entrant lock must not deadlock
					if err := st.WithProjectLock(lctx, "demo", func(context.Context) error { return nil }); err != nil {
						return err
					}
					time.Sleep(5 * time.Millisecond)
					atomic.AddInt32(&active, -1)
					return nil
				})
				if err != nil {
					t.Errorf("WithProjectLock: %v", err)
				}
			}()
		}
		wg.Wait()
		if maxSeen != 1 {
			t.Fatalf("expected exclusive lock maxSeen=1, got %d", maxSeen)
		}
	})
}
