package tasks

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/benchmark"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var Packages = []string{"实体消歧", "页面技术", "内容矩阵", "标题体系", "知识库", "外部证据", "监测闭环"}
var Owners = []string{"开发", "内容", "市场", "GEO顾问", "法务", "设计"}
var Effort = map[string]string{"S": "≤0.5 人日", "M": "1–3 人日", "L": "≥5 人日"}
var RiskLabel = map[string]string{"low": "低风险快速优化", "watch": "需观察的内容调整", "high": "高风险技术改造"}

var highChecks = map[string]bool{
	"site.no_ai_bot_block": true, "site.no_ai_ua_block": true,
	"pages.static_text": true, "pages.no_noindex": true,
}

var lowChecks = map[string]bool{
	"site.has_sitemap": true, "site.robots_sitemap_declared": true,
	"site.has_llms_txt": true, "site.llms_txt_valid": true, "pages.has_jsonld": true,
}

type Seq struct {
	n int
}

func NewSeq() *Seq { return &Seq{n: 0} }

func (s *Seq) Next() string {
	s.n++
	return fmt.Sprintf("T-%03d", s.n)
}

func RiskOf(t map[string]any) string {
	acc := geolib.MapVal(t, "acceptance")
	check := geolib.Str(acc, "check")
	if highChecks[check] || strings.Contains(geolib.Str(t, "title"), "部分路径封禁") {
		return "high"
	}
	if lowChecks[check] {
		return "low"
	}
	pkg := geolib.Str(t, "package")
	if pkg == "外部证据" || pkg == "知识库" {
		return "low"
	}
	return "watch"
}

func newTask(tid, priority, pkg, title, why, action, owner, effort string, acceptance map[string]any, market string, affected []string) map[string]any {
	if market == "" {
		market = "both"
	}
	if affected == nil {
		affected = []string{}
	}
	return map[string]any{
		"id":         tid,
		"priority":   priority,
		"package":    pkg,
		"market":     market,
		"title":      title,
		"why":        why,
		"action":     action,
		"owner":      owner,
		"effort":     effort,
		"window":     "30天",
		"affected":   affected,
		"acceptance": acceptance,
		"status":     "todo",
		"assets":     []any{},
		"evidence":   []any{},
		"closed_at":  nil,
	}
}

func hasIssue(page map[string]any, code, textFallback string) bool {
	if rawCodes, exists := page["issue_codes"]; exists && rawCodes != nil {
		for _, c := range geolib.SliceStr(rawCodes) {
			if c == code {
				return true
			}
		}
		return false
	}
	for _, iss := range geolib.SliceStr(page["issues"]) {
		if strings.Contains(iss, textFallback) {
			return true
		}
	}
	return false
}

