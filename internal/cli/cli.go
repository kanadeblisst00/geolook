package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/audit"
	"github.com/kanadeblisst00/geolook/internal/blueprint"
	"github.com/kanadeblisst00/geolook/internal/bootstrap"
	"github.com/kanadeblisst00/geolook/internal/crawl"
	"github.com/kanadeblisst00/geolook/internal/dashboard"
	"github.com/kanadeblisst00/geolook/internal/deliver"
	"github.com/kanadeblisst00/geolook/internal/deliverables"
	"github.com/kanadeblisst00/geolook/internal/expand"
	"github.com/kanadeblisst00/geolook/internal/generate"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/project"
	"github.com/kanadeblisst00/geolook/internal/publish"
	"github.com/kanadeblisst00/geolook/internal/report"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/pg"
	"github.com/kanadeblisst00/geolook/internal/tasks"
	"github.com/kanadeblisst00/geolook/internal/verify"
)

func printTopHelp() {
	fmt.Fprintln(geolib.Stdout, `usage: geolook [-h] command ...

GEO 自动化管线

commands:
  init          新建项目
  new           ★ 只给一个网址，全自动出三份交付物
  autopilot     对已有项目跑完整引导流程
  bootstrap     从官网正文自动推导品牌事实、竞品与问题库
  deliverables  出三份正式交付物（诊断/优化/执行）
  crawl         抓取官网
  audit         页面 GEO 体检
  sample        API 平台答案采样
  sample-sheet  导出人工/浏览器采样表
  sample-import 导入人工采样表
  report        生成报告
  cycle         抓取→体检→采样→报告 一次跑完
  expand        拓词：百度下拉/Google suggest 扩出真实需求候选题
  plan          诊断结果 → 结构化工单（含验收标准）
  blueprint     GEO 建设蓝图：在哪些平台建、建什么内容、覆盖度多少
  generate      产出可直接部署的资产（llms.txt/JSON-LD/片段/大纲）
  lint          检查 AI 初稿的编造风险（发布/交付前必跑）
  verify        重抓并自动验收工单
  deliver       打包客户交付物
  publish       把成稿/资产发布到已配置的渠道（永远手动触发）
  task          查看或更新单条工单状态
  status        项目进度看板
  serve         完整服务周期：抓取→体检→采样→工单→资产→报告→验收→交付
  ui            启动可观测看板（趋势、工单、信源、验收历史）
  list          列出所有项目
  db            PostgreSQL 存储管理（migrate / status / import / export）`)
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(geolib.Stderr)
	return fs
}

func parseOrExit(fs *flag.FlagSet, args []string) int {
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	return -1
}

func requireFlag(val, name string) bool {
	if strings.TrimSpace(val) == "" {
		fmt.Fprintf(geolib.Stderr, "[geo] 错误：缺少必填参数 --%s\n", name)
		return false
	}
	return true
}

func validateChoice(val, name string, allowed ...string) bool {
	for _, a := range allowed {
		if val == a {
			return true
		}
	}
	fmt.Fprintf(geolib.Stderr, "[geo] 错误：--%s 非法值 %q（可选：%s）\n", name, val, strings.Join(allowed, ", "))
	return false
}

func safeCall(label string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			geolib.Info(fmt.Sprintf("%s：%v", label, r))
		}
	}()
	fn()
}

func ensureStore(cmd string) (func(), error) {
	if store.Default() != nil {
		return func() {}, nil
	}
	geolib.LoadBootstrapEnv("")
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		return nil, fmt.Errorf("未配置 DATABASE_URL，请在环境变量或 .env 中设置 PostgreSQL 连接串（参考 .env.example）")
	}
	maxConns := int32(4)
	if cmd == "ui" {
		maxConns = 20
	}
	ctx := context.Background()
	st, err := pg.Open(ctx, dsn, maxConns)
	if err != nil {
		return nil, fmt.Errorf("连接 PostgreSQL 失败：%w", err)
	}
	if err := st.Migrate(ctx); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("初始化数据库表结构失败：%w", err)
	}
	if err := store.SyncSettings(ctx, st, filepath.Join(geolib.Root, ".env")); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("同步应用配置失败：%w", err)
	}
	store.SetDefault(st)
	return func() {
		_ = st.Close()
		store.SetDefault(nil)
	}, nil
}

func hasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

func Run(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printTopHelp()
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	cmd := args[0]
	rest := args[1:]

	if !hasHelpFlag(rest) && !(cmd == "db" && len(rest) == 0) {
		cleanup, err := ensureStore(cmd)
		if err != nil {
			fmt.Fprintf(geolib.Stderr, "[geo] 错误：%v\n", err)
			return 1
		}
		defer cleanup()
	}

	switch cmd {
	case "init":
		fs := newFlagSet("init")
		u := fs.String("url", "", "官网地址；无自有网站时留空并加 --no-site")
		noSite := fs.Bool("no-site", false, "无自有网站（电商商品/线下品牌/小程序等），需配 --name")
		materials := fs.String("materials", "", "商品/品牌介绍材料：文件路径或直接给文本")
		name := fs.String("name", "", "品牌名")
		slug := fs.String("slug", "", "项目标识")
		market := fs.String("market", "cn", "市场 cn/global/both")
		maxPages := fs.Int("max-pages", 25, "最大抓取页数")
		force := fs.Bool("force", false, "项目已存在时清空重建")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !validateChoice(*market, "market", "cn", "global", "both") {
			return 2
		}
		project.InitProject(project.InitOptions{
			URL: *u, NoSite: *noSite, Materials: *materials, Name: *name,
			Slug: *slug, Market: *market, MaxPages: *maxPages, Force: *force,
		})
		return 0

	case "new":
		fs := newFlagSet("new")
		u := fs.String("url", "", "官网地址")
		name := fs.String("name", "", "品牌名")
		slug := fs.String("slug", "", "项目标识")
		market := fs.String("market", "both", "市场")
		maxPages := fs.Int("max-pages", 25, "最大抓取页数")
		limit := fs.Int("limit", 0, "采样只跑前 N 题")
		noSample := fs.Bool("no-sample", false, "跳过采样")
		skipLLM := fs.Bool("skip-llm", false, "不用 LLM 推导底座")
		draft := fs.Bool("draft", false, "生成初稿")
		draftLimit := fs.Int("draft-limit", 3, "初稿数量上限")
		force := fs.Bool("force", false, "强制覆盖")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*u, "url") || !validateChoice(*market, "market", "cn", "global", "both") {
			return 2
		}
		geolib.Info("═══ 1/9 建项目 ═══")
		cfg := project.InitProject(project.InitOptions{
			URL: *u, Name: *name, Slug: *slug, Market: *market, MaxPages: *maxPages, Force: *force,
		})
		sl := geolib.Str(cfg, "slug")
		geolib.Info("═══ 2/9 抓取官网 ═══")
		crawl.Run(sl, *maxPages, 0.5)
		geolib.Info("═══ 3/9 体检 ═══")
		audit.Run(sl)
		geolib.Info("═══ 4/9 自动推导品牌事实、竞品与问题库 ═══")
		bootstrap.Run(sl, *skipLLM)
		geolib.Info("═══ 5/9 重跑体检（问题库影响对题性评分）═══")
		audit.Run(sl)
		geolib.Info("═══ 6/9 AI 答案采样 ═══")
		if *noSample {
			geolib.Info("跳过：--no-sample")
		} else if qs, _ := geolib.LoadConfig(sl)["questions"].([]any); len(qs) == 0 {
			geolib.Info("跳过：问题库为空")
		} else {
			safeCall("采样跳过", func() { sample.Run(sl, nil, 1, *limit) })
		}
		geolib.Info("═══ 7/9 工单与建设蓝图 ═══")
		tasks.Build(sl)
		blueprint.Build(sl)
		geolib.Info("═══ 8/9 资产与报告 ═══")
		generate.Run(sl, nil, *draft, *draftLimit)
		report.Run(sl)
		geolib.Info("═══ 9/9 三份交付物 + 交付包 ═══")
		deliverables.Run(sl)
		safeCall("验收失败", func() { verify.Run(sl, false) })
		deliver.Run(sl)
		geolib.Info("")
		geolib.Info(fmt.Sprintf("完成。交付物在 work/%s/deliverables/：", sl))
		geolib.Info("  1-GEO诊断报告.html   现在什么样")
		geolib.Info("  2-GEO优化方案.html   应该改成什么样")
		geolib.Info("  3-GEO执行方案.html   谁在什么时候做什么")
		geolib.Info("")
		geolib.Info("下一步：打开工作台核对自动推导的品牌事实与问题库（标「待确认」的需人工补齐）")
		geolib.Info("  geolook ui")
		return 0

	case "autopilot":
		fs := newFlagSet("autopilot")
		slug := fs.String("slug", "", "项目标识")
		limit := fs.Int("limit", 0, "采样问题上限")
		noSample := fs.Bool("no-sample", false, "跳过采样")
		skipLLM := fs.Bool("skip-llm", false, "跳过 LLM")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		cfg := geolib.LoadConfig(*slug)
		geolib.Info("═══ 1/8 抓取官网 ═══")
		crawl.Run(*slug, 0, 0.5)
		geolib.Info("═══ 2/8 体检 ═══")
		audit.Run(*slug)
		if qs, _ := cfg["questions"].([]any); len(qs) == 0 {
			geolib.Info("═══ 3/8 自动推导品牌事实、竞品与问题库 ═══")
			bootstrap.Run(*slug, *skipLLM)
			audit.Run(*slug)
		} else {
			geolib.Info("═══ 3/8 已有问题库，跳过自动推导 ═══")
		}
		geolib.Info("═══ 4/8 AI 答案采样 ═══")
		if *noSample {
			geolib.Info("跳过：--no-sample")
		} else if qs, _ := geolib.LoadConfig(*slug)["questions"].([]any); len(qs) > 0 {
			safeCall("采样跳过", func() { sample.Run(*slug, nil, 1, *limit) })
		}
		geolib.Info("═══ 5/8 工单与建设蓝图 ═══")
		tasks.Build(*slug)
		blueprint.Build(*slug)
		geolib.Info("═══ 6/8 资产与报告 ═══")
		generate.Run(*slug, nil, false, 3)
		report.Run(*slug)
		geolib.Info("═══ 7/8 三份交付物 ═══")
		deliverables.Run(*slug)
		geolib.Info("═══ 8/8 验收与打包 ═══")
		safeCall("验收失败", func() { verify.Run(*slug, false) })
		deliver.Run(*slug)
		geolib.Info("完成。三份交付物在 deliverables/，标「待确认」的品牌事实需人工补齐。")
		return 0

	case "bootstrap":
		fs := newFlagSet("bootstrap")
		slug := fs.String("slug", "", "项目标识")
		skipLLM := fs.Bool("skip-llm", false, "跳过 LLM")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		bootstrap.Run(*slug, *skipLLM)
		return 0

	case "deliverables":
		fs := newFlagSet("deliverables")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		deliverables.Run(*slug)
		return 0

	case "crawl":
		fs := newFlagSet("crawl")
		slug := fs.String("slug", "", "项目标识")
		maxPages := fs.Int("max-pages", 0, "最大抓取页数")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		crawl.Run(*slug, *maxPages, 0.5)
		return 0

	case "audit":
		fs := newFlagSet("audit")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		audit.Run(*slug)
		return 0

	case "sample":
		fs := newFlagSet("sample")
		slug := fs.String("slug", "", "项目标识")
		platforms := fs.String("platforms", "", "逗号分隔平台")
		repeat := fs.Int("repeat", 1, "每题重复采样次数")
		limit := fs.Int("limit", 0, "只跑前 N 个问题")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		var plats []string
		if *platforms != "" {
			plats = strings.Split(*platforms, ",")
		}
		sample.Run(*slug, plats, *repeat, *limit)
		return 0

	case "sample-sheet":
		fs := newFlagSet("sample-sheet")
		slug := fs.String("slug", "", "项目标识")
		intent := fs.String("intent", "", "buyer")
		limit := fs.Int("limit", 0, "每平台最多题数")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		if *intent != "" && *intent != "buyer" {
			fmt.Fprintf(geolib.Stderr, "[geo] 错误：--intent 仅支持 buyer\n")
			return 2
		}
		sample.Sheet(*slug, *intent, *limit)
		return 0

	case "sample-import":
		fs := newFlagSet("sample-import")
		slug := fs.String("slug", "", "项目标识")
		file := fs.String("file", "", "采样表文件")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") || !requireFlag(*file, "file") {
			return 2
		}
		sample.SampleImport(*slug, *file)
		return 0

	case "report":
		fs := newFlagSet("report")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		report.Run(*slug)
		return 0

	case "cycle":
		fs := newFlagSet("cycle")
		slug := fs.String("slug", "", "项目标识")
		maxPages := fs.Int("max-pages", 0, "最大抓取页数")
		limit := fs.Int("limit", 0, "采样问题上限")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		geolib.Info("=== 1/4 抓取 ===")
		crawl.Run(*slug, *maxPages, 0.5)
		geolib.Info("=== 2/4 体检 ===")
		audit.Run(*slug)
		geolib.Info("=== 3/4 采样 ===")
		if qs, _ := geolib.LoadConfig(*slug)["questions"].([]any); len(qs) == 0 {
			geolib.Info("跳过采样：geo.json 里还没有问题库（见 SKILL.md 步骤 2）")
		} else {
			safeCall("采样跳过", func() { sample.Run(*slug, nil, 1, *limit) })
		}
		geolib.Info("=== 4/4 报告 ===")
		report.Run(*slug)
		return 0

	case "expand":
		fs := newFlagSet("expand")
		slug := fs.String("slug", "", "项目标识")
		noLLM := fs.Bool("no-llm", false, "不调 LLM 转写问句")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		expand.Run(*slug, !*noLLM)
		return 0

	case "plan":
		fs := newFlagSet("plan")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		tasks.Build(*slug)
		return 0

	case "blueprint":
		fs := newFlagSet("blueprint")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		blueprint.Build(*slug)
		return 0

	case "generate":
		fs := newFlagSet("generate")
		slug := fs.String("slug", "", "项目标识")
		asset := fs.String("asset", "", "逗号分隔：llms,jsonld,snippets,outlines,attribution")
		draft := fs.Bool("draft", false, "额外调用 LLM 出文章初稿")
		draftLimit := fs.Int("draft-limit", 3, "初稿数量上限")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		var which []string
		if *asset != "" {
			which = strings.Split(*asset, ",")
		}
		generate.Run(*slug, which, *draft, *draftLimit)
		return 0

	case "lint":
		fs := newFlagSet("lint")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		rep := generate.LintAll(*slug)
		filesMap, _ := rep["files"].(map[string][]map[string]any)
		if len(filesMap) == 0 {
			fmt.Fprintln(geolib.Stdout, "没有 AI 初稿可检查（用 generate --draft 生成）")
			return 0
		}
		fmt.Fprintf(geolib.Stdout, "\n检查 %d 份初稿，共 %d 项待核实（高风险 %d 项）\n",
			len(filesMap), geolib.IntVal(rep, "total_issues"), geolib.IntVal(rep, "high"))
		fnames := make([]string, 0, len(filesMap))
		for fn := range filesMap {
			fnames = append(fnames, fn)
		}
		sort.Strings(fnames)
		for _, fn := range fnames {
			issues := filesMap[fn]
			if len(issues) == 0 {
				fmt.Fprintf(geolib.Stdout, "\n  %s：无风险\n", fn)
				continue
			}
			fmt.Fprintf(geolib.Stdout, "\n  %s\n", fn)
			for _, iss := range issues {
				fmt.Fprintf(geolib.Stdout, "    [%s] %s：%s\n", geolib.Str(iss, "level"), geolib.Str(iss, "type"), geolib.Str(iss, "detail"))
				ex := []rune(geolib.Str(iss, "excerpt"))
				if len(ex) > 76 {
					ex = ex[:76]
				}
				fmt.Fprintf(geolib.Stdout, "          …%s\n", string(ex))
			}
		}
		fmt.Fprint(geolib.Stdout, "\n高风险项必须处理后才能发布；未核实数字需补来源与核验日期。\n\n")
		return 0

	case "verify":
		fs := newFlagSet("verify")
		slug := fs.String("slug", "", "项目标识")
		noRecrawl := fs.Bool("no-recrawl", false, "用现有 audit 结果验收，不重新抓站")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		verify.Run(*slug, !*noRecrawl)
		return 0

	case "deliver":
		fs := newFlagSet("deliver")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		deliver.Run(*slug)
		return 0

	case "publish":
		fs := newFlagSet("publish")
		slug := fs.String("slug", "", "项目标识")
		relPath := fs.String("path", "", "content/ 或 assets/ 下的相对路径")
		plat := fs.String("platform", "", "渠道")
		title := fs.String("title", "", "标题")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") || !requireFlag(*relPath, "path") || !requireFlag(*plat, "platform") {
			return 2
		}
		if !validateChoice(*plat, "platform", "github", "wordpress", "wechat_draft", "webhook", "x", "reddit") {
			return 2
		}
		r := publish.Publish(*slug, *plat, *relPath, *title)
		if geolib.BoolVal(r, "ok") {
			msg := geolib.Str(r, "url")
			if msg == "" {
				msg = geolib.Str(r, "note")
			}
			if msg == "" {
				msg = "ok"
			}
			geolib.Info("已发布：" + msg)
		} else {
			geolib.Die("发布失败：" + geolib.Str(r, "error"))
		}
		return 0

	case "task":
		fs := newFlagSet("task")
		slug := fs.String("slug", "", "项目标识")
		id := fs.String("id", "", "工单 ID")
		status := fs.String("status", "", "todo/doing/done/blocked/wontfix")
		note := fs.String("note", "", "备注")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") || !requireFlag(*id, "id") {
			return 2
		}
		if *status != "" {
			if !validateChoice(*status, "status", "todo", "doing", "done", "blocked", "wontfix") {
				return 2
			}
			if _, err := tasks.SetStatus(*slug, *id, *status, *note); err != nil {
				geolib.Die(err.Error())
			}
		} else {
			data := tasks.Load(*slug)
			var found map[string]any
			for _, t := range tasks.TasksSlice(data) {
				if geolib.Str(t, "id") == *id {
					found = t
					break
				}
			}
			if found == nil {
				geolib.Die("找不到工单 " + *id)
			}
			b, _ := geolib.MarshalJSONIndent(found)
			fmt.Fprintln(geolib.Stdout, string(b))
		}
		return 0

	case "status":
		fs := newFlagSet("status")
		slug := fs.String("slug", "", "项目标识")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		cfg := geolib.LoadConfig(*slug)
		audRaw, _, _ := store.MustDefault().States().GetState(context.Background(), *slug, store.StateAudit)
		aud, _ := audRaw.(map[string]any)
		if aud == nil {
			aud = map[string]any{}
		}
		data := tasks.Load(*slug)
		s := geolib.MapVal(data, "summary")
		b := geolib.MapVal(cfg, "brand")
		avgVal := aud["avg_score"]
		if avgVal == nil {
			avgVal = "—"
		}
		pageVal := aud["page_count"]
		if pageVal == nil {
			pageVal = "—"
		}
		fmt.Fprintf(geolib.Stdout, "\n%s  (%v)  %s\n", geolib.Str(b, "name"), cfg["market"], geolib.Str(b, "site"))
		fmt.Fprintf(geolib.Stdout, "  站点均分 %v  页面 %v  工单 %d 条（可自动验收 %d）\n",
			avgVal, pageVal, geolib.IntVal(s, "total"), geolib.IntVal(s, "auto_verifiable"))
		tSlice := tasks.TasksSlice(data)
		if len(tSlice) == 0 {
			fmt.Fprint(geolib.Stdout, "  还没有工单，运行 plan 生成\n\n")
			return 0
		}
		marks := map[string]string{"done": "✓", "doing": "◐", "blocked": "✗", "wontfix": "—"}
		for _, pri := range []string{"P0", "P1", "P2"} {
			var rows []map[string]any
			done := 0
			for _, t := range tSlice {
				if geolib.Str(t, "priority") == pri {
					rows = append(rows, t)
					if geolib.Str(t, "status") == "done" {
						done++
					}
				}
			}
			if len(rows) == 0 {
				continue
			}
			fmt.Fprintf(geolib.Stdout, "\n  %s  %d/%d 完成\n", pri, done, len(rows))
			sort.SliceStable(rows, func(i, j int) bool {
				ti := geolib.Str(rows[i], "status") != "todo"
				tj := geolib.Str(rows[j], "status") != "todo"
				if ti != tj {
					return !ti
				}
				return geolib.Str(rows[i], "package") < geolib.Str(rows[j], "package")
			})
			for _, t := range rows {
				mk := marks[geolib.Str(t, "status")]
				if mk == "" {
					mk = "·"
				}
				fmt.Fprintf(geolib.Stdout, "    %s %s [%s/%s/%s] %s\n",
					mk, geolib.Str(t, "id"), geolib.Str(t, "package"),
					geolib.Str(t, "owner"), geolib.Str(t, "market"), geolib.Str(t, "title"))
			}
		}
		fmt.Fprintln(geolib.Stdout)
		return 0

	case "serve":
		fs := newFlagSet("serve")
		slug := fs.String("slug", "", "项目标识")
		maxPages := fs.Int("max-pages", 0, "最大抓取页数")
		limit := fs.Int("limit", 0, "采样只跑前 N 个问题")
		noSample := fs.Bool("no-sample", false, "跳过采样")
		draft := fs.Bool("draft", false, "额外生成文章初稿")
		draftLimit := fs.Int("draft-limit", 3, "初稿数量上限")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		if !requireFlag(*slug, "slug") {
			return 2
		}
		geolib.Info("═══ 1/7 抓取 ═══")
		crawl.Run(*slug, *maxPages, 0.5)
		geolib.Info("═══ 2/7 体检 ═══")
		audit.Run(*slug)
		geolib.Info("═══ 3/7 AI 答案采样 ═══")
		if qs, _ := geolib.LoadConfig(*slug)["questions"].([]any); len(qs) == 0 {
			geolib.Info("跳过：问题库为空（见 SKILL.md 步骤 2）")
		} else if *noSample {
			geolib.Info("跳过：--no-sample")
		} else {
			safeCall("采样跳过", func() { sample.Run(*slug, nil, 1, *limit) })
		}
		safeCall("拓词跳过", func() { expand.Run(*slug, true) })
		geolib.Info("═══ 4/7 生成工单与建设蓝图 ═══")
		tasks.Build(*slug)
		blueprint.Build(*slug)
		geolib.Info("═══ 5/7 生成资产 ═══")
		generate.Run(*slug, nil, *draft, *draftLimit)
		geolib.Info("═══ 6/7 报告 ═══")
		report.Run(*slug)
		geolib.Info("═══ 7/7 验收上期工单 ═══")
		verify.Run(*slug, false)
		geolib.Info("═══ 打包交付 ═══")
		deliver.Run(*slug)
		return 0

	case "ui":
		fs := newFlagSet("ui")
		port := fs.Int("port", 8765, "端口")
		noOpen := fs.Bool("no-open", false, "不自动打开浏览器")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		dashboard.Run(*port, !*noOpen, "", "")
		return 0

	case "list":
		fs := newFlagSet("list")
		if rc := parseOrExit(fs, rest); rc >= 0 {
			return rc
		}
		projects, err := store.MustDefault().Projects().List(context.Background())
		if err != nil {
			fmt.Fprintf(geolib.Stderr, "[geo] 错误：读取项目列表失败：%v\n", err)
			return 1
		}
		if len(projects) == 0 {
			fmt.Fprintln(geolib.Stdout, "还没有任何项目")
			return 0
		}
		for _, cfg := range projects {
			slug := geolib.Str(cfg, "slug")
			reports, _ := filepath.Glob(filepath.Join(geolib.Work, slug, "reports", "2*"))
			sort.Strings(reports)
			last := "—"
			if len(reports) > 0 {
				last = filepath.Base(reports[len(reports)-1])
			}
			bname := geolib.Str(geolib.MapVal(cfg, "brand"), "name")
			qs, _ := cfg["questions"].([]any)
			fmt.Fprintf(geolib.Stdout, "%-20s %-22s 问题 %3d  最近报告 %s\n", slug, bname, len(qs), last)
		}
		return 0

	case "db":
		return runDB(rest)

	default:
		fmt.Fprintf(geolib.Stderr, "[geo] 错误：未知命令 %q\n", cmd)
		printTopHelp()
		return 2
	}
}
