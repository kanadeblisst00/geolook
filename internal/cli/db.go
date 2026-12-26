package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/pg"
)

type ImportStats struct {
	Projects int `json:"projects"`
	States   int `json:"states"`
	Pages    int `json:"pages"`
	Samples  int `json:"samples"`
	Metrics  int `json:"metrics"`
	Verify   int `json:"verify"`
	History  int `json:"history"`
	Jobs     int `json:"jobs"`
}

type ExportStats struct {
	Projects int `json:"projects"`
	States   int `json:"states"`
	Pages    int `json:"pages"`
	Samples  int `json:"samples"`
	Metrics  int `json:"metrics"`
	Verify   int `json:"verify"`
	History  int `json:"history"`
	Jobs     int `json:"jobs"`
}

var stateFileMap = []struct {
	key string
	rel string
}{
	{store.StateAudit, "audit.json"},
	{store.StateTasks, "tasks.json"},
	{store.StateBlueprint, "blueprint.json"},
	{store.StateDistribution, "distribution.json"},
	{store.StateExpand, "expand.json"},
	{store.StateFactcheck, "factcheck.json"},
	{store.StatePublish, "publish.json"},
	{store.StateTodos, "todos.json"},
	{store.StateSite, filepath.Join("evidence", "site.json")},
	{store.StateLint, filepath.Join("assets", "drafts", "_lint.json")},
}