func FromAudit(aud map[string]any, cfg map[string]any, seq *Seq) []map[string]any {
	if geolib.BoolVal(aud, "no_site") || !geolib.HasSite(cfg) {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0)
	site := geolib.MapVal(aud, "site")
	if site == nil {
		site = map[string]any{}
	}
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	var pages []map[string]any
	if rawPages, ok := aud["pages"].([]any); ok {
		for _, it := range rawPages {
			if m, ok := it.(map[string]any); ok {
				pages = append(pages, m)
			}
		}
	} else if typedPages, ok := aud["pages"].([]map[string]any); ok {
		pages = typedPages
	}

	var weak []string
	for _, p := range pages {
		if geolib.FloatVal(p, "score") < 65 {
			weak = append(weak, geolib.Str(p, "url"))
		}
	}
	_ = weak

	if blocked := geolib.SliceStr(site["ai_bots_blocked"]); len(blocked) > 0 {
		out = append(out, newTask(seq.Next(), "P0", "页面技术",
			"解除 robots.txt 对 AI 抓取器的封禁",
			fmt.Sprintf("robots 封禁 %s，这些引擎永远抓不到你（method.md 可抓取性）", strings.Join(blocked, "、")),
			"移除对应 Disallow，或改为仅屏蔽后台路径", "开发", "S",
			map[string]any{"type": "auto", "check": "site.no_ai_bot_block", "desc": "重抓后 robots 不再整站封禁任何 AI 抓取器"},
			"both", nil))
	}
	if uaBlocked := geolib.SliceStr(site["ai_ua_blocked"]); len(uaBlocked) > 0 {
		out = append(out, newTask(seq.Next(), "P0", "页面技术",
			"解除 WAF/CDN 对 AI 爬虫的差异封锁",
			fmt.Sprintf("普通浏览器 200，但换 %s 的 UA 抓首页被拒——robots 放行没用，引擎侧等于不存在，且站长在浏览器里看不出来", strings.Join(uaBlocked, "、")),
			"到 CDN/防火墙（Cloudflare Bot Fight、阿里云 WAF 等）给这些爬虫 UA 加白名单，不要用「拦所有 bot」的一刀切规则", "开发", "S",
			map[string]any{"type": "auto", "check": "site.no_ai_ua_block", "desc": "重抓时用 AI 爬虫 UA 探测首页不再被拒"},
			"both", nil))
	}
	if partialRaw, ok := site["ai_bots_partial"].([]any); ok {
		for _, it := range partialRaw {
			p, _ := it.(map[string]any)
			if p == nil {
				continue
			}
			rule := geolib.Str(p, "rule")
			if rule == "" {
				rule = "封禁规则"
			}
			paths := geolib.SliceStr(p["paths"])
			p0 := ""
			if len(paths) > 0 {
				p0 = paths[0]
			}
			out = append(out, newTask(seq.Next(), "P1", "页面技术",
				fmt.Sprintf("核对 robots 对 %s 的部分路径封禁", geolib.Str(p, "bot")),
				fmt.Sprintf("%d/%d 个抽样内容页命中 %s（如 %s）。封搜索结果页/带参数页是对的，封内容页是自伤",
					geolib.IntVal(p, "count"), geolib.IntVal(p, "sampled"), rule, p0),
				"逐条核对命中的 Disallow：确认只封低价值路径（站内搜索、会话参数、结账页），内容页被误伤的改规则放行", "开发", "S",
				map[string]any{"type": "manual", "desc": "封禁是刻意为之（低价值页）而非误伤内容页，需人工确认"},
				"both", nil))
		}
	}
	if !geolib.BoolVal(site, "has_sitemap") {
		out = append(out, newTask(seq.Next(), "P0", "页面技术", "补 sitemap.xml 并提交各搜索引擎",
			"无 sitemap，收录效率和覆盖面打折（method.md 可抓取性）",
			"生成 sitemap.xml，robots.txt 里声明，提交百度/必应/Google/夸克",
			"开发", "S",
			map[string]any{"type": "auto", "check": "site.has_sitemap", "desc": "重抓能取到 sitemap.xml"},
			"both", nil))
	} else if v, exists := site["robots_sitemap_declared"]; exists && v == false {
		out = append(out, newTask(seq.Next(), "P2", "页面技术", "robots.txt 里声明 Sitemap: 行",
			"sitemap 存在但 robots 没声明，AI 抓取器发现新页面更慢",
			"在 robots.txt 末尾加一行 `Sitemap: <完整 URL>`", "开发", "S",
			map[string]any{"type": "auto", "check": "site.robots_sitemap_declared", "desc": "robots.txt 含 Sitemap: 声明"},
			"both", nil))
	}
	if !geolib.BoolVal(site, "has_llms_txt") {
		out = append(out, newTask(seq.Next(), "P1", "知识库", "上线 /llms.txt 官方事实索引",
			"低成本给 AI 一份人工整理的官方索引，国内很多站没做（content-patterns.md 第 7 节）",
			"用 `geolook generate --asset llms` 产出后部署到网站根目录", "开发", "S",
			map[string]any{"type": "auto", "check": "site.has_llms_txt", "desc": "重抓能取到 /llms.txt"},
			"both", nil))
	} else {
		lch := geolib.MapVal(site, "llms_txt_check")
		var bads []string
		if lch != nil {
			for _, key := range []string{"broken", "robots_blocked"} {
				if arr, ok := lch[key].([]any); ok {
					for _, it := range arr {
						if m, ok := it.(map[string]any); ok {
							if u := geolib.Str(m, "url"); u != "" {
								bads = append(bads, u)
							}
						}
					}
				}
			}
		}
		if len(bads) > 0 {
			if len(bads) > 10 {
				bads = bads[:10]
			}
			out = append(out, newTask(seq.Next(), "P1", "知识库", "修复 llms.txt 里的失效/被封链接",
				"llms.txt 只有指向可抓取的有效页面才有意义；指向 404 或被 robots 封禁的页面等于递给 AI 一份坏地图",
				"逐条修复：失效链接改成有效 URL 或删掉；被 robots 封禁的路径解除封禁或换页面",
				"开发", "S",
				map[string]any{"type": "auto", "check": "site.llms_txt_valid", "desc": "llms.txt 抽样链接全部 200 且未被 robots 封禁"},
				"both", bads))
		}
	}

	if noisy := geolib.IntVal(site, "sitemap_noisy_urls"); noisy > 0 {
		out = append(out, newTask(seq.Next(), "P2", "页面技术", "清理 sitemap 里的低价值 URL",
			fmt.Sprintf("sitemap 含 %d 条带参数/搜索/翻页 URL（如 %s），会把低质片段灌进检索索引、稀释实体表征（method.md 可抓取性）",
				noisy, geolib.Str(site, "sitemap_noisy_example")),
			"sitemap 只保留值得被引用的规范页；低价值路径用 robots 通配符挡掉（`Disallow: /*?session=`、`Disallow: /search?`）", "开发", "S",
			map[string]any{"type": "auto", "check": "site.sitemap_clean", "desc": "sitemap 里不再有带参数/搜索/翻页 URL"},
			"both", nil))
	}

	lc := geolib.MapVal(aud, "language_coverage")
	if lc != nil {
		cp := geolib.IntVal(lc, "content_pages")
		hp := geolib.IntVal(lc, "hreflang_pages")
		if geolib.BoolVal(lc, "multilingual") && cp > 0 && float64(hp)/float64(cp) < 0.3 {
			out = append(out, newTask(seq.Next(), "P1", "页面技术", "多语言页面补 hreflang 声明",
				fmt.Sprintf("多语言站但只有 %d/%d 个内容页声明 hreflang，引擎会把各语言版本当重复内容，跨市场检索时挂错语言页面", hp, cp),
				"每个多语言页面加全套 `<link rel=\"alternate\" hreflang>` 互指（含 x-default），与 canonical 保持一致", "开发", "M",
				map[string]any{"type": "auto", "check": "site.hreflang_gte:0.5", "desc": "内容页 hreflang 覆盖率 ≥ 50%"},
				"both", nil))
		}
		en := geolib.IntVal(lc, "en_pages")
		zh := geolib.IntVal(lc, "zh_pages")
		if (market == "global" || market == "both") && en == 0 {
			out = append(out, newTask(seq.Next(), "P0", "内容矩阵", "建英文原生内容区",
				"海外 AI 引用的可识别语言里英文占 82.90%–95.07%，机翻页进不了候选池（global-platforms.md）",
				"至少 8 个英文原生页面：首页、产品、定价、对比、FAQ、案例 ×3。不是翻译中文页",
				"内容", "L", map[string]any{"type": "auto", "check": "site.en_pages_gte:8", "desc": "英文有效内容页 ≥ 8"},
				"global", nil))
		} else if market == "both" && en > 0 && zh > 0 {
			maxZE := en
			if zh > maxZE {
				maxZE = zh
			}
			diff := en - zh
			if diff < 0 {
				diff = -diff
			}
			if float64(diff) > float64(maxZE)*0.7 {
				thin := "中文"
				if en < zh {
					thin = "英文"
				}
				out = append(out, newTask(seq.Next(), "P1", "内容矩阵", fmt.Sprintf("补齐%s侧内容，中英对等", thin),
					fmt.Sprintf("中文 %d 页 / 英文 %d 页严重不对等，%s侧是短板", zh, en, thin),
					fmt.Sprintf("把%s侧页面数补到与另一侧相差 30%% 以内", thin), "内容", "L",
					map[string]any{"type": "auto", "check": "site.lang_balance:0.7", "desc": "中英页面数差距 ≤ 70%"},
					"both", nil))
			}
		}
	}

	var spa []string
	for _, p := range pages {
		if hasIssue(p, "SPA_SHELL", "静态 HTML 里几乎没有正文") {
			spa = append(spa, geolib.Str(p, "url"))
		}
	}
	if len(spa) > 0 {
		t := newTask(seq.Next(), "P0", "页面技术", "修复前端渲染空壳页（SSR / 预渲染）",
			"静态 HTML 无正文，多数 AI 抓取器看到的是空白页——国内官网最常见致命伤（method.md 可抓取性）",
			"对受影响路由启用 SSR 或预渲染，确保 curl 拿到的 HTML 含完整正文",
			"开发", "M", map[string]any{"type": "auto", "check": "pages.static_text", "desc": "受影响页面重抓后正文词数 ≥ 120"},
			"both", spa)
		t["baseline_count"] = len(spa)
		out = append(out, t)
	}

	var noidx []string
	for _, p := range pages {
		if hasIssue(p, "NOINDEX", "noindex") || hasIssue(p, "XROBOTS_NOINDEX", "X-Robots-Tag") {
			noidx = append(noidx, geolib.Str(p, "url"))
		}
	}
	if len(noidx) > 0 {
		t := newTask(seq.Next(), "P0", "页面技术", "移除内容页上的 noindex（meta / X-Robots-Tag）",
			"带 noindex 的页面等于主动退出候选池；X-Robots-Tag 是响应头，源码里看不到，常常是 CDN 或中间件配置带病上线",
			"逐页确认 noindex 是否刻意；不是的话删掉 meta robots noindex，并检查 CDN/网关有没有全局注入 X-Robots-Tag 头",
			"开发", "S", map[string]any{"type": "auto", "check": "pages.no_noindex", "desc": "受影响页面重抓后不再带 noindex"},
			"both", noidx)
		t["baseline_count"] = len(noidx)
		out = append(out, t)
	}

	var noSchema []string
	for _, p := range pages {
		if len(geolib.SliceStr(p["jsonld_types"])) == 0 {
			noSchema = append(noSchema, geolib.Str(p, "url"))
		}
	}
	if len(noSchema) > 0 {
		t := newTask(seq.Next(), "P0", "页面技术", "全站补 JSON-LD 结构化数据",
			"无结构化数据，机器读不懂这页在讲什么实体（method.md 权威信号）",
			"用 `geolook generate --asset jsonld` 产出补丁，按页面类型挂 Organization / SoftwareApplication / Article / FAQPage / BreadcrumbList",
			"开发", "M", map[string]any{"type": "auto", "check": "pages.has_jsonld", "desc": "受影响页面重抓后含 JSON-LD"},
			"both", noSchema)
		t["baseline_count"] = len(noSchema)
		out = append(out, t)
	}

	gain := map[string]string{
		"数字事实": "+61.6%", "定义": "+57.3%", "对比": "+55.3%", "操作步骤": "+41.2%",
		"FAQ": "利于问答召回（格式本身无增益）",
	}
	var blockGaps []map[string]any
	if rawBG, ok := aud["block_gap"].([]any); ok {
		for _, it := range rawBG {
			if m, ok := it.(map[string]any); ok {
				blockGaps = append(blockGaps, m)
			}
		}
	} else if typedBG, ok := aud["block_gap"].([]map[string]any); ok {
		blockGaps = typedBG
	}
	for _, g := range blockGaps {
		mp := geolib.IntVal(g, "missing_pages")
		tot := geolib.IntVal(g, "total")
		thresh := math.Max(3, float64(tot)*0.3)
		if float64(mp) >= thresh {
			blk := geolib.Str(g, "block")
			var miss []string
			for _, p := range pages {
				if !blockVal(p["blocks"], blk) {
					miss = append(miss, geolib.Str(p, "url"))
				}
			}
			aff := miss
			if len(aff) > 30 {
				aff = aff[:30]
			}
			gv := gain[blk]
			if gv == "" {
				gv = "—"
			}
			t := newTask(seq.Next(), "P1", "内容矩阵", fmt.Sprintf("全站补「%s」抽取块", blk),
				fmt.Sprintf("%d/%d 页缺失；实测影响力增益 %s（method.md 可抽取块）", mp, tot, gv),
				fmt.Sprintf("参照 content-patterns.md，在核心页补%s块；定义句需与事实卡逐字一致", blk),
				"内容", "M", map[string]any{"type": "auto", "check": "pages.block:" + blk, "desc": fmt.Sprintf("缺「%s」的页面数下降 ≥ 50%%", blk)},
				"both", aff)
			t["baseline_count"] = len(miss)
			out = append(out, t)
		}
	}

	var noquote []string
	for _, p := range pages {
		if hasIssue(p, "NO_QUOTABLE_PASSAGE", "可独立引用的段落") {
			noquote = append(noquote, geolib.Str(p, "url"))
		}
	}
	if len(noquote) >= 2 {
		aff := noquote
		if len(aff) > 30 {
			aff = aff[:30]
		}
		t := newTask(seq.Next(), "P1", "内容矩阵", "核心页改出可独立引用的证据段",
			fmt.Sprintf("%d 页正文不短但没有一段自包含可引——每段要么太短、要么没有数字/定义/步骤等硬信息。检索的最小单元是段落，不是页面（method.md 段落级可引）", len(noquote)),
			"每页挑 2–3 个核心 H2 小节改成证据段：60 词以上、含具体数字或定义句或操作步骤，段落开头直接回答小节标题的问题",
			"内容", "M", map[string]any{"type": "auto", "check": "pages.quotable", "desc": "受影响页面「无可引段落」数下降 ≥ 50%"},
			"both", aff)
		t["baseline_count"] = len(noquote)
		out = append(out, t)
	}

	var short []string
	for _, p := range pages {
		wc := geolib.IntVal(p, "word_count")
		if wc >= 100 && wc < 1000 {
			short = append(short, geolib.Str(p, "url"))
		}
	}
	if len(short) >= 3 {
		aff := short
		if len(aff) > 30 {
			aff = aff[:30]
		}
		t := newTask(seq.Next(), "P1", "内容矩阵", "核心页正文扩到 1000+ 词",
			"高影响力页面平均 1,943 词，Bottom 四分位仅 170 词（method.md 内容长度）",
			"优先扩产品页、案例页、对比页；加定义、数字表、步骤、边界说明，不是灌水",
			"内容", "L", map[string]any{"type": "auto", "check": "pages.wordcount_gte:1000", "desc": "正文 <1000 词的页面数下降 ≥ 40%"},
			"both", aff)
		t["baseline_count"] = len(short)
		out = append(out, t)
	}

	var thinH2 []string
	for _, p := range pages {
		dims := geolib.MapVal(p, "dimensions")
		if len(dims) > 0 && geolib.FloatVal(p, "score") < 70 {
			thinH2 = append(thinH2, geolib.Str(p, "url"))
		}
	}
	if geolib.FloatVal(aud, "avg_score") < 70 {
		if len(thinH2) > 10 {
			thinH2 = thinH2[:10]
		}
		out = append(out, newTask(seq.Next(), "P1", "页面技术", fmt.Sprintf("站点均分从 %v 提到 70", aud["avg_score"]),
			"均分低于 70 说明整体处于「需要改造」区间（method.md 评分口径）",
			"按 audit.json 里分数最低的 10 页逐页改：H1 唯一、H2 拆到 6–10 节、列表密度 ≥0.35、加更新日期",
			"内容", "L", map[string]any{"type": "auto", "check": "site.avg_score_gte:70", "desc": "重跑 audit 均分 ≥ 70"},
			"both", thinH2))
	}
	return out
}

