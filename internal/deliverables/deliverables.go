package deliverables

import (
	"context"
	"fmt"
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

var riskOrder = map[string]int{"low": 0, "watch": 1, "high": 2}

func loadAll(slug string) (map[string]any, map[string]any, map[string]any, map[string]any, map[string]any) {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		aud = map[string]any{}
	}
	_, metrics, _, _ := st.Snapshots().LatestMetrics(ctx, slug)
	bpRaw, _, _ := st.States().GetState(ctx, slug, store.StateBlueprint)
	bp, _ := bpRaw.(map[string]any)
	td := tasks.Load(slug)
	return cfg, aud, metrics, bp, td
}

func OptimizationPlan(slug string) string {
	cfg, aud, metrics, bp, _ := loadAll(slug)
	b := geolib.MapVal(cfg, "brand")
	mkMap := map[string]string{"cn": "国内", "global": "海外", "both": "国内 + 海外"}
	mk := mkMap[geolib.Str(cfg, "market")]
	L := []string{
		fmt.Sprintf("# %s · GEO 优化方案", geolib.Str(b, "name")), "",
		fmt.Sprintf("编制日期 %s ｜ 服务范围 **%s** AI 搜索可见性 ｜ 官网 %s", geolib.Today(), mk, geolib.Str(b, "site")), "",
		"本方案回答一个问题：**现状要改成什么样，为什么。**",
		"具体谁在什么时候做什么，见配套的《GEO 执行方案》。", "",
		"---", "", "## 一、当前处在什么位置", "",
	}

	score := aud["avg_score"]
	gd := geolib.MapVal(aud, "grade_distribution")
	ab := geolib.IntVal(gd, "A") + geolib.IntVal(gd, "B")
	L = append(L,
		fmt.Sprintf("- 站点均分 **%v**（满分 100，70 分以上算「基本可用」）", score),
		fmt.Sprintf("- 抓取 %v 页，其中可直接被引用或基本可用的 **%d** 页", aud["page_count"], ab),
		"")

	plats := geolib.MapVal(metrics, "platforms")
	if len(plats) > 0 {
		for _, pair := range [][2]string{{"cn", "国内"}, {"global", "海外"}} {
			mCode, name := pair[0], pair[1]
			var rowCnt int
			var mrV, ocV []float64
			for _, raw := range plats {
				v, _ := raw.(map[string]any)
				if v == nil {
					continue
				}
				pm := geolib.Str(v, "market")
				if pm == "" {
					pm = "cn"
				}
				if pm != mCode {
					continue
				}
				rowCnt++
				if val, exists := v["mention_rate"]; exists && val != nil {
					mrV = append(mrV, geolib.FloatVal(v, "mention_rate"))
				}
				if val, exists := v["own_domain_cite_rate"]; exists && val != nil {
					ocV = append(ocV, geolib.FloatVal(v, "own_domain_cite_rate"))
				}
			}
			if rowCnt == 0 {
				continue
			}
			mr := "未测"
			if len(mrV) > 0 {
				mr = fmt.Sprintf("%.0f%%", mean(mrV)*100)
			}
			oc := "未测"
			if len(ocV) > 0 {
				oc = fmt.Sprintf("%.0f%%", mean(ocV)*100)
			}
			L = append(L, fmt.Sprintf("- %s市场：%d 个平台端平均**无提示提及率 %s**、引用官网率 %s", name, rowCnt, mr, oc))
		}
		L = append(L, "",
			"> 「无提示提及率」指问题里不出现品牌名时，AI 主动提到你的比例。",
			"> 点名提问的样本已单独归入品牌认知，不混进这个指标——否则是假阳性。", "")
	}

	L = append(L, "## 二、要改什么：三个层次", "",
		"GEO 不是一件事，是三段漏斗。每一段的瓶颈不同，动作也不同。", "",
		"| 环节 | 现状判断 | 要做的事 |", "|---|---|---|")

	site := geolib.MapVal(aud, "site")
	var gate []string
	if len(geolib.SliceStr(site["ai_bots_blocked"])) > 0 {
		gate = append(gate, "robots 封禁了 AI 抓取器")
	}
	if ua := geolib.SliceStr(site["ai_ua_blocked"]); len(ua) > 0 {
		gate = append(gate, fmt.Sprintf("WAF/CDN 对 %s 的 UA 拒绝访问（浏览器里看不出来）", strings.Join(ua, "、")))
	}
	if !geolib.BoolVal(site, "has_sitemap") {
		gate = append(gate, "无 sitemap")
	}
	if !geolib.BoolVal(site, "has_llms_txt") {
		gate = append(gate, "无 llms.txt")
	} else if lch := geolib.MapVal(site, "llms_txt_check"); lch != nil {
		if br, ok := lch["broken"].([]any); ok && len(br) > 0 {
			gate = append(gate, "llms.txt 里有失效链接")
		}
	}
	spa := 0
	if pages, ok := aud["pages"].([]any); ok {
		for _, pp := range pages {
			p, _ := pp.(map[string]any)
			if rawCodes, exists := p["issue_codes"]; exists && rawCodes != nil {
				for _, c := range geolib.SliceStr(rawCodes) {
					if c == "SPA_SHELL" {
						spa++
						break
					}
				}
			} else if geolib.IntVal(p, "word_count") < 120 {
				spa++
			}
		}
	}
	if spa > 0 {
		gate = append(gate, fmt.Sprintf("%d 个页面静态 HTML 无正文", spa))
	}
	gateStatus := "技术底座基本干净"
	gateAct := "维持现状即可"
	if len(gate) > 0 {
		gateStatus = strings.Join(gate, "／")
		gateAct = "先修门票问题，这些不解决后面全白做"
	}
	L = append(L, fmt.Sprintf("| ① 能不能被抓到 | %s | %s |", gateStatus, gateAct))

	var own *float64
	if len(plats) > 0 {
		var vals []float64
		for _, raw := range plats {
			v, _ := raw.(map[string]any)
			if v != nil {
				if val, exists := v["own_domain_cite_rate"]; exists && val != nil {
					vals = append(vals, geolib.FloatVal(v, "own_domain_cite_rate"))
				}
			}
		}
		if len(vals) > 0 {
			m := mean(vals)
			own = &m
		}
	}
	if own == nil {
		L = append(L, "| ② 会不会被选进引用 | 引用官网率 未测 | 本期没有可见性采样，先补采样再判断，不编数 |")
	} else {
		act := "维持并扩大外部信源"
		if *own < 0.1 {
			act = "官网进不了检索结果，需提交收录 + 在高频被引站点建内容"
		}
		L = append(L, fmt.Sprintf("| ② 会不会被选进引用 | 引用官网率 %.0f%% | %s |", (*own)*100, act))
	}

	var topGaps []string
	var bigGaps []string
	if bg, ok := aud["block_gap"].([]any); ok {
		for i, gg := range bg {
			g, _ := gg.(map[string]any)
			mp := geolib.IntVal(g, "missing_pages")
			tot := geolib.IntVal(g, "total")
			if i < 3 {
				topGaps = append(topGaps, fmt.Sprintf("%s(%d/%d)", geolib.Str(g, "block"), mp, tot))
			}
			thresh := float64(tot) * 0.3
			if thresh < 3 {
				thresh = 3
			}
			if float64(mp) >= thresh {
				bigGaps = append(bigGaps, geolib.Str(g, "block"))
			}
		}
	}
	topGapStr := strings.Join(topGaps, "、")
	if topGapStr == "" {
		topGapStr = "—"
	}
	L = append(L, fmt.Sprintf("| ③ 会不会被吸收进答案 | 缺口最大：%s | 补可抽取块并把核心页扩到 1000 词以上 |", topGapStr), "")

	L = append(L, "## 三、机会地图：按杠杆排序", "",
		"以下顺序不是主观排的，依据是 CN-GEO 数据集 187,818 条去重引用的实算结果。", "")

	type orderItem struct {
		name  string
		pri   string
		items []string
		note  string
	}
	itemsList := []orderItem{
		{"门票问题", "P0", gate, "robots、sitemap、llms.txt、SPA 空壳页、结构化数据。这类问题不解决，内容投入收不到效果。"},
		{"实体消歧与事实底座", "P0", geolib.SliceStr(b["disambiguation"]), "让 AI 描述品牌时口径正确。定义句必须在官网首屏、关于页、JSON-LD、llms.txt 四处逐字一致。"},
		{"可抽取块", "P1", bigGaps, "实测增益：含数字 +61.6%、定义 +57.3%、对比 +55.3%、how-to +41.2%。"},
		{"外部信源", "P1", nil, "**品牌官网类信源只占国内全库引用的 1.37%**——官网是事实源不是引用源。把官网从 60 分做到 90 分的边际收益，远低于拿下一个榜单站词条。"},
		{"内容矩阵", "P1", nil, "每个目标问题需要一种特定形态的内容承接。AI 回答不同问法时找的是不同类型的页面。"},
		{"监测闭环", "P2", nil, "周期复跑，自动验收哪些工单真的闭环。没有闭环的优化等于没做。"},
	}
	for _, it := range itemsList {
		L = append(L, fmt.Sprintf("### %s · %s", it.pri, it.name), "", it.note, "")
		for i, x := range it.items {
			if i >= 6 {
				break
			}
			L = append(L, "- "+x)
		}
		if len(it.items) > 0 {
			L = append(L, "")
		}
	}

	if bp != nil {
		cov := geolib.MapVal(bp, "coverage")
		L = append(L, "## 四、建设地图：在哪些平台建、建什么内容", "",
			fmt.Sprintf("渠道覆盖 **%d/%d**（P0/P1 关键渠道 %d/%d）；内容承接 **%d/%d**。",
				geolib.IntVal(cov, "channel_covered"), geolib.IntVal(cov, "channel_total"),
				geolib.IntVal(cov, "p0p1_covered"), geolib.IntVal(cov, "p0p1_total"),
				geolib.IntVal(cov, "content_done"), geolib.IntVal(cov, "content_total")), "",
			"完整明细见《GEO 建设地图》。这里只列**最该先补的缺口**：", "")

		var miss []map[string]any
		if chs, ok := bp["channels"].([]any); ok {
			for _, cc := range chs {
				c, _ := cc.(map[string]any)
				prio := geolib.Str(c, "priority")
				if !geolib.BoolVal(c, "covered") && (prio == "P0" || prio == "P1") {
					miss = append(miss, c)
				}
			}
		}
		sort.SliceStable(miss, func(i, j int) bool {
			return geolib.IntVal(miss[i], "national") > geolib.IntVal(miss[j], "national")
		})
		if len(miss) > 0 {
			L = append(L, "| 渠道 | 优先级 | 建什么 | 节奏 | 数据依据 |", "|---|---|---|---|---|")
			if len(miss) > 8 {
				miss = miss[:8]
			}
			for _, c := range miss {
				var ev []string
				if nat := geolib.IntVal(c, "national"); nat > 0 {
					ev = append(ev, fmt.Sprintf("全国引用 %s", formatCommaInt(nat)))
				}
				if pos := c["position"]; pos != nil {
					ev = append(ev, fmt.Sprintf("引用位置 %v", pos))
				}
				evStr := strings.Join(ev, "；")
				if evStr == "" {
					evStr = "—"
				}
				forms := geolib.SliceStr(c["forms"])
				if len(forms) > 2 {
					forms = forms[:2]
				}
				L = append(L, fmt.Sprintf("| %s | %s | %s | %s | %s |",
					report.Cell(c["name"]), geolib.Str(c, "priority"), report.Cell(strings.Join(forms, " / ")),
					report.Cell(c["cadence"]), evStr))
			}
			L = append(L, "")
		}
	}

	L = append(L, "## 五、资源取舍建议", "")
	if geolib.Str(cfg, "market") == "both" {
		L = append(L,
			"- **人力只够打一个市场时先打国内**：国内该品类在 AI 认知里往往尚未成型，先定义者得天下；",
			"  海外品类通常已成熟，同样投入下挤进已有候选集要难得多",
			"- 英文内容**必须原生写**，不能机翻中文页——海外 AI 引用的可识别语言里英文占 82.90%–95.07%", "")
	}
	L = append(L,
		"- **不要把预算压在官网重构上**。官网做到「可抓取 + 有定义 + 有结构化数据 + 口径统一」即可，",
		"  剩下的力气转到外部信源",
		"- 内容宁可少而深。1000 词是门槛不是目标——高影响力页面平均 1,943 词，低分页仅 170 词", "",
		"## 六、目标与验收口径", "")

	tg := geolib.MapVal(cfg, "targets")
	avgGoal := 70.0
	if tg != nil && tg["avg_page_score"] != nil {
		avgGoal = geolib.FloatVal(tg, "avg_page_score")
	}
	mentGoal := 0.3
	if tg != nil && tg["mention_rate"] != nil {
		mentGoal = geolib.FloatVal(tg, "mention_rate")
	}
	citeGoal := 0.2
	if tg != nil && tg["own_domain_cite_rate"] != nil {
		citeGoal = geolib.FloatVal(tg, "own_domain_cite_rate")
	}
	L = append(L, "| 指标 | 当前 | 90 天目标 |", "|---|---|---|",
		fmt.Sprintf("| 站点均分 | %v | %v |", score, avgGoal))
	if len(plats) > 0 {
		for _, pair := range [][2]string{{"cn", "国内"}, {"global", "海外"}} {
			mCode, name := pair[0], pair[1]
			var hasRows bool
			var curV []float64
			for _, raw := range plats {
				v, _ := raw.(map[string]any)
				if v == nil {
					continue
				}
				pm := geolib.Str(v, "market")
				if pm == "" {
					pm = "cn"
				}
				if pm != mCode {
					continue
				}
				hasRows = true
				if val, exists := v["mention_rate"]; exists && val != nil {
					curV = append(curV, geolib.FloatVal(v, "mention_rate"))
				}
			}
			if hasRows {
				cur := "未测"
				if len(curV) > 0 {
					cur = fmt.Sprintf("%.0f%%", mean(curV)*100)
				}
				L = append(L, fmt.Sprintf("| %s无提示提及率 | %s | %.0f%% |", name, cur, mentGoal*100))
			}
		}
	}
	ownStr := "未测"
	if own != nil {
		ownStr = fmt.Sprintf("%.0f%%", (*own)*100)
	}
	L = append(L, fmt.Sprintf("| 引用官网率 | %s | %.0f%% |", ownStr, citeGoal*100), "",
		"## 七、边界", "",
		"- GEO 提升的是**被引用的概率**，不承诺任何平台一定会引用某个页面",
		"- 所有品牌事实、客户案例、价格与资质都必须有来源；无法核实的一律标注「待确认」",
		"- AI 答案采样存在天然波动，单期变化需结合基线窗口与对照组解读，默认只作「观察相关」",
		"- 采样遵守各平台服务条款，不做批量滥采、不模拟登录", "")

	return strings.Join(L, "\n")
}

