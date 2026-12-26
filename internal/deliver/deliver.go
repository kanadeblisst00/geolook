package deliver

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/report"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/tasks"
)

var StatusCN = map[string]string{
	"todo": "待开始", "doing": "进行中", "done": "已完成", "blocked": "受阻", "wontfix": "不做",
}

var PrioNote = map[string]string{
	"P0": "阻塞项，不做后面全白做", "P1": "主要收益来源", "P2": "长尾与扩量",
}

func TasksTableMD(data map[string]any, market string) string {
	var rows []map[string]any
	for _, t := range tasks.TasksSlice(data) {
		mk := geolib.Str(t, "market")
		if market == "" || mk == market || mk == "both" {
			rows = append(rows, t)
		}
	}
	if len(rows) == 0 {
		return "_本市场暂无工单_\n"
	}
	sort.SliceStable(rows, func(i, j int) bool {
		pi, pj := geolib.Str(rows[i], "priority"), geolib.Str(rows[j], "priority")
		if pi != pj {
			return pi < pj
		}
		return geolib.Str(rows[i], "package") < geolib.Str(rows[j], "package")
	})
	L := []string{
		"| 编号 | 优先级 | 工作包 | 任务 | 负责 | 工作量 | 窗口 | 验收标准 | 状态 |",
		"|---|---|---|---|---|---|---|---|---|",
	}
	for _, t := range rows {
		eff := geolib.Str(t, "effort")
		if v, ok := tasks.Effort[eff]; ok {
			eff = v
		}
		st := geolib.Str(t, "status")
		if v, ok := StatusCN[st]; ok {
			st = v
		}
		accDesc := geolib.Str(geolib.MapVal(t, "acceptance"), "desc")
		L = append(L, fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s |",
			geolib.Str(t, "id"), geolib.Str(t, "priority"), geolib.Str(t, "package"), report.Cell(t["title"]),
			geolib.Str(t, "owner"), eff, geolib.Str(t, "window"), report.Cell(accDesc), st))
	}
	return strings.Join(L, "\n")
}

func TasksCSV(data map[string]any, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, _ = f.Write([]byte{0xEF, 0xBB, 0xBF}) // utf-8-sig BOM
	w := csv.NewWriter(f)
	_ = w.Write([]string{"编号", "优先级", "工作包", "市场", "任务", "为什么要做", "具体动作",
		"负责角色", "工作量", "时间窗口", "验收标准", "验收方式", "状态", "影响页面数"})
	rows := append([]map[string]any(nil), tasks.TasksSlice(data)...)
	sort.SliceStable(rows, func(i, j int) bool {
		pi, pj := geolib.Str(rows[i], "priority"), geolib.Str(rows[j], "priority")
		if pi != pj {
			return pi < pj
		}
		return geolib.Str(rows[i], "package") < geolib.Str(rows[j], "package")
	})
	for _, t := range rows {
		eff := geolib.Str(t, "effort")
		if v, ok := tasks.Effort[eff]; ok {
			eff = v
		}
		acc := geolib.MapVal(t, "acceptance")
		accMode := "人工"
		if geolib.Str(acc, "type") == "auto" {
			accMode = "自动"
		}
		st := geolib.Str(t, "status")
		if v, ok := StatusCN[st]; ok {
			st = v
		}
		_ = w.Write([]string{
			geolib.Str(t, "id"), geolib.Str(t, "priority"), geolib.Str(t, "package"), geolib.Str(t, "market"),
			geolib.Str(t, "title"), geolib.Str(t, "why"), geolib.Str(t, "action"), geolib.Str(t, "owner"),
			eff, geolib.Str(t, "window"), geolib.Str(acc, "desc"), accMode, st,
			fmt.Sprintf("%d", len(geolib.SliceStr(t["affected"]))),
		})
	}
	w.Flush()
	return w.Error()
}