func blockVal(blocks any, key string) bool {
	switch m := blocks.(type) {
	case map[string]bool:
		return m[key]
	case map[string]any:
		b, _ := m[key].(bool)
		return b
	}
	return false
}

func FromMetrics(metrics map[string]any, cfg map[string]any, seq *Seq) []map[string]any {
	out := make([]map[string]any, 0)
	if metrics == nil {
		return out
	}
	plats := geolib.MapVal(metrics, "platforms")
	if len(plats) == 0 {
		return out
	}
	target := 0.3
	if tgts := geolib.MapVal(cfg, "targets"); tgts != nil {
		if v, ok := tgts["mention_rate"]; ok && v != nil {
			target = geolib.FloatVal(tgts, "mention_rate")
		}
	}

	for _, pair := range [][2]string{{"cn", "国内"}, {"global", "海外"}} {
		mk, mkName := pair[0], pair[1]
		var rates []float64
		var own []float64
		hasRows := false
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
			hasRows = true
			if v, exists := m["mention_rate"]; exists && v != nil {
				rates = append(rates, geolib.FloatVal(m, "mention_rate"))
			}
			if v, exists := m["own_domain_cite_rate"]; exists && v != nil {
				own = append(own, geolib.FloatVal(m, "own_domain_cite_rate"))
			}
		}
		if !hasRows {
			continue
		}
		if len(rates) > 0 {
			sum := 0.0
			for _, v := range rates {
				sum += v
			}
			avg := sum / float64(len(rates))
			if avg < target {
				out = append(out, newTask(seq.Next(), "P1", "监测闭环",
					fmt.Sprintf("%s无提示提及率 %.0f%% → %.0f%%", mkName, avg*100, target*100),
					fmt.Sprintf("%s市场 %d 个已测平台的无提示提及率均值仅 %.0f%%，说明还没进入候选集（method.md 三段漏斗 ①②）", mkName, len(rates), avg*100),
					"这是内容矩阵 + 外部信源两个包的综合结果指标，不单独派工，用于季度验收",
					"GEO顾问", "L",
					map[string]any{"type": "auto", "check": fmt.Sprintf("metrics.mention_rate_gte:%s:%v", mk, target),
						"desc": fmt.Sprintf("%s平均无提示提及率 ≥ %.0f%%", mkName, target*100)},
					mk, nil))
			}
		}
		if len(own) > 0 {
			sum := 0.0
			for _, v := range own {
				sum += v
			}
			avgOwn := sum / float64(len(own))
			if avgOwn < 0.1 {
				out = append(out, newTask(seq.Next(), "P1", "外部证据",
					fmt.Sprintf("%s让官网进得了 AI 的检索结果", mkName),
					fmt.Sprintf("%s引用官网率 %.0f%%。官网内容再对，检索不到等于不存在", mkName, avgOwn*100),
					"提交各引擎收录；在高频被引域名上发带官网链接的内容；母品牌/关联站挂子产品入口",
					"市场", "M",
					map[string]any{"type": "auto", "check": fmt.Sprintf("metrics.own_cite_gte:%s:0.1", mk),
						"desc": fmt.Sprintf("%s引用官网率 ≥ 10%%", mkName)},
					mk, nil))
			}
		}
	}
	return out
}