func ExecutionPlan(slug string) string {
	cfg, _, _, _, td := loadAll(slug)
	b := geolib.MapVal(cfg, "brand")
	rows := tasks.TasksSlice(td)
	s := geolib.MapVal(td, "summary")
	L := []string{
		fmt.Sprintf("# %s · GEO 执行方案", geolib.Str(b, "name")), "",
		fmt.Sprintf("编制日期 %s ｜ 工单 %d 条（其中 **%d 条可由系统自动验收**）",
			geolib.Today(), geolib.IntVal(s, "total"), geolib.IntVal(s, "auto_verifiable")), "",
		"本方案回答：**谁、在什么时间窗口、做什么、做到什么程度算完成。**", "",
		"> 标「自动」的验收项由系统重抓站点后判定，不靠口头确认；",
		"> 做完会自动标记完成，出现回归会自动打回待开始。", "", "---", "",
		"## 一、分批排期", "",
	}
	for _, pair := range [][2]string{
		{"30天", "第一批 · 0–30 天 · 地基"},
		{"60天", "第二批 · 30–60 天 · 主要收益"},
		{"90天", "第三批 · 60–90 天 · 扩量与闭环"},
	} {
		win, label := pair[0], pair[1]
		var batch []map[string]any
		done := 0
		for _, t := range rows {
			if geolib.Str(t, "window") == win {
				batch = append(batch, t)
				if geolib.Str(t, "status") == "done" {
					done++
				}
			}
		}
		if len(batch) == 0 {
			continue
		}
		L = append(L, fmt.Sprintf("### %s（%d/%d 完成）", label, done, len(batch)), "",
			"| 编号 | 任务 | 工作包 | 负责 | 工作量 | 风险 | 验收标准 | 状态 |",
			"|---|---|---|---|---|---|---|---|")
		sort.SliceStable(batch, func(i, j int) bool {
			pi, pj := geolib.Str(batch[i], "priority"), geolib.Str(batch[j], "priority")
			if pi != pj {
				return pi < pj
			}
			ri := riskOrderVal(geolib.Str(batch[i], "risk"))
			rj := riskOrderVal(geolib.Str(batch[j], "risk"))
			return ri < rj
		})
		for _, t := range batch {
			eff := geolib.Str(t, "effort")
			if v, ok := tasks.Effort[eff]; ok {
				eff = v
			}
			rl := tasks.RiskLabel[geolib.Str(t, "risk")]
			rPrefix := "—"
			if rl != "" {
				rr := []rune(rl)
				if len(rr) >= 2 {
					rPrefix = string(rr[:2])
				} else {
					rPrefix = rl
				}
			}
			st := geolib.Str(t, "status")
			if v, ok := StatusCN[st]; ok {
				st = v
			}
			accDesc := geolib.Str(geolib.MapVal(t, "acceptance"), "desc")
			L = append(L, fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s |",
				geolib.Str(t, "id"), report.Cell(t["title"]), geolib.Str(t, "package"), geolib.Str(t, "owner"),
				eff, rPrefix, report.Cell(accDesc), st))
		}
		L = append(L, "")
	}

	L = append(L, "## 二、风险分级与执行纪律", "",
		"优先级说「多重要」，风险说「动手时多小心」，两者独立——解封 robots 是 P0 也是高风险，改错一行会封掉全站。", "")
	riskNotes := map[string]string{
		"low":   "纯新增资产或站外动作，不改已有页面，随时可撤——**先做这批建立信任**",
		"watch": "改已有页面内容或新建内容。**不改 URL、不改已有排名页的核心主题**；发布后 7 / 14 / 28 天各复核一次收录与引用变化",
		"high":  "动 robots / WAF / noindex / 渲染架构。**修改前备份、单独排期、小批量发布、准备回滚方案**；发布后立刻重跑体检确认无回归",
	}
	for _, rk := range []string{"low", "watch", "high"} {
		var ts []string
		for _, t := range rows {
			r := geolib.Str(t, "risk")
			if r == "" {
				r = "watch"
			}
			if r == rk {
				ts = append(ts, fmt.Sprintf("`%s`", geolib.Str(t, "id")))
			}
		}
		if len(ts) == 0 {
			continue
		}
		L = append(L, fmt.Sprintf("### %s（%d 条）", tasks.RiskLabel[rk], len(ts)), "", riskNotes[rk], "", strings.Join(ts, "、"), "")
	}
	L = append(L, "通用纪律：先保护已有 URL、canonical、标题和历史权重，再考虑新增；禁止一次性批量修改大量已收录页面；数据没有改善时先分析原因，不盲目继续改。", "")

	L = append(L, "## 三、四层责任矩阵", "",
		"GEO 会惩罚部门墙：任何一层没人认领，整条链路都白做。每层的第一责任人：", "",
		"| 层 | 回答的问题 | 第一责任人 | 典型工作 |", "|---|---|---|---|",
		"| 访问 | 抓取器能拿到内容吗 | 开发 | robots / WAF 白名单 / SSR / noindex |",
		"| 定向 | 找得到、认得清每个 URL 吗 | 开发 | sitemap / canonical / hreflang / llms.txt |",
		"| 理解 | 机器读得懂这是什么实体吗 | 开发 + 内容 | JSON-LD / 定义句逐字一致 / 消歧 |",
		"| 可引用 | 有值得引用的具体内容吗 | 内容 | 抽取块 / 1000+ 词证据页 / 对题标题 |",
		"| 实体权威 | 站外有没有独立佐证 | 市场 | 百科 / 榜单站 / 内容平台 / 权威引用 |", "",
		"> 定位与定价口径、公开承诺由创始人/产品负责人拍板——写进品牌事实卡后各层引用，不各说各话。", "")

	L = append(L, "## 四、按负责角色拆分", "", "把这一节直接发给对应的人，不需要读全文。", "")
	var ownerOrder []string
	byOwner := make(map[string][]map[string]any)
	for _, t := range rows {
		o := geolib.Str(t, "owner")
		if _, ok := byOwner[o]; !ok {
			ownerOrder = append(ownerOrder, o)
		}
		byOwner[o] = append(byOwner[o], t)
	}
	sort.SliceStable(ownerOrder, func(i, j int) bool {
		return len(byOwner[ownerOrder[i]]) > len(byOwner[ownerOrder[j]])
	})
	for _, owner := range ownerOrder {
		ts := byOwner[owner]
		var open []map[string]any
		for _, t := range ts {
			if geolib.Str(t, "status") != "done" {
				open = append(open, t)
			}
		}
		L = append(L, fmt.Sprintf("### %s（%d 项待办 / 共 %d 项）", owner, len(open), len(ts)), "")
		sort.SliceStable(open, func(i, j int) bool {
			pi, pj := geolib.Str(open[i], "priority"), geolib.Str(open[j], "priority")
			if pi != pj {
				return pi < pj
			}
			return geolib.Str(open[i], "window") < geolib.Str(open[j], "window")
		})
		for _, t := range open {
			eff := geolib.Str(t, "effort")
			if v, ok := tasks.Effort[eff]; ok {
				eff = v
			}
			acc := geolib.MapVal(t, "acceptance")
			accType := "人工"
			if geolib.Str(acc, "type") == "auto" {
				accType = "自动"
			}
			L = append(L,
				fmt.Sprintf("**%s · %s** ｜ %s ｜ %s ｜ %s", geolib.Str(t, "id"), geolib.Str(t, "title"), geolib.Str(t, "priority"), geolib.Str(t, "window"), eff),
				"",
				"- 为什么："+geolib.Str(t, "why"),
				"- 做什么："+geolib.Str(t, "action"),
				fmt.Sprintf("- 验收（%s）：%s", accType, geolib.Str(acc, "desc")),
			)
			if aff := geolib.SliceStr(t["affected"]); len(aff) > 0 {
				L = append(L, fmt.Sprintf("- 影响 %d 个页面，例：%s", len(aff), aff[0]))
			}
			L = append(L, "")
		}
		if len(open) == 0 {
			L = append(L, "（本角色任务已全部完成）", "")
		}
	}

	adir := filepath.Join(geolib.ProjectDir(slug), "assets")
	if _, err := os.Stat(adir); err == nil {
		L = append(L, "## 五、可直接使用的资产", "", "以下文件已生成好，开发和内容团队可以直接取用：", "", "| 文件 | 用途 | 谁用 |", "|---|---|---|")
		specs := [][3]string{
			{"llms.txt", "官方事实索引，传到网站根目录", "开发"},
			{"llms.en.txt", "英文版事实索引", "开发"},
			{"jsonld/*.json", "结构化数据，按页面类型贴进 `<head>`", "开发"},
			{"snippets/definition.*.html", "定义块，放首屏口号下方", "开发"},
			{"snippets/faq.*.html", "FAQ 块，答案必须在静态 HTML 里可见", "开发"},
			{"outlines/*.md", "每个目标问题一份内容大纲", "内容"},
			{"drafts/*.md", "AI 初稿，**必须过风险检查并人工核实后才能发布**", "内容"},
			{"attribution/ga4-channel.txt", "GA4「AI 引擎」渠道组匹配正则", "开发"},
			{"attribution/log-count.sh", "服务器日志统计 AI 来源会话与爬虫抓取", "开发"},
			{"DEPLOY.md", "部署清单，含每步验收标准", "开发"},
		}
		for _, sp := range specs {
			exists := false
			if strings.Contains(sp[0], "*") {
				m, _ := filepath.Glob(filepath.Join(adir, sp[0]))
				exists = len(m) > 0
			} else {
				_, e := os.Stat(filepath.Join(adir, sp[0]))
				exists = e == nil
			}
			if exists {
				L = append(L, fmt.Sprintf("| `%s` | %s | %s |", sp[0], sp[1], sp[2]))
			}
		}
		L = append(L, "")
	}

	L = append(L, "## 六、验收与复跑机制", "",
		"1. 团队按工单执行，完成后在工作台标记或直接部署",
		"2. 每期重跑体检与采样，系统**自动判定**哪些工单真的闭环",
		"3. 无法程序判定的（如百科词条是否过审）标「待人工」，确认后手动标记",
		"4. 出现回归（之前达标现在不达标）会自动打回，不会被忽略",
		"5. 内容调整发布后按 **7 / 14 / 28 天**各复核一次；数据没有改善先分析原因，不要盲目继续批量改动", "",
		"建议节奏：**页面体检每周，AI 答案采样每两周或每月**。",
		"采样有成本且指标本身有噪声，跑太密看不出信号，跑太疏发现问题太晚。", "")
	return strings.Join(L, "\n")
}