func ImportWorkDir(ctx context.Context, st store.Store, workDir, jobsDir string) (ImportStats, error) {
	var stats ImportStats
	entries, err := os.ReadDir(workDir)
	if err != nil && !os.IsNotExist(err) {
		return stats, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		slug := ent.Name()
		pdir := filepath.Join(workDir, slug)
		cfgPath := filepath.Join(pdir, "geo.json")
		rawCfg, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		var cfg map[string]any
		if err := json.Unmarshal(rawCfg, &cfg); err != nil {
			return stats, fmt.Errorf("parse %s: %w", cfgPath, err)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		if geolib.Str(cfg, "slug") == "" {
			cfg["slug"] = slug
		}
		if err := st.Projects().SaveConfig(ctx, slug, cfg); err != nil {
			return stats, fmt.Errorf("import project %s: %w", slug, err)
		}
		stats.Projects++

		for _, sf := range stateFileMap {
			fp := filepath.Join(pdir, sf.rel)
			data, err := os.ReadFile(fp)
			if err != nil {
				continue
			}
			var val any
			if err := json.Unmarshal(data, &val); err != nil {
				return stats, fmt.Errorf("parse %s: %w", fp, err)
			}
			if err := st.States().SetState(ctx, slug, sf.key, val); err != nil {
				return stats, fmt.Errorf("import state %s/%s: %w", slug, sf.key, err)
			}
			stats.States++
		}

		pagesPath := filepath.Join(pdir, "evidence", "pages.jsonl")
		if _, err := os.Stat(pagesPath); err == nil {
			pages := geolib.ReadJSONL(pagesPath)
			if err := st.Crawl().ReplacePages(ctx, slug, pages); err != nil {
				return stats, fmt.Errorf("import pages %s: %w", slug, err)
			}
			stats.Pages += len(pages)
		}

		sampleFiles, _ := filepath.Glob(filepath.Join(pdir, "samples", "*.jsonl"))
		sort.Strings(sampleFiles)
		for _, f := range sampleFiles {
			date := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			rows := geolib.ReadJSONL(f)
			if err := st.Samples().ReplaceSamplesForDate(ctx, slug, date, rows); err != nil {
				return stats, fmt.Errorf("import samples %s/%s: %w", slug, date, err)
			}
			stats.Samples += len(rows)
		}

		metricFiles, _ := filepath.Glob(filepath.Join(pdir, "metrics", "*.json"))
		sort.Strings(metricFiles)
		for _, f := range metricFiles {
			date := strings.TrimSuffix(filepath.Base(f), ".json")
			m, ok := readJSONMap(f)
			if !ok {
				continue
			}
			if err := st.Snapshots().UpsertMetrics(ctx, slug, date, m); err != nil {
				return stats, fmt.Errorf("import metrics %s/%s: %w", slug, date, err)
			}
			stats.Metrics++
		}

		verifyFiles, _ := filepath.Glob(filepath.Join(pdir, "verify", "*.json"))
		sort.Strings(verifyFiles)
		for _, f := range verifyFiles {
			stamp := strings.TrimSuffix(filepath.Base(f), ".json")
			m, ok := readJSONMap(f)
			if !ok {
				continue
			}
			if err := st.Snapshots().SaveVerify(ctx, slug, stamp, m); err != nil {
				return stats, fmt.Errorf("import verify %s/%s: %w", slug, stamp, err)
			}
			stats.Verify++
		}

		histFiles, _ := filepath.Glob(filepath.Join(pdir, "history", "audit-*.json"))
		sort.Strings(histFiles)
		for _, f := range histFiles {
			date := strings.TrimPrefix(strings.TrimSuffix(filepath.Base(f), ".json"), "audit-")
			m, ok := readJSONMap(f)
			if !ok {
				continue
			}
			if err := st.Snapshots().UpsertAuditHistory(ctx, slug, date, m); err != nil {
				return stats, fmt.Errorf("import history %s/%s: %w", slug, date, err)
			}
			stats.History++
		}
	}

	if jobsDir != "" {
		jobFiles, _ := filepath.Glob(filepath.Join(jobsDir, "*.json"))
		sort.Strings(jobFiles)
		for _, f := range jobFiles {
			m, ok := readJSONMap(f)
			if !ok || geolib.Str(m, "id") == "" {
				continue
			}
			if err := st.Jobs().UpsertJob(ctx, m); err != nil {
				return stats, fmt.Errorf("import job %s: %w", f, err)
			}
			stats.Jobs++
		}
	}
	return stats, nil
}

func ExportWorkDir(ctx context.Context, st store.Store, outWorkDir, outJobsDir string) (ExportStats, error) {
	var stats ExportStats
	projects, err := st.Projects().List(ctx)
	if err != nil {
		return stats, err
	}
	for _, cfg := range projects {
		slug := geolib.Str(cfg, "slug")
		if slug == "" {
			continue
		}
		pdir := filepath.Join(outWorkDir, slug)
		if err := geolib.WriteJSON(filepath.Join(pdir, "geo.json"), cfg); err != nil {
			return stats, err
		}
		stats.Projects++

		for _, sf := range stateFileMap {
			val, ok, err := st.States().GetState(ctx, slug, sf.key)
			if err != nil {
				return stats, err
			}
			if !ok {
				continue
			}
			if err := geolib.WriteJSON(filepath.Join(pdir, sf.rel), val); err != nil {
				return stats, err
			}
			stats.States++
		}

		pages, err := st.Crawl().ListPages(ctx, slug)
		if err != nil {
			return stats, err
		}
		if len(pages) > 0 {
			if err := geolib.WriteJSONL(filepath.Join(pdir, "evidence", "pages.jsonl"), pages); err != nil {
				return stats, err
			}
			stats.Pages += len(pages)
		}

		dates, err := st.Samples().ListSampleDates(ctx, slug)
		if err != nil {
			return stats, err
		}
		for _, d := range dates {
			rows, err := st.Samples().ListSamplesByDate(ctx, slug, d)
			if err != nil {
				return stats, err
			}
			if len(rows) > 0 {
				if err := geolib.WriteJSONL(filepath.Join(pdir, "samples", d+".jsonl"), rows); err != nil {
					return stats, err
				}
				stats.Samples += len(rows)
			}
		}

		metrics, err := st.Snapshots().ListMetrics(ctx, slug)
		if err != nil {
			return stats, err
		}
		for _, m := range metrics {
			if err := geolib.WriteJSON(filepath.Join(pdir, "metrics", m.Date+".json"), m.Data); err != nil {
				return stats, err
			}
			stats.Metrics++
		}

		verifies, err := st.Snapshots().ListVerify(ctx, slug)
		if err != nil {
			return stats, err
		}
		for _, v := range verifies {
			if err := geolib.WriteJSON(filepath.Join(pdir, "verify", v.Date+".json"), v.Data); err != nil {
				return stats, err
			}
			stats.Verify++
		}

		hist, err := st.Snapshots().ListAuditHistory(ctx, slug)
		if err != nil {
			return stats, err
		}
		for _, h := range hist {
			if err := geolib.WriteJSON(filepath.Join(pdir, "history", "audit-"+h.Date+".json"), h.Data); err != nil {
				return stats, err
			}
			stats.History++
		}
	}

	if outJobsDir != "" {
		jobsList, err := st.Jobs().RecentJobs(ctx, "", 10000)
		if err != nil {
			return stats, err
		}
		for _, jb := range jobsList {
			id := geolib.Str(jb, "id")
			if id == "" {
				continue
			}
			if err := geolib.WriteJSON(filepath.Join(outJobsDir, id+".json"), jb); err != nil {
				return stats, err
			}
			stats.Jobs++
		}
	}
	return stats, nil
}

func readJSONMap(path string) (map[string]any, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

func printDBHelp() {
	fmt.Fprintln(geolib.Stdout, `usage: geolook db <subcommand> [options]

PostgreSQL 存储管理与迁移命令:
  migrate   执行内置数据库迁移
  status    查看数据库连接、迁移版本和各表记录数
  import    从本地 work/ 与 .jobs/ 导入结构化数据到 PostgreSQL
  export    从 PostgreSQL 导出结构化数据到本地目录备份`)
}

func runDB(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printDBHelp()
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	sub := args[0]
	rest := args[1:]
	ctx := context.Background()
	st := store.MustDefault()

	switch sub {
	case "migrate":
		if pgSt, ok := st.(*pg.Store); ok {
			if err := pgSt.Migrate(ctx); err != nil {
				fmt.Fprintf(geolib.Stderr, "[geo] 错误：数据库迁移失败：%v\n", err)
				return 1
			}
			vers, err := pgSt.AppliedMigrations(ctx)
			if err != nil {
				fmt.Fprintf(geolib.Stderr, "[geo] 错误：读取迁移记录失败：%v\n", err)
				return 1
			}
			fmt.Fprintf(geolib.Stdout, "[geo] 数据库迁移完成，已应用版本：%s\n", strings.Join(vers, ", "))
			return 0
		}
		fmt.Fprintln(geolib.Stdout, "[geo] 当前存储后端无需迁移")
		return 0

	case "status":
		if err := st.Ping(ctx); err != nil {
			fmt.Fprintf(geolib.Stderr, "[geo] 错误：数据库连接失败：%v\n", err)
			return 1
		}
		if pgSt, ok := st.(*pg.Store); ok {
			vers, _ := pgSt.AppliedMigrations(ctx)
			counts, err := pgSt.TableCounts(ctx)
			if err != nil {
				fmt.Fprintf(geolib.Stderr, "[geo] 错误：统计表行数失败：%v\n", err)
				return 1
			}
			fmt.Fprintln(geolib.Stdout, "后端：PostgreSQL (已连接)")
			fmt.Fprintf(geolib.Stdout, "迁移版本：%s\n", strings.Join(vers, ", "))
			keys := make([]string, 0, len(counts))
			for k := range counts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(geolib.Stdout, "  %-18s %d\n", k, counts[k])
			}
			return 0
		}
		projs, _ := st.Projects().List(ctx)
		fmt.Fprintf(geolib.Stdout, "后端：TestStore (已连接)\n  projects           %d\n", len(projs))
		return 0

	case "import":
		fs := newFlagSet("db import")
		fromWork := fs.String("from-work", geolib.Work, "源 work 目录")
		fromJobs := fs.String("from-jobs", filepath.Join(geolib.Root, ".jobs"), "源 .jobs 目录")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		stats, err := ImportWorkDir(ctx, st, *fromWork, *fromJobs)
		if err != nil {
			fmt.Fprintf(geolib.Stderr, "[geo] 错误：导入失败：%v\n", err)
			return 1
		}
		fmt.Fprintf(geolib.Stdout, "[geo] 导入完成：项目 %d，状态文档 %d，页面 %d，样本 %d，指标 %d，验收 %d，历史 %d，任务 %d\n",
			stats.Projects, stats.States, stats.Pages, stats.Samples, stats.Metrics, stats.Verify, stats.History, stats.Jobs)
		return 0

	case "export":
		fs := newFlagSet("db export")
		toWork := fs.String("to-work", filepath.Join(geolib.Root, "backup-work"), "目标 work 目录")
		toJobs := fs.String("to-jobs", "", "目标 .jobs 目录（可选）")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		stats, err := ExportWorkDir(ctx, st, *toWork, *toJobs)
		if err != nil {
			fmt.Fprintf(geolib.Stderr, "[geo] 错误：导出失败：%v\n", err)
			return 1
		}
		fmt.Fprintf(geolib.Stdout, "[geo] 导出完成 → %s（项目 %d，状态文档 %d，页面 %d，样本 %d，指标 %d，验收 %d，历史 %d，任务 %d）\n",
			*toWork, stats.Projects, stats.States, stats.Pages, stats.Samples, stats.Metrics, stats.Verify, stats.History, stats.Jobs)
		return 0

	default:
		fmt.Fprintf(geolib.Stderr, "[geo] 错误：未知 db 子命令 %q\n", sub)
		printDBHelp()
		return 2
	}
}