func FromBenchmark(bench map[string]any, _ map[string]any, seq *Seq) []map[string]any {
	out := make([]map[string]any, 0)
	if bench == nil {
		return out
	}
	missing, _ := bench["cross_platform_missing"].([]map[string]any)
	var rankDoms, platDoms []string
	for _, m := range missing {
		cat := geolib.Str(m, "category")
		dom := geolib.Str(m, "domain")
		if strings.Contains(cat, "榜单") {
			rankDoms = append(rankDoms, dom)
		}
		if cat == "内容平台" {
			platDoms = append(platDoms, dom)
		}
	}
	if len(rankDoms) > 0 {
		out = append(out, newTask(seq.Next(), "P1", "外部证据", "拿下榜单/品牌库站词条",
			"仅 28 个榜单站域名占全库引用 9.1%，且引用位置全库最靠前；AI 回答「有哪些/哪个好/怎么选」时最省事就是抄现成榜单（cn-source-ranking.md）",
			"提交词条："+joinBackticks(rankDoms), "市场", "M",
			map[string]any{"type": "auto", "check": "external.any:" + strings.Join(rankDoms, ","), "desc": "采样中出现任一榜单站引用"},
			"cn", nil))
	}
	if len(platDoms) > 0 {
		out = append(out, newTask(seq.Next(), "P1", "外部证据", "进内容平台生态",
			"内容平台四家占全库引用 16.4%；qq.com 是元宝 20.5% 的来源，toutiao.com 是豆包系入口（cn-source-ranking.md）",
			"开设并持续运营："+joinBackticks(platDoms), "内容", "L",
			map[string]any{"type": "auto", "check": "external.any:" + strings.Join(platDoms, ","), "desc": "采样中出现任一内容平台引用"},
			"cn", nil))
	}
	if gaps, ok := bench["ecosystem_gaps"].([]map[string]any); ok {
		for _, g := range gaps {
			dom := geolib.Str(g, "domain")
			why := geolib.Str(g, "why")
			out = append(out, newTask(seq.Next(), "P2", "外部证据", "跨过平台生态门槛："+dom,
				why+"——不进这个站，对应平台基本进不去（cn-source-ranking.md 第三节）",
				fmt.Sprintf("在 `%s` 建立内容存在（收录/账号/词条）", dom), "市场", "M",
				map[string]any{"type": "auto", "check": "external.any:" + dom, "desc": fmt.Sprintf("采样中出现 %s 引用", dom)},
				"cn", nil))
		}
	}
	return out
}

