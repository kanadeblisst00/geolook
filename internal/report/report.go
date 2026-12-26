package report

import (
	"context"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/benchmark"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var GradeNote = map[string]string{
	"A": "可直接被引用", "B": "基本可用", "C": "需要改造", "D": "等于不存在",
}

var reMultiSpace = regexp.MustCompile(`\s+`)

func Cell(s any) string {
	txt := reMultiSpace.ReplaceAllString(fmt.Sprintf("%v", s), " ")
	txt = strings.ReplaceAll(txt, "|", "／")
	return strings.TrimSpace(txt)
}

func PrevMetrics(slug, current string) map[string]any {
	docs, _ := store.MustDefault().Snapshots().ListMetrics(context.Background(), slug)
	var prev []store.DatedDoc
	for _, d := range docs {
		if d.Date != current {
			prev = append(prev, d)
		}
	}
	if len(prev) == 0 {
		return nil
	}
	return prev[len(prev)-1].Data
}

func PrevAudit(slug string) map[string]any {
	docs, _ := store.MustDefault().Snapshots().ListAuditHistory(context.Background(), slug)
	if len(docs) == 0 {
		return nil
	}
	return docs[len(docs)-1].Data
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func Delta(cur, prev any, isPct bool) string {
	c, ok1 := toFloat(cur)
	p, ok2 := toFloat(prev)
	if !ok1 || !ok2 {
		return ""
	}
	d := c - p
	if math.Abs(d) < 1e-9 {
		return " (持平)"
	}
	arrow := "↓"
	if d > 0 {
		arrow = "↑"
	}
	if isPct {
		return fmt.Sprintf(" (%s%.1fpp)", arrow, math.Abs(d)*100)
	}
	return fmt.Sprintf(" (%s%.1f)", arrow, math.Abs(d))
}

func Pct(v any) string {
	if f, ok := toFloat(v); ok {
		return fmt.Sprintf("%.0f%%", f*100)
	}
	return "未测"
}

func CollectTodos(aud map[string]any, tops ...int) []map[string]any {
	top := 20
	if len(tops) > 0 && tops[0] > 0 {
		top = tops[0]
	}
	type bucketKey struct {
		pri  string
		body string
	}
	var order []bucketKey
	buckets := make(map[bucketKey][]string)
	addBucket := func(issue, target string) {
		pri, body, _ := strings.Cut(issue, " ")
		k := bucketKey{pri: pri, body: body}
		if _, ok := buckets[k]; !ok {
			order = append(order, k)
		}
		buckets[k] = append(buckets[k], target)
	}
	for _, iss := range geolib.SliceStr(aud["site_issues"]) {
		addBucket(iss, "站点级")
	}
	if pages, ok := aud["pages"].([]any); ok {
		for _, it := range pages {
			p, _ := it.(map[string]any)
			if p == nil {
				continue
			}
			u := geolib.Str(p, "url")
			for _, iss := range geolib.SliceStr(p["issues"]) {
				addBucket(iss, u)
			}
		}
	} else if pages, ok := aud["pages"].([]map[string]any); ok {
		for _, p := range pages {
			u := geolib.Str(p, "url")
			for _, iss := range geolib.SliceStr(p["issues"]) {
				addBucket(iss, u)
			}
		}
	}
	todos := make([]map[string]any, 0, len(order))
	for _, k := range order {
		v := buckets[k]
		ex := v
		if len(ex) > 3 {
			ex = ex[:3]
		}
		todos = append(todos, map[string]any{
			"priority": k.pri,
			"action":   k.body,
			"affected": len(v),
			"examples": ex,
		})
	}
	prioOrd := map[string]int{"P0": 0, "P1": 1, "P2": 2}
	sort.SliceStable(todos, func(i, j int) bool {
		pi, ok1 := prioOrd[geolib.Str(todos[i], "priority")]
		if !ok1 {
			pi = 9
		}
		pj, ok2 := prioOrd[geolib.Str(todos[j], "priority")]
		if !ok2 {
			pj = 9
		}
		if pi != pj {
			return pi < pj
		}
		return geolib.IntVal(todos[i], "affected") > geolib.IntVal(todos[j], "affected")
	})
	if len(todos) > top {
		todos = todos[:top]
	}
	return todos
}

func fmtPyNum(v any) string {
	switch x := v.(type) {
	case float64:
		if math.Trunc(x) == x {
			return fmt.Sprintf("%.1f", x)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		f := float64(x)
		if math.Trunc(f) == f {
			return fmt.Sprintf("%.1f", f)
		}
		return strconv.FormatFloat(f, 'f', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func formatComma(n int) string {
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

func benchSection(cnDomains map[string]int) string {
	b := benchmark.Compare(cnDomains)
	covered, _ := b["cross_platform_covered"].([]map[string]any)
	missing, _ := b["cross_platform_missing"].([]map[string]any)
	ecoGaps, _ := b["ecosystem_gaps"].([]map[string]any)
	highPos, _ := b["high_position_hits"].([]map[string]any)
	covRate := geolib.FloatVal(b, "coverage_rate")

	L := []string{
		"#### 与全国大盘对照", "",
		fmt.Sprintf("CN-GEO 实测的 15 个「跨平台通吃」信源里，本期你占了 **%d/15**（%.0f%%）。这类域名覆盖全部 11 个平台端，一次投入全平台受益。", len(covered), covRate*100),
		"",
	}
	if len(missing) > 0 {
		L = append(L, "**还没占到的（按全国引用量排序，越靠前越该先做）**：", "", "| 域名 | 类型 | 全国引用量 |", "|---|---|---:|")
		lim := missing
		if len(lim) > 10 {
			lim = lim[:10]
		}
		for _, m := range lim {
			L = append(L, fmt.Sprintf("| `%s` | %s | %s |", geolib.Str(m, "domain"), geolib.Str(m, "category"), formatComma(geolib.IntVal(m, "national_citations"))))
		}
		L = append(L, "")
	}
	if len(ecoGaps) > 0 {
		L = append(L, "**平台生态门槛未跨过**（不进这些站，对应平台基本进不去）：", "")
		for _, g := range ecoGaps {
			L = append(L, fmt.Sprintf("- `%s` — %s", geolib.Str(g, "domain"), geolib.Str(g, "why")))
		}
		L = append(L, "")
	}
	if len(highPos) > 0 {
		L = append(L, "**已占到且引用位置靠前的**（值得加码）：", "")
		for _, h := range highPos {
			L = append(L, fmt.Sprintf("- `%s`（全国平均引用位置 %v，本期被引 %d 次）", geolib.Str(h, "domain"), h["position"], geolib.IntVal(h, "your_citations")))
		}
		L = append(L, "")
	}
	L = append(L,
		"> 提醒：**品牌官网类信源只占全库引用的 1.37%**。官网是事实源不是引用源，",
		"> 把力气从「官网再优化」转到「外部信源」通常回报更高。依据见 `references/cn-source-ranking.md`。",
		"",
	)
	return strings.Join(L, "\n")
}

func BuildMarkdown(cfg, aud, metrics, prevM, prevA map[string]any, todos []map[string]any) string {
	b := geolib.MapVal(cfg, "brand")
	mktRaw := geolib.Str(cfg, "market")
	if mktRaw == "" {
		mktRaw = "cn"
	}
	mktLabel := mktRaw
	switch mktRaw {
	case "cn":
		mktLabel = "国内"
	case "global":
		mktLabel = "海外"
	case "both":
		mktLabel = "国内+海外"
	}
	var L []string
	A := func(s string) { L = append(L, s) }

	A(fmt.Sprintf("# %s · GEO 执行报告 · %s", geolib.Str(b, "name"), geolib.Today()))
	A("")
	A(fmt.Sprintf("- 官网：%s", geolib.Str(b, "site")))
	A(fmt.Sprintf("- 市场：%s", mktLabel))
	baseLine := fmt.Sprintf("- 本期抓取：%d 页；站点均分 **%v**", geolib.IntVal(aud, "page_count"), aud["avg_score"])
	if prevA != nil {
		baseLine += Delta(aud["avg_score"], prevA["avg_score"], false)
	} else {
		baseLine += " （首期基线）"
	}
	A(baseLine)
	A("")

	A("## 一、结论先行")
	A("")
	var p0 []map[string]any
	for _, t := range todos {
		if geolib.Str(t, "priority") == "P0" {
			p0 = append(p0, t)
		}
	}
	if len(p0) > 0 {
		A("本期必须先解决的 P0：")
		for i, t := range p0 {
			if i >= 5 {
				break
			}
			A(fmt.Sprintf("- **%s** — 影响 %d 处", geolib.Str(t, "action"), geolib.IntVal(t, "affected")))
		}
	} else {
		A("- 没有 P0 阻塞项，重心转向内容抽取块和外部信源建设。")
	}
	A("")

	plats := geolib.MapVal(metrics, "platforms")
	if len(plats) > 0 {
		platKeys := make([]string, 0, len(plats))
		for k := range plats {
			platKeys = append(platKeys, k)
		}
		sort.Strings(platKeys)
		for _, pair := range [][2]string{{"cn", "国内"}, {"global", "海外"}} {
			mk, mkName := pair[0], pair[1]
			type platRow struct {
				code string
				m    map[string]any
				mr   float64
			}
			var poolCount int
			var rows []platRow
			for _, p := range platKeys {
				m, _ := plats[p].(map[string]any)
				if m == nil {
					continue
				}
				pm := geolib.Str(m, "market")
				if pm == "" {
					pm = "cn"
				}
				if pm != mk {
					continue
				}
				poolCount++
				if f, ok := toFloat(m["mention_rate"]); ok {
					rows = append(rows, platRow{code: p, m: m, mr: f})
				}
			}
			if poolCount == 0 {
				continue
			}
			if len(rows) == 0 {
				A(fmt.Sprintf("- %s：未测", mkName))
				continue
			}
			best, worst := rows[0], rows[0]
			for _, r := range rows[1:] {
				if r.mr > best.mr {
					best = r
				}
				if r.mr < worst.mr {
					worst = r
				}
			}
			if len(rows) < 2 || best.mr == worst.mr {
				A(fmt.Sprintf("- %s：各平台提及率无差异或样本不足，不下结论", mkName))
				continue
			}
			bestLbl := geolib.Str(best.m, "label")
			if bestLbl == "" {
				bestLbl = best.code
			}
			worstLbl := geolib.Str(worst.m, "label")
			if worstLbl == "" {
				worstLbl = worst.code
			}
			A(fmt.Sprintf("- %s最好：**%s**（提及率 %.0f%%）；最弱：**%s**（%.0f%%）",
				mkName, bestLbl, best.mr*100, worstLbl, worst.mr*100))
		}
	}
	A("")

	A("## 二、站点技术底座")
	A("")
	s := geolib.MapVal(aud, "site")
	if s == nil {
		s = map[string]any{}
	}
	A("| 检查项 | 结果 |")
	A("|---|---|")
	smCell := "**无**"
	if geolib.BoolVal(s, "has_sitemap") {
		smCell = fmt.Sprintf("有（%d 条 URL）", geolib.IntVal(s, "sitemap_url_count"))
	}
	A(fmt.Sprintf("| sitemap.xml | %s |", smCell))
	llmsCell := "**无**"
	if geolib.BoolVal(s, "has_llms_txt") {
		llmsCell = "有"
	}
	A(fmt.Sprintf("| llms.txt | %s |", llmsCell))
	botsCell := strings.Join(geolib.SliceStr(s["ai_bots_blocked"]), "、")
	if botsCell == "" {
		botsCell = "无"
	}
	A(fmt.Sprintf("| robots 封禁 AI 抓取器 | %s |", botsCell))
	probe := geolib.MapVal(s, "ai_ua_probe")
	uaBad := geolib.SliceStr(s["ai_ua_blocked"])
	if len(probe) > 0 || len(uaBad) > 0 {
		uaCell := fmt.Sprintf("实测放行 %d 个 AI 爬虫 UA", len(probe))
		if len(uaBad) > 0 {
			uaCell = "**拒绝 " + strings.Join(uaBad, "、") + "**"
		}
		A(fmt.Sprintf("| WAF/UA 差异探测 | %s |", uaCell))
	}
	A(fmt.Sprintf("| 页面可访问率 | %d/%d |", geolib.IntVal(s, "pages_ok"), geolib.IntVal(s, "pages_crawled")))
	lc := geolib.MapVal(aud, "language_coverage")
	if len(lc) > 0 {
		langLine := fmt.Sprintf("中文 %d 页 / 英文 %d 页", geolib.IntVal(lc, "zh_pages"), geolib.IntVal(lc, "en_pages"))
		if ja := geolib.IntVal(lc, "ja_pages"); ja > 0 {
			langLine += fmt.Sprintf(" / 日文 %d 页", ja)
		}
		A(fmt.Sprintf("| 有效内容页语言 | %s |", langLine))
	}
	A("")
	siteIssues := geolib.SliceStr(aud["site_issues"])
	if len(siteIssues) > 0 {
		for _, iss := range siteIssues {
			A("- " + iss)
		}
		A("")
	}

	A("## 三、页面 GEO 体检")
	A("")
	gd := geolib.MapVal(aud, "grade_distribution")
	A("| 等级 | 页数 | 含义 |")
	A("|---|---:|---|")
	for _, g := range []string{"A", "B", "C", "D"} {
		A(fmt.Sprintf("| %s | %d | %s |", g, geolib.IntVal(gd, g), GradeNote[g]))
	}
	A("")
	A("最需要改造的页面（分数从低到高）：")
	A("")
	A("| 分数 | 词数 | 缺失抽取块 | 页面 |")
	A("|---:|---:|---|---|")
	pages := getAuditPages(aud)
	for i, p := range pages {
		if i >= 12 {
			break
		}
		var miss []string
		blocks := geolib.MapVal(p, "blocks")
		for _, k := range []string{"定义", "数字事实", "对比", "操作步骤", "FAQ"} {
			if !geolib.BoolVal(blocks, k) {
				miss = append(miss, k)
			}
		}
		missStr := strings.Join(miss, "、")
		if missStr == "" {
			missStr = "—"
		}
		lblRaw := geolib.Str(p, "title")
		if lblRaw == "" {
			lblRaw = geolib.Str(p, "url")
		}
		lbl := []rune(Cell(lblRaw))
		if len(lbl) > 40 {
			lbl = lbl[:40]
		}
		A(fmt.Sprintf("| %s | %d | %s | [%s](%s) |", fmtPyNum(p["score"]), geolib.IntVal(p, "word_count"), missStr, string(lbl), geolib.Str(p, "url")))
	}
	A("")
	A("全站抽取块缺口（GEO 最大的杠杆点）：")
	A("")
	A("| 抽取块 | 缺失页数 | 实测增益 |")
	A("|---|---:|---|")
	gain := map[string]string{
		"数字事实": "+61.6%", "定义": "+57.3%", "对比": "+55.3%", "操作步骤": "+41.2%", "FAQ": "无显著增益，但利于问答召回",
	}
	if bgArr, ok := aud["block_gap"].([]any); ok {
		for _, it := range bgArr {
			if g, ok := it.(map[string]any); ok {
				blk := geolib.Str(g, "block")
				gv := gain[blk]
				if gv == "" {
					gv = "—"
				}
				A(fmt.Sprintf("| %s | %d/%d | %s |", blk, geolib.IntVal(g, "missing_pages"), geolib.IntVal(g, "total"), gv))
			}
		}
	}
	A("")

	A("## 四、AI 答案可见性")
	A("")
	if len(plats) == 0 {
		A("本期没有采样数据。API 平台配好 Key 后跑 `sample`，网页端平台用 `sample-sheet` 导出人工采样表。")
		A("")
	} else {
		mDate := geolib.Str(metrics, "date")
		stale := mDate != "" && mDate != geolib.Today()
		line := fmt.Sprintf("样本量 %d 条 / 问题 %d 个", geolib.IntVal(metrics, "sample_count"), geolib.IntVal(metrics, "question_count"))
		if stale {
			line += fmt.Sprintf("，采样日期 **%s**（非本期，体检与采样节奏不同步属正常）。", mDate)
		} else {
			line += "。"
		}
		A(line)
		A("")
		A("> 国内和海外是两套独立战场，指标分开算、不合并平均。同一平台的 API 与网页端、Web 与 App 也各记各的。")
		A("")
		prevPlats := geolib.MapVal(prevM, "platforms")
		platKeys := make([]string, 0, len(plats))
		for k := range plats {
			platKeys = append(platKeys, k)
		}
		sort.Strings(platKeys)
		for _, pair := range [][2]string{{"cn", "国内"}, {"global", "海外"}} {
			mk, mkName := pair[0], pair[1]
			var mkPlats []string
			for _, k := range platKeys {
				m, _ := plats[k].(map[string]any)
				if m == nil {
					continue
				}
				pm := geolib.Str(m, "market")
				if pm == "" {
					pm = "cn"
				}
				if pm == mk {
					mkPlats = append(mkPlats, k)
				}
			}
			if len(mkPlats) == 0 {
				continue
			}
			A(fmt.Sprintf("### %s市场", mkName))
			A("")
			A("**无提示可见性**（问题里不出现品牌名，考的是 AI 会不会主动想到你）：")
			A("")
			A("| 平台 | 样本 | 提及率 | 首位率 | Top3 | 均排名 | 引用官网率 |")
			A("|---|---:|---:|---:|---:|---:|---:|")
			for _, plat := range mkPlats {
				m := plats[plat].(map[string]any)
				pm := geolib.MapVal(prevPlats, plat)
				lbl := geolib.Str(m, "label")
				if lbl == "" {
					lbl = plat
				}
				avgRank := "—"
				if m["avg_rank"] != nil {
					avgRank = fmtPyNum(m["avg_rank"])
				}
				A(fmt.Sprintf("| %s | %d | %s%s | %s | %s | %s | %s |",
					Cell(lbl), geolib.IntVal(m, "samples"),
					Pct(m["mention_rate"]), Delta(m["mention_rate"], pm["mention_rate"], true),
					Pct(m["top1_rate"]), Pct(m["top3_rate"]), avgRank, Pct(m["own_domain_cite_rate"])))
			}
			A("")

			var probes []string
			for _, plat := range mkPlats {
				m := plats[plat].(map[string]any)
				pr := geolib.MapVal(m, "probe")
				if geolib.IntVal(pr, "samples") > 0 {
					probes = append(probes, plat)
				}
			}
			if len(probes) > 0 {
				A("**品牌认知**（直接点名品牌提问，考的是 AI 认不认识你、答得对不对）：")
				A("")
				A("| 平台 | 样本 | 认出品牌 | 引用官网 |")
				A("|---|---:|---:|---:|")
				for _, plat := range probes {
					m := plats[plat].(map[string]any)
					pr := geolib.MapVal(m, "probe")
					lbl := geolib.Str(m, "label")
					if lbl == "" {
						lbl = plat
					}
					A(fmt.Sprintf("| %s | %d | %s | %s |",
						Cell(lbl), geolib.IntVal(pr, "samples"),
						Pct(pr["recognized_rate"]), Pct(pr["own_domain_cite_rate"])))
				}
				A("")
				A("> 这两张表必须分开看。点名提问时答案必然复述品牌名，混进提及率就是假阳性。")
				A("")
			}

			comp := make(map[string]int)
			doms := make(map[string]int)
			for _, plat := range mkPlats {
				m := plats[plat].(map[string]any)
				for k := range geolib.MapVal(m, "competitor_mentions") {
					comp[k] += geolib.IntVal(geolib.MapVal(m, "competitor_mentions"), k)
				}
				for k := range geolib.MapVal(m, "top_cited_domains") {
					doms[k] += geolib.IntVal(geolib.MapVal(m, "top_cited_domains"), k)
				}
			}
			if len(comp) > 0 {
				topC := sortedPairs(comp, 10)
				parts := make([]string, 0, len(topC))
				for _, kv := range topC {
					parts = append(parts, fmt.Sprintf("%s %d", kv.k, kv.v))
				}
				A(fmt.Sprintf("%s竞品被提及次数：%s", mkName, strings.Join(parts, "、")))
				A("")
			}
			if len(doms) > 0 {
				A(fmt.Sprintf("%s AI 实际引用的信源域名 Top（这就是你该去铺内容的地方）：", mkName))
				A("")
				for _, kv := range sortedPairs(doms, 15) {
					A(fmt.Sprintf("- `%s` × %d", kv.k, kv.v))
				}
				A("")
			}
			if mk == "cn" && len(doms) > 0 {
				A(benchSection(doms))
			}
		}
	}

	A("## 五、本期待办")
	A("")
	A("| 优先级 | 动作 | 影响面 | 示例 |")
	A("|---|---|---:|---|")
	for _, t := range todos {
		exs := geolib.SliceStr(t["examples"])
		ex := ""
		if len(exs) > 0 {
			ex = exs[0]
		}
		if ex != "站点级" {
			ex = fmt.Sprintf("[链接](%s)", ex)
		}
		A(fmt.Sprintf("| %s | %s | %d | %s |", geolib.Str(t, "priority"), Cell(t["action"]), geolib.IntVal(t, "affected"), ex))
	}
	A("")
	A("---")
	A("")
	A(fmt.Sprintf("评分口径见 `references/method.md`。生成时间 %s。", geolib.NowISO()))
	return strings.Join(L, "\n")
}

type strInt struct {
	k string
	v int
}

func sortedPairs(m map[string]int, limit int) []strInt {
	arr := make([]strInt, 0, len(m))
	for k, v := range m {
		arr = append(arr, strInt{k, v})
	}
	sort.SliceStable(arr, func(i, j int) bool {
		if arr[i].v != arr[j].v {
			return arr[i].v > arr[j].v
		}
		return arr[i].k < arr[j].k
	})
	if len(arr) > limit {
		arr = arr[:limit]
	}
	return arr
}

func getAuditPages(aud map[string]any) []map[string]any {
	if arr, ok := aud["pages"].([]map[string]any); ok {
		return arr
	}
	if arr, ok := aud["pages"].([]any); ok {
		out := make([]map[string]any, 0, len(arr))
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

type Card struct {
	K string
	V string
}

func MarketAvgCards(metrics map[string]any) []Card {
	var cards []Card
	plats := geolib.MapVal(metrics, "platforms")
	if len(plats) == 0 {
		return cards
	}
	for _, pair := range [][2]string{{"cn", "国内"}, {"global", "海外"}} {
		mk, mkName := pair[0], pair[1]
		var rates []float64
		hasPool := false
		for _, raw := range plats {
			m, _ := raw.(map[string]any)
			if m == nil {
				continue
			}
			pm := geolib.Str(m, "market")
			if pm == "" {
				pm = "cn"
			}
			if pm != mk {
				continue
			}
			hasPool = true
			if f, ok := toFloat(m["mention_rate"]); ok {
				rates = append(rates, f)
			}
		}
		if !hasPool {
			continue
		}
		val := "未测"
		if len(rates) > 0 {
			sum := 0.0
			for _, r := range rates {
				sum += r
			}
			val = fmt.Sprintf("%.0f%%", (sum/float64(len(rates)))*100)
		}
		cards = append(cards, Card{K: mkName + "平均提及率", V: val})
	}
	return cards
}

const CSS = `
:root{--bg:#fdfcfa;--fg:#1f2328;--mut:#6b7280;--line:#e5e1d8;--acc:#1f4e79;--warn:#b4451f;--card:#fff;--stripe:rgba(31,78,121,.03)}
@media(prefers-color-scheme:dark){:root{--bg:#14161a;--fg:#e6e6e6;--mut:#9aa0a6;--line:#2c3037;--acc:#7fb3e0;--warn:#e08b5f;--card:#1b1e23;--stripe:rgba(127,179,224,.04)}}
:root[data-theme=dark]{--bg:#14161a;--fg:#e6e6e6;--mut:#9aa0a6;--line:#2c3037;--acc:#7fb3e0;--warn:#e08b5f;--card:#1b1e23;--stripe:rgba(127,179,224,.04)}
:root[data-theme=light]{--bg:#fdfcfa;--fg:#1f2328;--mut:#6b7280;--line:#e5e1d8;--acc:#1f4e79;--warn:#b4451f;--card:#fff;--stripe:rgba(31,78,121,.03)}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.75 -apple-system,"PingFang SC","Hiragino Sans GB","Microsoft YaHei",sans-serif}
.wrap{max-width:940px;margin:0 auto;padding:40px 24px 96px}
h1{font-size:28px;margin:0 0 6px;letter-spacing:-.01em;line-height:1.25}
h2{font-size:20px;margin:44px 0 14px;padding-bottom:8px;border-bottom:2px solid var(--line);color:var(--acc);line-height:1.3}
h3{font-size:16px;margin:26px 0 10px;line-height:1.35}
.sub{color:var(--mut);font-size:14px;margin-bottom:28px}
table{border-collapse:collapse;width:100%;margin:14px 0;font-size:14px}
th,td{border:1px solid var(--line);padding:8px 11px;text-align:left;vertical-align:top}
th{background:color-mix(in srgb,var(--acc) 8%,transparent);font-weight:600}
tbody tr:nth-child(even){background:var(--stripe)}
td.n,th.n{text-align:right;font-variant-numeric:tabular-nums}
.scroll{overflow-x:auto;border-radius:8px}
code{background:color-mix(in srgb,var(--fg) 8%,transparent);padding:1px 5px;border-radius:4px;font-size:13px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
pre{background:color-mix(in srgb,var(--fg) 6%,transparent);border:1px solid var(--line);border-radius:8px;padding:12px 14px;overflow-x:auto;margin:14px 0}
pre code{background:none;padding:0;font-size:13px;line-height:1.6}
blockquote{margin:14px 0;padding:8px 14px;border-left:3px solid var(--acc);background:color-mix(in srgb,var(--acc) 6%,transparent);border-radius:0 8px 8px 0;color:var(--fg)}
blockquote p{margin:4px 0}
a{color:var(--acc);text-underline-offset:3px}
ul,ol{padding-left:22px}
li{margin:4px 0}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:12px;margin:20px 0}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:14px 16px;box-shadow:0 2px 6px rgba(0,0,0,.04)}
.card .k{font-size:12px;color:var(--mut)}
.card .v{font-size:26px;font-weight:650;font-variant-numeric:tabular-nums;line-height:1.3}
.p0{color:var(--warn);font-weight:700}
hr{border:0;border-top:1px solid var(--line);margin:36px 0}
@media print{
  :root{--bg:#fff;--fg:#111;--mut:#555;--line:#ddd;--acc:#1f4e79;--warn:#b4451f;--card:#fff;--stripe:#f8f9fa}
  body{font-size:13px}
  .wrap{max-width:none;padding:0}
  .card,table,blockquote,pre{break-inside:avoid}
}
`

var (
	reMDLink   = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	reMDBold   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reMDCode   = regexp.MustCompile("`([^`]+)`")
	reTableSep = regexp.MustCompile(`^\|[\s:|-]+\|$`)
	reHeading  = regexp.MustCompile(`^(#{1,4})\s+(.*)`)
	reOrdList  = regexp.MustCompile(`^\s*\d+\.\s+(.*)`)
)

func safeReportURL(raw string) string {
	u := strings.TrimSpace(raw)
	low := strings.ToLower(u)
	if strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:") || strings.HasPrefix(low, "data:") {
		return "#"
	}
	return strings.ReplaceAll(u, `"`, "&quot;")
}

func mdInline(s string) string {
	s = html.EscapeString(s)
	s = reMDLink.ReplaceAllStringFunc(s, func(m string) string {
		sub := reMDLink.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		return fmt.Sprintf(`<a href="%s">%s</a>`, safeReportURL(sub[2]), sub[1])
	})
	s = reMDBold.ReplaceAllString(s, `<strong>$1</strong>`)
	s = reMDCode.ReplaceAllString(s, `<code>$1</code>`)
	return s
}

func MDToHTML(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var out []string
	i := 0
	for i < len(lines) {
		ln := lines[i]
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "```") {
			var codeLines []string
			i++
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				codeLines = append(codeLines, html.EscapeString(lines[i]))
				i++
			}
			if i < len(lines) {
				i++
			}
			out = append(out, "<pre><code>"+strings.Join(codeLines, "\n")+"</code></pre>")
			continue
		}
		if strings.HasPrefix(ln, "|") && i+1 < len(lines) && reTableSep.MatchString(lines[i+1]) {
			aligns := splitTableRow(lines[i+1])
			head := splitTableRow(ln)
			cls := make([]string, len(aligns))
			for idx, a := range aligns {
				if strings.HasSuffix(a, ":") {
					cls[idx] = "n"
				}
			}
			var rows [][]string
			i += 2
			for i < len(lines) && strings.HasPrefix(lines[i], "|") {
				rows = append(rows, splitTableRow(lines[i]))
				i++
			}
			var th strings.Builder
			for idx := 0; idx < len(head) && idx < len(cls); idx++ {
				th.WriteString(fmt.Sprintf(`<th class="%s">%s</th>`, cls[idx], mdInline(head[idx])))
			}
			var tb strings.Builder
			for _, r := range rows {
				tb.WriteString("<tr>")
				for idx := 0; idx < len(r) && idx < len(cls); idx++ {
					cellHTML := mdInline(r[idx])
					if strings.TrimSpace(r[idx]) == "P0" {
						cellHTML = `<span class="p0">P0</span>`
					}
					tb.WriteString(fmt.Sprintf(`<td class="%s">%s</td>`, cls[idx], cellHTML))
				}
				tb.WriteString("</tr>")
			}
			out = append(out, fmt.Sprintf(`<div class="scroll"><table><thead><tr>%s</tr></thead><tbody>%s</tbody></table></div>`, th.String(), tb.String()))
			continue
		}
		if m := reHeading.FindStringSubmatch(ln); len(m) == 3 {
			lvl := len(m[1])
			out = append(out, fmt.Sprintf("<h%d>%s</h%d>", lvl, mdInline(m[2]), lvl))
		} else if strings.HasPrefix(ln, ">") {
			var bqLines []string
			for i < len(lines) && strings.HasPrefix(lines[i], ">") {
				txt := strings.TrimSpace(strings.TrimPrefix(lines[i], ">"))
				if txt != "" {
					bqLines = append(bqLines, "<p>"+mdInline(txt)+"</p>")
				}
				i++
			}
			out = append(out, "<blockquote>"+strings.Join(bqLines, "")+"</blockquote>")
			continue
		} else if strings.HasPrefix(ln, "- ") {
			var items strings.Builder
			for i < len(lines) && strings.HasPrefix(lines[i], "- ") {
				items.WriteString("<li>" + mdInline(lines[i][2:]) + "</li>")
				i++
			}
			out = append(out, "<ul>"+items.String()+"</ul>")
			continue
		} else if om := reOrdList.FindStringSubmatch(ln); len(om) == 2 {
			var items strings.Builder
			for i < len(lines) {
				m2 := reOrdList.FindStringSubmatch(lines[i])
				if len(m2) != 2 {
					break
				}
				items.WriteString("<li>" + mdInline(m2[1]) + "</li>")
				i++
			}
			out = append(out, "<ol>"+items.String()+"</ol>")
			continue
		} else if trimmed == "---" {
			out = append(out, "<hr>")
		} else if trimmed != "" {
			out = append(out, "<p>"+mdInline(ln)+"</p>")
		}
		i++
	}
	return strings.Join(out, "\n")
}

func splitTableRow(ln string) []string {
	trimmed := strings.Trim(ln, "|")
	parts := strings.Split(trimmed, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func BuildHTML(title, md string, cards []Card) string {
	var cardHTML strings.Builder
	for _, c := range cards {
		cardHTML.WriteString(fmt.Sprintf(`<div class="card"><div class="k">%s</div><div class="v">%s</div></div>`,
			html.EscapeString(c.K), html.EscapeString(c.V)))
	}
	return fmt.Sprintf(
		`<!doctype html><html lang=zh-CN><head><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1"><title>%s</title><style>%s</style></head><body><div class=wrap><div class="cards">%s</div>%s</div></body></html>`,
		html.EscapeString(title), CSS, cardHTML.String(), MDToHTML(md))
}

var RunFunc = Run

func Run(slug string) string {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	pdir := geolib.ProjectDir(slug)
	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if len(aud) == 0 {
		geolib.Die("缺 audit 数据，先运行 audit")
	}
	today := geolib.Today()
	metrics, ok, _ := st.Snapshots().GetMetrics(ctx, slug, today)
	if !ok || metrics == nil {
		_, metrics, _, _ = st.Snapshots().LatestMetrics(ctx, slug)
	}
	curMDate := today
	if metrics != nil && geolib.Str(metrics, "date") != "" {
		curMDate = geolib.Str(metrics, "date")
	}
	pm := PrevMetrics(slug, curMDate)
	pa := PrevAudit(slug)

	todos := CollectTodos(aud)
	md := BuildMarkdown(cfg, aud, metrics, pm, pa, todos)

	gd := geolib.MapVal(aud, "grade_distribution")
	cdCount := geolib.IntVal(gd, "C") + geolib.IntVal(gd, "D")
	p0Count := 0
	for _, t := range todos {
		if geolib.Str(t, "priority") == "P0" {
			p0Count++
		}
	}
	cards := []Card{
		{K: "站点均分", V: fmt.Sprintf("%v", aud["avg_score"])},
		{K: "抓取页数", V: fmt.Sprintf("%v", aud["page_count"])},
		{K: "待改造页(C/D)", V: fmt.Sprintf("%d", cdCount)},
		{K: "P0 待办", V: fmt.Sprintf("%d", p0Count)},
	}
	cards = append(cards, MarketAvgCards(metrics)...)

	outdir := filepath.Join(pdir, "reports", today)
	_ = os.MkdirAll(outdir, 0o755)
	_ = os.WriteFile(filepath.Join(outdir, "report.md"), []byte(md), 0o644)
	brandName := geolib.Str(geolib.MapVal(cfg, "brand"), "name")
	htmlPath := filepath.Join(outdir, "report.html")
	_ = os.WriteFile(htmlPath, []byte(BuildHTML(fmt.Sprintf("%s GEO 报告 %s", brandName, today), md, cards)), 0o644)
	_ = os.WriteFile(filepath.Join(pdir, "reports", "latest.md"), []byte(md), 0o644)
	_ = st.States().SetState(ctx, slug, store.StateTodos, todos)

	_ = st.Snapshots().UpsertAuditHistory(ctx, slug, today, map[string]any{
		"avg_score":          aud["avg_score"],
		"grade_distribution": gd,
		"page_count":         aud["page_count"],
		"date":               today,
	})
	geolib.Info("报告已生成 → " + htmlPath)
	return htmlPath
}