func OverviewMD(cfg, aud, metrics, data, vrep map[string]any, notes []string) string {
	b := geolib.MapVal(cfg, "brand")
	s := geolib.MapVal(data, "summary")
	mkMap := map[string]string{"cn": "国内", "global": "海外", "both": "国内 + 海外"}
	mk := mkMap[geolib.Str(cfg, "market")]
	if mk == "" {
		mk = geolib.Str(cfg, "market")
	}
	L := []string{
		fmt.Sprintf("# %s · GEO 服务交付 · %s", geolib.Str(b, "name"), geolib.Today()), "",
		fmt.Sprintf("- 服务范围：**%s** AI 搜索可见性", mk),
		fmt.Sprintf("- 官网：%s", geolib.Str(b, "site")),
		fmt.Sprintf("- 本期抓取：%v 页，站点均分 **%v**", aud["page_count"], aud["avg_score"]), "",
	}
	if metrics != nil {
		plats := geolib.MapVal(metrics, "platforms")
		L = append(L, fmt.Sprintf("- AI 答案采样：%v 条（%s），覆盖 %d 个平台端",
			metrics["sample_count"], geolib.Str(metrics, "date"), len(plats)))
	}
	byPrio := geolib.MapVal(s, "by_priority")
	byStat := geolib.MapVal(s, "by_status")
	var statParts []string
	for _, k := range []string{"todo", "doing", "done", "blocked", "wontfix"} {
		if v := geolib.IntVal(byStat, k); v > 0 {
			statParts = append(statParts, fmt.Sprintf("%s %d", StatusCN[k], v))
		}
	}
	L = append(L, "", "## 本期交付物", "",
		"| 文件 | 内容 |", "|---|---|",
		"| `01-诊断报告.html` | 站点技术底座、页面逐项体检、AI 答案可见性、与全国大盘对照 |",
		"| `02-执行方案.md` | 30/60/90 天路线、六个工作包、资源取舍建议 |",
		"| `03-工单表.html` / `.csv` | 可直接分派的任务，含负责角色、工作量、验收标准 |",
		"| `04-验收表.html` | 上一期工单的自动验收结果（做没做完不靠口头确认） |",
		"| `05-初稿风险清单.html` | AI 初稿里需人工核实的内容（有初稿时才有此项） |",
		"| `06-建设地图.html` | **在哪些平台建设、建什么内容、当前覆盖度** |",
		"| `assets/` | 可直接部署的资产：llms.txt、JSON-LD、HTML 片段、内容大纲与初稿 |",
		"", "## 工单概览", "",
		fmt.Sprintf("- 总数 **%d** 条，其中可**自动验收** %d 条", geolib.IntVal(s, "total"), geolib.IntVal(s, "auto_verifiable")),
		fmt.Sprintf("- 优先级：P0 %d（%s）／P1 %d（%s）／P2 %d（%s）",
			geolib.IntVal(byPrio, "P0"), PrioNote["P0"],
			geolib.IntVal(byPrio, "P1"), PrioNote["P1"],
			geolib.IntVal(byPrio, "P2"), PrioNote["P2"]),
		"- 进度："+strings.Join(statParts, "、"), "",
	)
	if byPkg := geolib.MapVal(s, "by_package"); len(byPkg) > 0 {
		L = append(L, "按工作包分布：", "")
		for _, pkg := range tasks.Packages {
			if v := geolib.IntVal(byPkg, pkg); v > 0 {
				L = append(L, fmt.Sprintf("- %s：%d 条", pkg, v))
			}
		}
		L = append(L, "")
	}
	if vrep != nil {
		p, f, m := 0, 0, 0
		if res, ok := vrep["results"].([]any); ok {
			for _, rr := range res {
				r, _ := rr.(map[string]any)
				switch geolib.Str(r, "verdict") {
				case "通过":
					p++
				case "未达标":
					f++
				case "待人工":
					m++
				}
			}
		}
		L = append(L, "## 上期验收", "",
			fmt.Sprintf("自动验收：**通过 %d** ／ 未达标 %d ／ 需人工确认 %d", p, f, m), "")
	}
	if len(notes) > 0 {
		L = append(L, "## 本期数据口径说明", "")
		for _, n := range notes {
			L = append(L, "- "+n)
		}
		L = append(L, "")
	}
	L = append(L, "## 怎么用这份交付", "",
		"1. 先看 `01-诊断报告.html` 的「结论先行」和「本期待办」两节",
		"2. 把 `03-工单表.csv` 导入你们的项目管理工具，按负责角色分派",
		"3. `assets/` 里的文件可以直接交给开发部署（llms.txt、JSON-LD、HTML 片段）",
		"4. `assets/outlines/` 是内容大纲，交给内容团队按骨架写；`assets/drafts/` 是 AI 初稿，**必须先按 `05-初稿风险清单` 逐条核实后才能发布**——AI 会为了填满表格而编造竞品名和参数",
		"5. 下一期我们会重跑体检与采样，自动验收哪些工单真的达标了",
		"", "## 服务边界", "",
		"- GEO 提升的是**被引用的概率**，不承诺任何平台一定会引用某个页面",
		"- 所有品牌事实、客户案例、价格与资质都必须有来源；无法核实的一律标注「待确认」，我们不会代为编造",
		"- AI 答案采样存在天然波动，单期指标变化需结合基线窗口与对照组解读，默认只作「观察相关」而非因果结论",
		"- 采样遵守各平台服务条款，不做批量滥采、不模拟登录", "")
	return strings.Join(L, "\n")
}