func joinBackticks(arr []string) string {
	parts := make([]string, len(arr))
	for i, s := range arr {
		parts[i] = "`" + s + "`"
	}
	return strings.Join(parts, "、")
}

func EntityTasks(cfg map[string]any, seq *Seq) []map[string]any {
	b := geolib.MapVal(cfg, "brand")
	name := geolib.Str(b, "name")
	return []map[string]any{
		newTask(seq.Next(), "P0", "实体消歧", "统一一句话定义，四处逐字一致",
			"口径不一致是 AI 描述品牌漂移的头号原因（content-patterns.md 第 6 节）",
			fmt.Sprintf("把「%s」的定义句同步到：首页首屏、关于页、JSON-LD description、llms.txt。逐字相同", name),
			"内容", "S", map[string]any{"type": "manual", "desc": "四处定义句文本完全一致（人工核对）"}, "both", nil),
		newTask(seq.Next(), "P0", "知识库", "建品牌事实卡并标注证据等级",
			"所有内容生产的事实底座；无来源的事实一律标待确认（method.md 采样纪律）",
			"填 content/facts.md：实体、别名、产品、关键数字、适用与不适用、禁用表达；每条标 A–E",
			"GEO顾问", "M", map[string]any{"type": "manual", "desc": "facts.md 存在且每条事实有证据等级"}, "both", nil),
		newTask(seq.Next(), "P1", "知识库", "百科词条（实体消歧地基）",
			"百科是品牌实体消歧的地基；baidu.com 同时是百度AI 37.7%、文心 29.0% 的引用来源",
			"提交百度百科；海外市场同步争取 Wikipedia（需第三方来源支撑）", "市场", "M",
			map[string]any{"type": "manual", "desc": "词条通过审核并上线"}, "both", nil),
		newTask(seq.Next(), "P1", "监测闭环", "接入 AI 流量归因（渠道组 + 日志 + 来源快照）",
			"只测「被引用」不测「带来转化」，监测就是汇报表演；AI 来源会话是可见性投入的业务对账单（references/attribution.md）",
			"用 `geolook generate --asset attribution` 产出配置包：GA4 建「AI 引擎」渠道组、服务器日志跑统计脚本、转化事件保存来源快照。报告口径写「可归因 ≥ N」，不外推",
			"开发", "S", map[string]any{"type": "manual", "desc": "渠道组已建、日志脚本可跑、转化事件带来源快照（人工确认）"}, "both", nil),
	}
}