func Run(slug string) string {
	cfg := geolib.LoadConfig(slug)
	pdir := geolib.ProjectDir(slug)
	out := filepath.Join(pdir, "deliverables")
	_ = os.MkdirAll(out, 0o755)
	name := geolib.Str(geolib.MapVal(cfg, "brand"), "name")

	reports, _ := filepath.Glob(filepath.Join(pdir, "reports", "2*"))
	sort.Strings(reports)
	if len(reports) > 0 {
		latest := reports[len(reports)-1]
		for _, pair := range [][2]string{{"report.md", "1-GEO诊断报告.md"}, {"report.html", "1-GEO诊断报告.html"}} {
			if data, err := os.ReadFile(filepath.Join(latest, pair[0])); err == nil {
				_ = os.WriteFile(filepath.Join(out, pair[1]), data, 0o644)
			}
		}
	}

	audRaw, _, _ := store.MustDefault().States().GetState(context.Background(), slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		aud = map[string]any{}
	}
	td := tasks.Load(slug)
	s := geolib.MapVal(td, "summary")

	opt := OptimizationPlan(slug)
	_ = os.WriteFile(filepath.Join(out, "2-GEO优化方案.md"), []byte(opt), 0o644)
	_ = os.WriteFile(filepath.Join(out, "2-GEO优化方案.html"), []byte(report.BuildHTML(name+" · GEO 优化方案", opt, []report.Card{
		{K: "站点均分", V: fmt.Sprintf("%v", valOrDash(aud["avg_score"]))},
		{K: "抓取页数", V: fmt.Sprintf("%v", valOrDash(aud["page_count"]))},
		{K: "工单总数", V: fmt.Sprintf("%d", geolib.IntVal(s, "total"))},
	})), 0o644)

	exe := ExecutionPlan(slug)
	_ = os.WriteFile(filepath.Join(out, "3-GEO执行方案.md"), []byte(exe), 0o644)
	byPrio := geolib.MapVal(s, "by_priority")
	byStat := geolib.MapVal(s, "by_status")
	_ = os.WriteFile(filepath.Join(out, "3-GEO执行方案.html"), []byte(report.BuildHTML(name+" · GEO 执行方案", exe, []report.Card{
		{K: "工单总数", V: fmt.Sprintf("%d", geolib.IntVal(s, "total"))},
		{K: "P0", V: fmt.Sprintf("%d", geolib.IntVal(byPrio, "P0"))},
		{K: "可自动验收", V: fmt.Sprintf("%d", geolib.IntVal(s, "auto_verifiable"))},
		{K: "已完成", V: fmt.Sprintf("%d", geolib.IntVal(byStat, "done"))},
	})), 0o644)

	geolib.Info("三份交付物已生成 → " + out)
	return out
}

func valOrDash(v any) any {
	if v == nil {
		return "—"
	}
	return v
}

func mean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func riskOrderVal(rk string) int {
	if v, ok := riskOrder[rk]; ok {
		return v
	}
	return 1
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