func Readme(cfg, _ map[string]any, notes []string) string {
	b := geolib.MapVal(cfg, "brand")
	extra := ""
	if len(notes) > 0 {
		var lines []string
		for _, n := range notes {
			lines = append(lines, "- "+n)
		}
		extra = "\n## 本期数据口径说明\n\n" + strings.Join(lines, "\n") + "\n"
	}
	site := strings.TrimRight(geolib.Str(b, "site"), "/")
	return fmt.Sprintf(`# 交付说明

本目录是 **%s** 的 GEO（生成式引擎优化）服务第 %s 期交付。
%s
## 目录结构

`+"```"+`
index.html            ← 先看这个
01-诊断报告.html/.md
02-执行方案.md
03-工单表.html/.csv
04-验收表.html
assets/
  llms.txt            部署到网站根目录
  llms.en.txt         英文版（面向海外 AI）
  jsonld/             按页面类型贴进 <head>
  snippets/           定义块与 FAQ 块的 HTML
  outlines/           每个目标问题一份内容大纲
  drafts/             AI 初稿（需人工核实）
`+"```"+`

## 部署顺序建议

1. **先做 P0**：这些是「门票问题」，不解决的话后面所有内容投入都收不到效果
2. `+"`assets/llms.txt`"+` → 传到 `+"`%s/llms.txt`"+`
3. `+"`assets/jsonld/*.json`"+` → 按页面类型贴进对应页面的 `+"`<head>`"+`，注意把 `+"`<填…>`"+` 占位替换掉
4. `+"`assets/snippets/definition.*.html`"+` → 首屏口号下方（口号保留，不影响转化）
5. `+"`assets/snippets/faq.*.html`"+` → **注意答案必须在静态 HTML 里可见**，不要用纯 JS 折叠

## 下一期

重跑体检与采样后会自动验收工单。建议节奏：**页面体检每周，AI 答案采样每两周**。
采样过密看不出信号（指标本身有噪声），过疏则发现问题太晚。

## 一致性纪律

品牌的一句话定义必须在这四处**逐字一致**：官网首屏、关于页、JSON-LD `+"`description`"+`、`+"`llms.txt`"+`。
不一致是 AI 描述品牌出现漂移的头号原因。
`, geolib.Str(b, "name"), geolib.Today(), extra, site)
}