func Build(slug string) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		if geolib.HasSite(cfg) {
			geolib.Die("缺 audit 数据，先运行 audit")
		}
		aud = map[string]any{"site": map[string]any{}, "pages": []any{}, "block_gap": []any{}, "no_site": true}
	}

	_, metrics, _, _ := st.Snapshots().LatestMetrics(ctx, slug)

	var bench map[string]any
	if metrics != nil {
		doms := make(map[string]int)
		for _, raw := range geolib.MapVal(metrics, "platforms") {
			m, _ := raw.(map[string]any)
			if m == nil {
				continue
			}
			pm := geolib.Str(m, "market")
			if pm == "" {
				pm = "cn"
			}
			if pm == "cn" {
				for k := range geolib.MapVal(m, "top_cited_domains") {
					doms[k] += geolib.IntVal(geolib.MapVal(m, "top_cited_domains"), k)
				}
			}
		}
		if len(doms) > 0 {
			bench = benchmark.Compare(doms)
		}
	}

	seq := NewSeq()
	tasksList := make([]map[string]any, 0)
	tasksList = append(tasksList, EntityTasks(cfg, seq)...)
	tasksList = append(tasksList, FromAudit(aud, cfg, seq)...)
	tasksList = append(tasksList, FromMetrics(metrics, cfg, seq)...)
	tasksList = append(tasksList, FromBenchmark(bench, cfg, seq)...)

	win := map[string]string{"P0": "30天", "P1": "60天", "P2": "90天"}
	for _, t := range tasksList {
		w := win[geolib.Str(t, "priority")]
		if w == "" {
			w = "90天"
		}
		t["window"] = w
		t["risk"] = RiskOf(t)
	}

	oldData := Load(slug)
	oldByID := make(map[string]map[string]any)
	oldByTitle := make(map[string]map[string]any)
	if oldTasks, ok := oldData["tasks"].([]any); ok {
		for _, it := range oldTasks {
			if m, ok := it.(map[string]any); ok {
				oldByID[geolib.Str(m, "id")] = m
				oldByTitle[geolib.Str(m, "title")] = m
			}
		}
	}
	for _, t := range tasksList {
		id := geolib.Str(t, "id")
		title := geolib.Str(t, "title")
		var prev map[string]any
		if cand, ok := oldByID[id]; ok && geolib.Str(cand, "title") == title {
			prev = cand
		} else {
			prev = oldByTitle[title]
		}
		if prev != nil {
			st := geolib.Str(prev, "status")
			if st == "" {
				st = "todo"
			}
			t["status"] = st
			if ev, ok := prev["evidence"].([]any); ok {
				t["evidence"] = ev
			}
			if as, ok := prev["assets"].([]any); ok {
				t["assets"] = as
			}
			t["closed_at"] = prev["closed_at"]
		}
	}

	var mDate any
	if metrics != nil {
		mDate = metrics["date"]
	}
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	data := map[string]any{
		"slug":         slug,
		"generated_at": geolib.NowISO(),
		"market":       market,
		"baseline": map[string]any{
			"avg_score":    aud["avg_score"],
			"pages":        aud["page_count"],
			"metrics_date": mDate,
		},
		"summary": Summarize(tasksList),
		"tasks":   tasksList,
	}
	_ = st.States().SaveTasks(ctx, slug, data)
	geolib.Info(fmt.Sprintf("生成 %d 条工单", len(tasksList)))
	return data
}

func Summarize(tasksList []map[string]any) map[string]any {
	byPrio := make(map[string]int, 3)
	for _, p := range []string{"P0", "P1", "P2"} {
		c := 0
		for _, t := range tasksList {
			if geolib.Str(t, "priority") == p {
				c++
			}
		}
		byPrio[p] = c
	}
	byStatus := make(map[string]int, 5)
	for _, s := range []string{"todo", "doing", "done", "blocked", "wontfix"} {
		c := 0
		for _, t := range tasksList {
			if geolib.Str(t, "status") == s {
				c++
			}
		}
		byStatus[s] = c
	}
	byPkg := make(map[string]int)
	for _, pkg := range Packages {
		c := 0
		for _, t := range tasksList {
			if geolib.Str(t, "package") == pkg {
				c++
			}
		}
		if c > 0 {
			byPkg[pkg] = c
		}
	}
	byMkt := make(map[string]int, 3)
	for _, mk := range []string{"cn", "global", "both"} {
		c := 0
		for _, t := range tasksList {
			if geolib.Str(t, "market") == mk {
				c++
			}
		}
		byMkt[mk] = c
	}
	autoVer := 0
	for _, t := range tasksList {
		if geolib.Str(geolib.MapVal(t, "acceptance"), "type") == "auto" {
			autoVer++
		}
	}
	return map[string]any{
		"total":           len(tasksList),
		"by_priority":     byPrio,
		"by_status":       byStatus,
		"by_package":      byPkg,
		"by_market":       byMkt,
		"auto_verifiable": autoVer,
	}
}