func Run(slug string) string {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	pdir := geolib.ProjectDir(slug)
	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if len(aud) == 0 {
		geolib.Die("缺 audit 数据，先跑一次 cycle")
	}
	data := tasks.Load(slug)
	tasksList := tasks.TasksSlice(data)
	if len(tasksList) == 0 {
		geolib.Die("还没有工单，先运行：geolook plan --slug " + slug)
	}

	_, metrics, _, _ := st.Snapshots().LatestMetrics(ctx, slug)
	_, vrep, _, _ := st.Snapshots().LatestVerify(ctx, slug)

	auditDate := geolib.Str(aud, "audited_at")
	if len(auditDate) > 10 {
		auditDate = auditDate[:10]
	}
	var notes []string
	vrepDate := ""
	if vrep != nil {
		vrepDate = geolib.Str(vrep, "verified_at")
		if len(vrepDate) > 10 {
			vrepDate = vrepDate[:10]
		}
	}
	unverified := vrep == nil || (auditDate != "" && vrepDate < auditDate)
	if unverified {
		if vrep == nil {
			notes = append(notes, "本期未验收：尚无验收记录")
		} else {
			notes = append(notes, fmt.Sprintf("本期未验收：最近验收日期 %s，早于本期体检日期 %s", vrepDate, auditDate))
		}
	}

	today := geolib.Today()
	out := filepath.Join(pdir, "delivery", today)
	_ = os.RemoveAll(out)
	_ = os.MkdirAll(out, 0o755)

	// 01 诊断报告
	reports, _ := filepath.Glob(filepath.Join(pdir, "reports", "2*"))
	sort.Strings(reports)
	if auditDate != "" && auditDate == today && (len(reports) == 0 || filepath.Base(reports[len(reports)-1]) != auditDate) {
		func() {
			defer func() {
				if r := recover(); r != nil {
					geolib.Info(fmt.Sprintf("补跑诊断报告失败：%v", r))
				}
			}()
			report.RunFunc(slug)
			reports, _ = filepath.Glob(filepath.Join(pdir, "reports", "2*"))
			sort.Strings(reports)
		}()
	}
	if len(reports) > 0 {
		latest := reports[len(reports)-1]
		lname := filepath.Base(latest)
		if auditDate != "" && lname != auditDate {
			notes = append(notes, fmt.Sprintf("诊断报告日期 %s，本期体检日期 %s，报告内容基于 %s 的数据", lname, auditDate, lname))
		}
		for _, pair := range [][2]string{{"report.html", "01-诊断报告.html"}, {"report.md", "01-诊断报告.md"}} {
			_ = copyFile(filepath.Join(latest, pair[0]), filepath.Join(out, pair[1]))
		}
	}

	// 02 执行方案
	_ = copyFile(filepath.Join(pdir, "plan.md"), filepath.Join(out, "02-执行方案.md"))

	// 03 工单表
	bname := geolib.Str(geolib.MapVal(cfg, "brand"), "name")
	mk := geolib.Str(cfg, "market")
	if mk == "" {
		mk = "cn"
	}
	md := []string{
		fmt.Sprintf("# %s · GEO 执行工单 · %s", bname, today), "",
		"每条工单都有负责角色和验收标准。标「自动」的验收项由系统重抓后判定，不靠口头确认。", "",
	}
	if mk == "both" {
		md = append(md, "## 国内市场 + 通用", "", TasksTableMD(data, "cn"), "", "## 海外市场", "", TasksTableMD(data, "global"), "")
	} else {
		md = append(md, TasksTableMD(data, ""), "")
	}
	md = append(md, "## 工单明细", "")
	sortedTasks := append([]map[string]any(nil), tasksList...)
	sort.SliceStable(sortedTasks, func(i, j int) bool {
		pi, pj := geolib.Str(sortedTasks[i], "priority"), geolib.Str(sortedTasks[j], "priority")
		if pi != pj {
			return pi < pj
		}
		return geolib.Str(sortedTasks[i], "package") < geolib.Str(sortedTasks[j], "package")
	})
	for _, t := range sortedTasks {
		eff := geolib.Str(t, "effort")
		if v, ok := tasks.Effort[eff]; ok {
			eff = v
		}
		acc := geolib.MapVal(t, "acceptance")
		accMode := "人工"
		if geolib.Str(acc, "type") == "auto" {
			accMode = "自动"
		}
		st := geolib.Str(t, "status")
		if v, ok := StatusCN[st]; ok {
			st = v
		}
		md = append(md,
			fmt.Sprintf("### %s · %s", geolib.Str(t, "id"), geolib.Str(t, "title")), "",
			fmt.Sprintf("- 优先级 **%s** ｜ 工作包 %s ｜ 市场 %s ｜ 负责 %s ｜ 工作量 %s ｜ 窗口 %s",
				geolib.Str(t, "priority"), geolib.Str(t, "package"), geolib.Str(t, "market"),
				geolib.Str(t, "owner"), eff, geolib.Str(t, "window")),
			"- **为什么要做**："+geolib.Str(t, "why"),
			"- **具体动作**："+geolib.Str(t, "action"),
			fmt.Sprintf("- **验收标准**（%s）：%s", accMode, geolib.Str(acc, "desc")),
			"- 当前状态："+st,
		)
		if aff := geolib.SliceStr(t["affected"]); len(aff) > 0 {
			lim := aff
			if len(lim) > 3 {
				lim = lim[:3]
			}
			md = append(md, fmt.Sprintf("- 影响 %d 个页面，前 3 个：%s", len(aff), strings.Join(lim, "、")))
		}
		md = append(md, "")
	}
	tasksMD := strings.Join(md, "\n")
	_ = os.WriteFile(filepath.Join(out, "03-工单表.md"), []byte(tasksMD), 0o644)
	s := geolib.MapVal(data, "summary")
	byPrio := geolib.MapVal(s, "by_priority")
	byStat := geolib.MapVal(s, "by_status")
	_ = os.WriteFile(filepath.Join(out, "03-工单表.html"), []byte(report.BuildHTML(bname+" GEO 工单表", tasksMD, []report.Card{
		{K: "工单总数", V: fmt.Sprintf("%d", geolib.IntVal(s, "total"))},
		{K: "P0", V: fmt.Sprintf("%d", geolib.IntVal(byPrio, "P0"))},
		{K: "可自动验收", V: fmt.Sprintf("%d", geolib.IntVal(s, "auto_verifiable"))},
		{K: "已完成", V: fmt.Sprintf("%d", geolib.IntVal(byStat, "done"))},
	})), 0o644)
	_ = TasksCSV(data, filepath.Join(out, "03-工单表.csv"))

	// 04 验收表
	if vrep != nil && !unverified {
		vm := []string{
			fmt.Sprintf("# 工单验收表 · %s", vrepDate), "",
			fmt.Sprintf("重抓后站点均分 **%v**；本次状态变更 %v 条。", vrep["audit_avg_score"], vrep["changed"]), "",
			"| 编号 | 任务 | 优先级 | 验收结论 | 依据 |", "|---|---|---|---|---|",
		}
		passCnt, failCnt, manCnt := 0, 0, 0
		if res, ok := vrep["results"].([]any); ok {
			for _, rr := range res {
				r, _ := rr.(map[string]any)
				vd := geolib.Str(r, "verdict")
				switch vd {
				case "通过":
					passCnt++
				case "未达标":
					failCnt++
				case "待人工":
					manCnt++
				}
				vm = append(vm, fmt.Sprintf("| %s | %s | %s | %s | %s |",
					geolib.Str(r, "id"), report.Cell(r["title"]), geolib.Str(r, "priority"), vd, report.Cell(r["note"])))
			}
		}
		vm = append(vm, "", "> 「待人工」表示该项无法由程序判定（例如词条是否通过审核），需要人工确认后手动标记完成。", "")
		vmd := strings.Join(vm, "\n")
		_ = os.WriteFile(filepath.Join(out, "04-验收表.md"), []byte(vmd), 0o644)
		_ = os.WriteFile(filepath.Join(out, "04-验收表.html"), []byte(report.BuildHTML(bname+" 工单验收表", vmd, []report.Card{
			{K: "通过", V: fmt.Sprintf("%d", passCnt)},
			{K: "未达标", V: fmt.Sprintf("%d", failCnt)},
			{K: "待人工", V: fmt.Sprintf("%d", manCnt)},
		})), 0o644)
	} else {
		reason := "尚无验收记录"
		if vrep != nil {
			ad := auditDate
			if ad == "" {
				ad = "未知"
			}
			reason = fmt.Sprintf("最近一次验收日期为 %s，早于本期体检日期 %s", vrepDate, ad)
		}
		vmd := strings.Join([]string{
			fmt.Sprintf("# 工单验收表 · %s", today), "",
			fmt.Sprintf("**本期未验收**：%s。", reason), "",
			"验收需在本期体检之后重抓判定；本包不展示旧验收结果，以免与本期数据混淆。", "",
		}, "\n")
		_ = os.WriteFile(filepath.Join(out, "04-验收表.md"), []byte(vmd), 0o644)
		_ = os.WriteFile(filepath.Join(out, "04-验收表.html"), []byte(report.BuildHTML(bname+" 工单验收表", vmd, []report.Card{
			{K: "状态", V: "本期未验收"},
		})), 0o644)
	}

	// 05 初稿风险清单
	lintRaw, _, _ := st.States().GetState(ctx, slug, store.StateLint)
	lint, _ := lintRaw.(map[string]any)
	if lint == nil {
		lint, _ = geolib.ReadJSON(filepath.Join(pdir, "assets", "drafts", "_lint.json"), nil).(map[string]any)
	}
	if lint != nil && geolib.IntVal(lint, "total_issues") > 0 {
		filesMap := geolib.MapVal(lint, "files")
		lm := []string{
			fmt.Sprintf("# AI 初稿风险清单 · %s", today), "",
			fmt.Sprintf("本期共生成 %d 份 AI 初稿，自动检查出 **%d 项**需人工核实的内容，其中**高风险 %d 项**。",
				len(filesMap), geolib.IntVal(lint, "total_issues"), geolib.IntVal(lint, "high")), "",
			"> **这些初稿在核实完成前不得发布。** AI 会为了把表格填满而编造竞品名、",
			"> 竞品参数和市场数据——这类内容一旦发出去，损害的是品牌可信度，",
			"> 而可信度正是 GEO 的全部基础。", "",
			"| 文件 | 风险等级 | 类型 | 说明 | 原文片段 |", "|---|---|---|---|---|",
		}
		var fnames []string
		for fn := range filesMap {
			fnames = append(fnames, fn)
		}
		sort.Strings(fnames)
		for _, fn := range fnames {
			if issList, ok := filesMap[fn].([]any); ok {
				for _, ii := range issList {
					iss, _ := ii.(map[string]any)
					exR := []rune(geolib.Str(iss, "excerpt"))
					if len(exR) > 60 {
						exR = exR[:60]
					}
					lm = append(lm, fmt.Sprintf("| `%s` | %s | %s | %s | %s |",
						fn, geolib.Str(iss, "level"), geolib.Str(iss, "type"),
						report.Cell(iss["detail"]), report.Cell(string(exR))))
				}
			}
		}
		lm = append(lm, "", "## 处理方式", "",
			"- **高风险**：直接删除或替换成真实信息。占位竞品名一律删掉",
			"- **中风险（未核实数字）**：能核实的补上来源与核验日期；不能核实的删掉或改写成「待补」",
			"- **低风险（年份）**：统一改成当前年份", "")
		lmd := strings.Join(lm, "\n")
		_ = os.WriteFile(filepath.Join(out, "05-初稿风险清单.md"), []byte(lmd), 0o644)
		_ = os.WriteFile(filepath.Join(out, "05-初稿风险清单.html"), []byte(report.BuildHTML(bname+" AI 初稿风险清单", lmd, []report.Card{
			{K: "初稿数", V: fmt.Sprintf("%d", len(filesMap))},
			{K: "待核实项", V: fmt.Sprintf("%d", geolib.IntVal(lint, "total_issues"))},
			{K: "高风险", V: fmt.Sprintf("%d", geolib.IntVal(lint, "high"))},
		})), 0o644)
	}

	// 06 建设地图
	bpRaw, _, _ := st.States().GetState(ctx, slug, store.StateBlueprint)
	bp, _ := bpRaw.(map[string]any)
	if bp != nil {
		cov := geolib.MapVal(bp, "coverage")
		bm := []string{
			fmt.Sprintf("# GEO 建设地图 · %s", today), "",
			"回答两个问题：品牌要在**哪些平台**建设、每个平台**建什么内容**。", "",
			fmt.Sprintf("- 渠道覆盖：**%d/%d**（P0/P1 关键渠道 %d/%d）",
				geolib.IntVal(cov, "channel_covered"), geolib.IntVal(cov, "channel_total"),
				geolib.IntVal(cov, "p0p1_covered"), geolib.IntVal(cov, "p0p1_total")),
			fmt.Sprintf("- 内容承接：**%d/%d** 个目标问题已有成稿",
				geolib.IntVal(cov, "content_done"), geolib.IntVal(cov, "content_total")), "",
			"> 渠道优先级不是主观排的——每条都带着 CN-GEO 数据集 187,818 条去重引用实算出的",
			"> 全国引用量与平均引用位置。「引用位置」越小表示在 AI 答案里出现得越靠前。", "",
			"## 一、在哪些平台建设", "",
		}
		prioNotes := map[string]string{"P0": "地基，不做后面全白做", "P1": "主要收益来源", "P2": "扩量"}
		for _, pri := range []string{"P0", "P1", "P2"} {
			var rows []map[string]any
			covN := 0
			if chs, ok := bp["channels"].([]any); ok {
				for _, cc := range chs {
					c, _ := cc.(map[string]any)
					if geolib.Str(c, "priority") == pri {
						rows = append(rows, c)
						if geolib.BoolVal(c, "covered") {
							covN++
						}
					}
				}
			}
			if len(rows) == 0 {
				continue
			}
			bm = append(bm, fmt.Sprintf("### %s · %s（已覆盖 %d/%d）", pri, prioNotes[pri], covN, len(rows)), "",
				"| 渠道 | 状态 | 建什么 | 建多少 | 节奏 | 负责 | 数据依据 |",
				"|---|---|---|---|---|---|---|")
			for _, c := range rows {
				var ev []string
				if nat := geolib.IntVal(c, "national"); nat > 0 {
					ev = append(ev, fmt.Sprintf("全国引用 %s", formatCommaInt(nat)))
				}
				if pos := c["position"]; pos != nil {
					ev = append(ev, fmt.Sprintf("引用位置 %v", pos))
				}
				if pl := geolib.IntVal(c, "platforms"); pl > 0 {
					ev = append(ev, fmt.Sprintf("覆盖 %d 端", pl))
				}
				evStr := strings.Join(ev, "；")
				if evStr == "" {
					evStr = "—"
				}
				stLbl := "缺口"
				if geolib.BoolVal(c, "covered") {
					stLbl = "✓ 已被引用"
				}
				bm = append(bm, fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s |",
					report.Cell(c["name"]), stLbl, report.Cell(strings.Join(geolib.SliceStr(c["forms"]), " / ")),
					report.Cell(c["volume"]), report.Cell(c["cadence"]), geolib.Str(c, "owner"), evStr))
			}
			bm = append(bm, "")
		}
		bm = append(bm, "## 二、建设哪些内容", "")
		var formOrder []string
		byForm := make(map[string][]map[string]any)
		outlineCount := 0
		if conts, ok := bp["contents"].([]any); ok {
			for _, cc := range conts {
				c, _ := cc.(map[string]any)
				fm := geolib.Str(c, "form")
				if _, ok := byForm[fm]; !ok {
					formOrder = append(formOrder, fm)
				}
				byForm[fm] = append(byForm[fm], c)
				if geolib.Str(c, "status") == "仅大纲" {
					outlineCount++
				}
			}
		}
		for _, form := range formOrder {
			lst := byForm[form]
			done := 0
			for _, x := range lst {
				if geolib.Str(x, "status") == "已成稿" {
					done++
				}
			}
			bm = append(bm, fmt.Sprintf("### %s · %d 题（已成稿 %d）", form, len(lst), done), "",
				fmt.Sprintf("_%s_", geolib.Str(lst[0], "note")), "",
				"| 目标问题 | 分组 | 市场 | 状态 |", "|---|---|---|---|")
			for _, c := range lst {
				mkLbl := "通用"
				switch geolib.Str(c, "market") {
				case "cn":
					mkLbl = "国内"
				case "global":
					mkLbl = "海外"
				}
				bm = append(bm, fmt.Sprintf("| %s | %s | %s | %s |",
					report.Cell(c["question"]), geolib.Str(c, "group"), mkLbl, geolib.Str(c, "status")))
			}
			bm = append(bm, "")
		}
		bm = append(bm, "## 三、分批建设节奏", "")
		if rm, ok := bp["roadmap"].([]any); ok {
			for _, rr := range rm {
				r, _ := rr.(map[string]any)
				bm = append(bm, fmt.Sprintf("**%s · %s**", geolib.Str(r, "window"), geolib.Str(r, "focus")), "")
				for _, it := range geolib.SliceStr(r["items"]) {
					bm = append(bm, "- "+it)
				}
				bm = append(bm, "")
			}
		}
		bm = append(bm, "---", "",
			"**一条纪律**：品牌官网类信源只占国内全库引用的 **1.37%**——官网是**事实源**不是**引用源**。",
			"把官网从 60 分做到 90 分的边际收益，远低于拿下一个榜单站词条。资源有限时优先做外部渠道。", "")
		bmd := strings.Join(bm, "\n")
		_ = os.WriteFile(filepath.Join(out, "06-建设地图.md"), []byte(bmd), 0o644)
		_ = os.WriteFile(filepath.Join(out, "06-建设地图.html"), []byte(report.BuildHTML(bname+" GEO 建设地图", bmd, []report.Card{
			{K: "渠道覆盖", V: fmt.Sprintf("%d/%d", geolib.IntVal(cov, "channel_covered"), geolib.IntVal(cov, "channel_total"))},
			{K: "关键渠道", V: fmt.Sprintf("%d/%d", geolib.IntVal(cov, "p0p1_covered"), geolib.IntVal(cov, "p0p1_total"))},
			{K: "内容承接", V: fmt.Sprintf("%d/%d", geolib.IntVal(cov, "content_done"), geolib.IntVal(cov, "content_total"))},
			{K: "内容缺口", V: fmt.Sprintf("%d", geolib.IntVal(cov, "content_gap")+outlineCount)},
		})), 0o644)
	}

	// assets
	adir := filepath.Join(pdir, "assets")
	if _, err := os.Stat(adir); err == nil {
		dst := filepath.Join(out, "assets")
		_ = os.RemoveAll(dst)
		_ = copyDir(adir, dst)
	}

	// index + README
	var usedVrep map[string]any
	if !unverified {
		usedVrep = vrep
	}
	ov := OverviewMD(cfg, aud, metrics, data, usedVrep, notes)
	_ = os.WriteFile(filepath.Join(out, "index.md"), []byte(ov), 0o644)
	p0Todo := 0
	for _, t := range tasksList {
		if geolib.Str(t, "priority") == "P0" && geolib.Str(t, "status") != "done" {
			p0Todo++
		}
	}
	cards := []report.Card{
		{K: "站点均分", V: fmt.Sprintf("%v", aud["avg_score"])},
		{K: "抓取页数", V: fmt.Sprintf("%v", aud["page_count"])},
		{K: "工单总数", V: fmt.Sprintf("%d", geolib.IntVal(s, "total"))},
		{K: "P0 待办", V: fmt.Sprintf("%d", p0Todo)},
	}
	if metrics != nil {
		var rates []float64
		for _, raw := range geolib.MapVal(metrics, "platforms") {
			m, _ := raw.(map[string]any)
			if m != nil && m["mention_rate"] != nil {
				rates = append(rates, geolib.FloatVal(m, "mention_rate"))
			}
		}
		if len(rates) > 0 {
			sum := 0.0
			for _, r := range rates {
				sum += r
			}
			cards = append(cards, report.Card{K: "平均提及率", V: fmt.Sprintf("%.0f%%", (sum/float64(len(rates)))*100)})
		}
	}
	_ = os.WriteFile(filepath.Join(out, "index.html"), []byte(report.BuildHTML(fmt.Sprintf("%s · GEO 服务交付 %s", bname, today), ov, cards)), 0o644)
	_ = os.WriteFile(filepath.Join(out, "README.md"), []byte(Readme(cfg, data, notes)), 0o644)

	geolib.Info("交付包已生成 → " + out)
	return out
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

func formatCommaInt(n int) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}