func Load(slug string) map[string]any {
	raw, ok, _ := store.MustDefault().States().GetState(context.Background(), slug, store.StateTasks)
	if !ok {
		return map[string]any{"tasks": []any{}}
	}
	m, _ := raw.(map[string]any)
	if m == nil {
		return map[string]any{"tasks": []any{}}
	}
	return m
}

func TasksSlice(data map[string]any) []map[string]any {
	if arr, ok := data["tasks"].([]map[string]any); ok {
		return arr
	}
	if arr, ok := data["tasks"].([]any); ok {
		out := make([]map[string]any, 0, len(arr))
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return []map[string]any{}
}

func Save(slug string, data map[string]any) {
	tasksList := TasksSlice(data)
	data["summary"] = Summarize(tasksList)
	_ = store.MustDefault().States().SaveTasks(context.Background(), slug, data)
}

func SetStatus(slug, taskID, status, note string) (map[string]any, error) {
	var updated map[string]any
	err := geolib.ProjectLock(slug, func() error {
		data := Load(slug)
		tasksList := TasksSlice(data)
		for _, t := range tasksList {
			if geolib.Str(t, "id") == taskID {
				t["status"] = status
				if note != "" {
					ev, _ := t["evidence"].([]any)
					ev = append(ev, map[string]any{"at": geolib.NowISO(), "note": note})
					t["evidence"] = ev
				}
				if status == "done" {
					t["closed_at"] = geolib.NowISO()
				}
				data["tasks"] = tasksList
				Save(slug, data)
				geolib.Info(fmt.Sprintf("%s → %s", taskID, status))
				updated = t
				return nil
			}
		}
		return fmt.Errorf("工单 %s 不存在", taskID)
	})
	return updated, err
}
