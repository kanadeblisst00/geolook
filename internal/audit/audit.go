package audit

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var (
	ReDefinition = regexp.MustCompile(`(?i)(是一[款种个家类]|是指|指的是|定义为|全称[为是]|又称|简称为?|属于一[种类]|とは|を指す|と呼ばれ|の略|\bis an? \w+|\brefers to\b|\bis defined as\b|\bstands for\b)`)
	ReNumber     = regexp.MustCompile(`\d[\d,\.]*\s*(%|％|万|亿|千|倍|元|美元|人|家|个|天|小时|分钟|秒|次|条|款|年|月|件|社|名|回|億|円|時間|percent|x\b|hours?|days?|users?|customers?)`)
	ReCompare    = regexp.MustCompile(`(?i)(对比|相比|区别|差异|优于|不如|竞品|替代|选型|哪个好|比較|違い|\bvs\.?\b|\bversus\b|\balternatives?\b)`)
	ReHowto      = regexp.MustCompile(`(?i)(第[一二三四五六七八九十\d]+步|步骤\s*[一二三四五六七八九十\d]|操作流程|手順|ステップ\s*\d|使い方|\bstep\s*\d|\bhow to\b)`)
	ReHowtoSoft  = regexp.MustCompile(`(如何|怎么)`)
	FuncPage     = regexp.MustCompile(`(?i)/(login|signin|signup|register|cart|checkout|account|auth|contact)(/|$)`)
	ReFAQ        = regexp.MustCompile(`(?im)(常见问题|常见疑问|问答|よくある質問|\bFAQ\b|^\s*[问Q][:：]|答[:：])`)
	ReDate       = regexp.MustCompile(`(?i)(20\d{2}[-/年]\s?\d{1,2}[-/月]\s?\d{1,2}|更新[于时间]*[:：]?\s*20\d{2}|最后更新|发布于|\bupdated\b|\bpublished\b)`)
	ReAuthor     = regexp.MustCompile(`(?i)(作者|撰文|编辑[:：]|著者|執筆|\bauthor\b|\bby\s+[A-Z][a-z]+)`)
	ReKwToken    = regexp.MustCompile(`[\x{4e00}-\x{9fff}A-Za-z]{2,}`)
)

var AuthoritySchema = map[string]bool{
	"Organization": true, "Corporation": true, "Product": true, "SoftwareApplication": true, "Service": true,
	"FAQPage": true, "Article": true, "TechArticle": true, "NewsArticle": true, "BlogPosting": true,
	"HowTo": true, "BreadcrumbList": true, "WebSite": true, "Review": true, "AggregateRating": true, "Offer": true,
}

var BlockOrder = []string{"定义", "数字事实", "对比", "操作步骤", "FAQ"}

type Stop struct {
	Threshold float64
	Ratio     float64
}

func CanonURLKey(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(p.Host), "www.")
	path := strings.TrimRight(p.Path, "/")
	if path == "" {
		path = "/"
	}
	return host + path
}

func CanonMismatch(canonical, actual string) bool {
	if !strings.HasPrefix(canonical, "http") {
		return false
	}
	return CanonURLKey(canonical) != CanonURLKey(actual)
}

func Band(value float64, stops []Stop) float64 {
	for _, st := range stops {
		if value >= st.Threshold {
			return st.Ratio
		}
	}
	return 0.0
}

func JSONLDHasKey(obj any, keys map[string]bool) bool {
	switch v := obj.(type) {
	case map[string]any:
		for k, val := range v {
			if keys[k] || JSONLDHasKey(val, keys) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if JSONLDHasKey(item, keys) {
				return true
			}
		}
	case []map[string]any:
		for _, item := range v {
			if JSONLDHasKey(item, keys) {
				return true
			}
		}
	}
	return false
}

func SplitSections(text string, h2s []string) []string {
	heads := make(map[string]bool)
	for _, h := range h2s {
		t := strings.TrimSpace(h)
		if t != "" {
			heads[t] = true
		}
	}
	if len(heads) == 0 {
		return []string{}
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var idx []int
	for i, ln := range lines {
		if heads[strings.TrimSpace(ln)] {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return []string{}
	}
	bounds := append(idx, len(lines))
	out := make([]string, 0, len(bounds)-1)
	for i := 0; i < len(bounds)-1; i++ {
		seg := strings.Join(lines[bounds[i]+1:bounds[i+1]], "\n")
		out = append(out, strings.TrimSpace(seg))
	}
	return out
}

func Quotable(seg string) bool {
	if geolib.WordCount(seg) < 60 {
		return false
	}
	return ReNumber.MatchString(seg) || ReDefinition.MatchString(seg) || ReHowto.MatchString(seg)
}

func ScorePage(page map[string]any, keywords []string) map[string]any {
	text := geolib.Str(page, "text")
	wc := geolib.IntVal(page, "word_count")
	h1 := geolib.SliceStr(page["h1"])
	h2 := geolib.SliceStr(page["h2"])
	paras := geolib.IntVal(page, "para_count")
	lis := geolib.IntVal(page, "li_count")
	typesList := geolib.SliceStr(page["jsonld_types"])
	types := make(map[string]bool, len(typesList))
	for _, t := range typesList {
		types[t] = true
	}

	issues := make([]string, 0)
	issueCodes := make([]string, 0)
	issue := func(code, msg string) {
		issueCodes = append(issueCodes, code)
		issues = append(issues, msg)
	}

	d := make(map[string]float64)

	// 1. 可抓取性 15
	s := 0.0
	status := geolib.IntVal(page, "status")
	if status == 200 {
		s += 7
	} else if status > 200 && status < 400 {
		s += 3
		issue("NON_200_STATUS", "P1 页面返回非 200（如 202/3xx），部分抓取器会直接放弃")
	} else {
		issue("PAGE_UNREACHABLE", "P0 页面不可访问，AI 抓取器同样拿不到")
	}
	metaNoindex := strings.Contains(strings.ToLower(geolib.Str(page, "meta_robots")), "noindex")
	headerNoindex := strings.Contains(strings.ToLower(geolib.Str(page, "x_robots_tag")), "noindex")
	if !(metaNoindex || headerNoindex) {
		s += 3
	} else if headerNoindex {
		issue("XROBOTS_NOINDEX", "P0 X-Robots-Tag 响应头含 noindex（页面源码里看不到，通常是 CDN/中间件配置），等于主动退出候选池")
	} else {
		issue("NOINDEX", "P0 meta robots 含 noindex，等于主动退出候选池")
	}
	canon := geolib.Str(page, "canonical")
	if canon != "" {
		s += 2
		actual := geolib.Str(page, "final_url")
		if actual == "" {
			actual = geolib.Str(page, "url")
		}
		if CanonMismatch(canon, actual) {
			issue("CANONICAL_MISMATCH", "P1 canonical 指向别的 URL，抓取器会把权重记到别处；确认这是刻意的合并而不是配置错误")
		}
	} else {
		issue("NO_CANONICAL", "P2 缺 canonical，重复内容会稀释信号")
	}
	if wc >= 120 {
		s += 3
	} else {
		pu, _ := url.Parse(geolib.Str(page, "url"))
		path := ""
		if pu != nil {
			path = pu.Path
		}
		if FuncPage.MatchString(path) {
			issue("LOW_CONTENT_PAGE", "P2 低内容功能页（登录/注册/购物车等），内容少属正常，可考虑补充说明性文案")
		} else {
			issue("SPA_SHELL", "P0 静态 HTML 里几乎没有正文（疑似纯前端渲染），AI 抓取器读不到内容")
		}
	}
	d["可抓取性"] = s

	// 2. 内容长度 15
	r := Band(float64(wc), []Stop{{1500, 1.0}, {1000, 0.85}, {600, 0.6}, {300, 0.35}, {120, 0.15}})
	d["内容长度"] = 15 * r
	if wc < 1000 {
		issue("SHORT_CONTENT", "P1 正文不足 1000 词门槛（高影响力页面平均 1,943 词，Bottom 四分位仅 170 词）")
	}

	// 3. 结构规范 20
	s = 0.0
	if len(h1) == 1 {
		s += 4
	} else {
		issue("BAD_H1", "P1 H1 不是唯一一个（0 个或多个），主题信号混乱")
	}
	s += 6 * Band(float64(len(h2)), []Stop{{8, 1.0}, {6, 0.85}, {4, 0.6}, {2, 0.3}})
	if len(h2) < 6 {
		issue("FEW_H2", "P1 H2 小节不足 6 个，高影响力页面平均 10.59 个标题；建议拆到 6-10 节")
	}
	s += 5 * Band(float64(paras), []Stop{{40, 1.0}, {25, 0.8}, {15, 0.55}, {8, 0.3}})
	denom := paras + lis
	if denom < 1 {
		denom = 1
	}
	density := float64(lis) / float64(denom)
	s += 5 * Band(density, []Stop{{0.35, 1.0}, {0.2, 0.75}, {0.1, 0.45}, {0.03, 0.2}})
	if density < 0.1 {
		issue("LOW_LIST_DENSITY", "P1 列表密度过低，Top 四分位页面为 0.428；把要点改成 ul/ol 更易被抽取")
	}
	d["结构规范"] = s

	// 4. 可抽取块 25
	has := map[string]bool{
		"定义":   ReDefinition.MatchString(text),
		"数字事实": len(ReNumber.FindAllString(text, -1)) >= 3,
		"对比":   ReCompare.MatchString(text) || geolib.IntVal(page, "table_count") >= 1,
		"操作步骤": ReHowto.MatchString(text) || (ReHowtoSoft.MatchString(text) && lis >= 3),
		"FAQ":  ReFAQ.MatchString(text) || types["FAQPage"],
	}
	blockCodes := map[string]string{
		"定义": "NO_DEFINITION", "数字事实": "NO_NUMBERS", "对比": "NO_COMPARISON",
		"操作步骤": "NO_HOWTO", "FAQ": "NO_FAQ",
	}
	weights := map[string]float64{"定义": 6, "数字事实": 6, "对比": 5, "操作步骤": 5, "FAQ": 3}
	blockScore := 0.0
	for _, k := range BlockOrder {
		if has[k] {
			blockScore += weights[k]
		} else {
			issue(blockCodes[k], fmt.Sprintf("P1 缺「%s」块，补上可显著提升被吸收概率", k))
		}
	}
	d["可抽取块"] = blockScore

	// 4b. 段落级可引
	segs := SplitSections(text, h2)
	qn := 0
	for _, sg := range segs {
		if Quotable(sg) {
			qn++
		}
	}
	if len(segs) >= 3 && wc >= 300 && qn == 0 {
		issue("NO_QUOTABLE_PASSAGE",
			"P1 整页没有一个可独立引用的段落——每段要么太短、要么没有数字/定义/步骤等硬信息；"+
				"检索是按段落选材的，先把 2–3 个核心段落改成自包含的证据段")
	}

	// 5. 权威信号 15
	s = 0.0
	if ReDate.MatchString(text) || JSONLDHasKey(page["jsonld_raw"], map[string]bool{"dateModified": true, "datePublished": true}) {
		s += 4
	} else {
		issue("NO_DATE", "P1 正文没有可见的发布/更新日期，时效性无法判断")
	}
	if ReAuthor.MatchString(text) {
		s += 2
	}
	ext := geolib.IntVal(page, "external_links")
	s += 4 * Band(float64(ext), []Stop{{6, 1.0}, {3, 0.7}, {1, 0.4}})
	if ext < 3 {
		issue("FEW_EXTERNAL_LINKS", "P2 几乎不引用外部来源，证据链偏弱")
	}
	hitSchema := 0
	for t := range types {
		if AuthoritySchema[t] {
			hitSchema++
		}
	}
	s += 5 * Band(float64(hitSchema), []Stop{{3, 1.0}, {2, 0.75}, {1, 0.45}})
	if hitSchema == 0 {
		issue("NO_JSONLD", "P0 没有任何结构化数据（JSON-LD），机器读不懂这页在讲什么实体")
	}
	if types["FAQPage"] && !ReFAQ.MatchString(text) {
		issue("SCHEMA_CONTENT_MISMATCH", "P1 JSON-LD 声明了 FAQPage 但页面正文没有可见的问答内容，schema 必须与可见内容一致")
	}
	if (types["Article"] || types["TechArticle"] || types["NewsArticle"] || types["BlogPosting"]) &&
		!JSONLDHasKey(page["jsonld_raw"], map[string]bool{"author": true}) {
		issue("NO_AUTHOR_ENTITY", "P2 文章型 JSON-LD 没有 author 字段，作者与出版方连不起来，权威信号打折")
	}
	d["权威信号"] = s

	// 6. 对题性 10
	surfaceParts := make([]string, 0, 1+len(h1)+len(h2))
	surfaceParts = append(surfaceParts, geolib.Str(page, "title"))
	surfaceParts = append(surfaceParts, h1...)
	surfaceParts = append(surfaceParts, h2...)
	surface := strings.ToLower(strings.Join(surfaceParts, " "))
	hits := 0
	for _, k := range keywords {
		if k != "" && strings.Contains(surface, strings.ToLower(k)) {
			hits++
		}
	}
	cover := 0.0
	if len(keywords) > 0 {
		cover = float64(hits) / float64(len(keywords))
	}
	d["对题性"] = 10 * Band(cover, []Stop{{0.4, 1.0}, {0.25, 0.8}, {0.12, 0.55}, {0.04, 0.3}})
	if cover < 0.12 {
		issue("LOW_RELEVANCE", "P1 标题体系几乎不含目标问题关键词，对题性是影响力最强的预测因子（r=0.432）")
	}

	dimOrder := []string{"可抓取性", "内容长度", "结构规范", "可抽取块", "权威信号", "对题性"}
	sumD := 0.0
	dimsRounded := make(map[string]float64, len(d))
	for _, k := range dimOrder {
		v := d[k]
		sumD += v
		dimsRounded[k] = geolib.Round(v, 1)
	}
	total := geolib.Round(sumD, 1)
	grade := "D"
	if total >= 80 {
		grade = "A"
	} else if total >= 65 {
		grade = "B"
	} else if total >= 45 {
		grade = "C"
	}

	titleRunes := []rune(geolib.Str(page, "title"))
	if len(titleRunes) > 120 {
		titleRunes = titleRunes[:120]
	}
	sortedTypes := make([]string, 0, len(types))
	for t := range types {
		sortedTypes = append(sortedTypes, t)
	}
	sort.Strings(sortedTypes)

	return map[string]any{
		"url":               page["url"],
		"title":             string(titleRunes),
		"word_count":        wc,
		"score":             total,
		"grade":             grade,
		"dimensions":        dimsRounded,
		"sections_total":    len(segs),
		"sections_quotable": qn,
		"blocks":            has,
		"jsonld_types":      sortedTypes,
		"issues":            issues,
		"issue_codes":       issueCodes,
	}
}

func KeywordsFromConfig(cfg map[string]any) []string {
	b := geolib.MapVal(cfg, "brand")
	brandTerms := make(map[string]bool)
	if b != nil {
		if n := geolib.Str(b, "name"); n != "" {
			brandTerms[strings.ToLower(n)] = true
		}
		for _, a := range geolib.SliceStr(b["aliases"]) {
			if a != "" {
				brandTerms[strings.ToLower(a)] = true
			}
		}
		for _, p := range geolib.SliceStr(b["products"]) {
			if p != "" {
				brandTerms[strings.ToLower(p)] = true
			}
		}
	}
	kwsSet := make(map[string]bool)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, item := range qs {
			qm, _ := item.(map[string]any)
			txt := geolib.Str(qm, "text")
			for _, tok := range ReKwToken.FindAllString(txt, -1) {
				if len([]rune(tok)) >= 2 {
					kwsSet[tok] = true
				}
			}
		}
	}
	stop := map[string]bool{
		"什么": true, "怎么": true, "哪个": true, "如何": true, "可以": true,
		"适合": true, "推荐": true, "有没有": true,
		"the": true, "and": true, "for": true, "how": true, "what": true, "which": true,
	}
	out := make([]string, 0, len(kwsSet))
	for k := range kwsSet {
		kl := strings.ToLower(k)
		if !stop[kl] && !brandTerms[kl] && len([]rune(k)) >= 2 {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func stripAllSpace(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func Run(slug string) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	pages, _ := st.Crawl().ListPages(ctx, slug)
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	if len(pages) == 0 && !geolib.HasSite(cfg) {
		geolib.Info("无自有网站项目：跳过站点体检（技术层不适用；内容与阵地诊断照常）")
		out := map[string]any{
			"slug":               slug,
			"audited_at":         geolib.NowISO(),
			"market":             market,
			"no_site":            true,
			"site":               map[string]any{},
			"site_issues":        []string{},
			"layers":             []any{},
			"page_count":         0,
			"avg_score":          nil,
			"grade_distribution": map[string]int{},
			"block_gap":          []any{},
			"pages":              []any{},
			"keywords_used":      []string{},
			"language_coverage":  map[string]any{},
		}
		_ = st.States().SetState(ctx, slug, store.StateAudit, out)
		return out
	}
	if len(pages) == 0 {
		geolib.Die("没有抓取结果，先运行：geolook crawl --slug " + slug)
	}
	siteRaw, _, _ := st.States().GetState(ctx, slug, store.StateSite)
	site, _ := siteRaw.(map[string]any)
	if site == nil {
		site = map[string]any{}
	}
	kws := KeywordsFromConfig(cfg)

	results := make([]map[string]any, 0, len(pages))
	okSum := 0.0
	okCount := 0
	for _, p := range pages {
		r := ScorePage(p, kws)
		results = append(results, r)
		if geolib.IntVal(p, "status") == 200 {
			okSum += geolib.FloatVal(r, "score")
			okCount++
		}
	}
	denomOK := okCount
	if denomOK < 1 {
		denomOK = 1
	}
	avg := geolib.Round(okSum/float64(denomOK), 1)

	langDist := make(map[string]int)
	hreflangPages := 0
	for _, p := range pages {
		if geolib.IntVal(p, "word_count") >= 120 {
			txt := geolib.Str(p, "text")
			var lang string
			if txt != "" {
				lang = geolib.PageLanguage(txt, geolib.Str(p, "lang"))
			} else {
				lang = geolib.Str(p, "language")
				if lang == "" {
					lang = "unknown"
				}
			}
			langDist[lang]++
			if geolib.IntVal(p, "hreflang_count") > 0 {
				hreflangPages++
			}
		}
	}
	enPages := langDist["en"]
	zhPages := langDist["zh"]
	jaPages := langDist["ja"]
	contentPages := 0
	for _, v := range langDist {
		contentPages += v
	}
	nonZeroLangs := 0
	for _, v := range []int{zhPages, enPages, jaPages} {
		if v > 0 {
			nonZeroLangs++
		}
	}
	multilingual := nonZeroLangs >= 2

	siteIssues := make([]string, 0)
	langFail := false
	langWarn := false
	if (market == "global" || market == "both") && enPages == 0 {
		langFail = true
		siteIssues = append(siteIssues,
			"P0 抓到的页面里没有一页是英文原生内容，海外 AI 引用的可识别语言中英文占 82.90%–95.07%，"+
				"翻译腔或中文页几乎进不了候选池")
	}
	if (market == "cn" || market == "both") && zhPages == 0 {
		langFail = true
		siteIssues = append(siteIssues, "P0 抓到的页面里没有中文内容，国内平台无从引用")
	}
	if market == "both" && enPages > 0 && zhPages > 0 {
		maxZE := enPages
		if zhPages > maxZE {
			maxZE = zhPages
		}
		diff := enPages - zhPages
		if diff < 0 {
			diff = -diff
		}
		if float64(diff) > float64(maxZE)*0.7 {
			thin := "中文"
			if enPages < zhPages {
				thin = "英文"
			}
			langWarn = true
			siteIssues = append(siteIssues, fmt.Sprintf("P1 中英内容严重不对等（中文 %d 页 / 英文 %d 页），%s侧是明显短板", zhPages, enPages, thin))
		}
	}
	aiBlocked := geolib.SliceStr(site["ai_bots_blocked"])
	if len(aiBlocked) > 0 {
		siteIssues = append(siteIssues, "P0 robots.txt 封禁了 "+strings.Join(aiBlocked, "、")+"，这些引擎永远抓不到你")
	}
	uaBlocked := geolib.SliceStr(site["ai_ua_blocked"])
	if len(uaBlocked) > 0 {
		siteIssues = append(siteIssues,
			"P0 WAF/CDN 差异封锁：普通浏览器能打开，但换 "+strings.Join(uaBlocked, "、")+
				" 的 UA 抓首页被拒（robots 明明放行）。在引擎侧等于不存在，且站长自己看不出来——"+
				"到 CDN/防火墙里给这些 UA 加白名单")
	}
	var aiPartial []map[string]any
	if rawPart, ok := site["ai_bots_partial"].([]any); ok {
		for _, it := range rawPart {
			if m, ok := it.(map[string]any); ok {
				aiPartial = append(aiPartial, m)
				paths := geolib.SliceStr(m["paths"])
				p0 := ""
				if len(paths) > 0 {
					p0 = paths[0]
				}
				siteIssues = append(siteIssues, fmt.Sprintf(
					"P1 robots.txt 对 %s 封了部分内容路径（%d/%d 抽样页命中 %s，如 %s），确认封的是低价值页而不是内容页",
					geolib.Str(m, "bot"), geolib.IntVal(m, "count"), geolib.IntVal(m, "sampled"),
					geolib.Str(m, "rule"), p0))
			}
		}
	}
	if !geolib.BoolVal(site, "has_sitemap") {
		siteIssues = append(siteIssues, "P0 没有 sitemap.xml，收录效率和覆盖面都会打折")
	} else if v, exists := site["robots_sitemap_declared"]; exists && v == false {
		siteIssues = append(siteIssues, "P2 robots.txt 没有声明 Sitemap: 行，AI 抓取器发现新页面会更慢")
	}
	if !geolib.BoolVal(site, "has_llms_txt") {
		siteIssues = append(siteIssues, "P2 没有 /llms.txt，可以低成本给 AI 一份官方事实索引")
	}

	var titleOrder []string
	byTitle := make(map[string][]string)
	var bodyOrder []string
	byBody := make(map[string][]string)
	for _, p := range pages {
		if geolib.IntVal(p, "status") != 200 || geolib.IntVal(p, "word_count") < 120 {
			continue
		}
		u := geolib.Str(p, "url")
		t := strings.TrimSpace(geolib.Str(p, "title"))
		if t != "" {
			if _, ok := byTitle[t]; !ok {
				titleOrder = append(titleOrder, t)
			}
			byTitle[t] = append(byTitle[t], u)
		}
		txtRunes := []rune(geolib.Str(p, "text"))
		if len(txtRunes) > 600 {
			txtRunes = txtRunes[:600]
		}
		cleaned := stripAllSpace(string(txtRunes))
		sum := md5.Sum([]byte(cleaned))
		bk := hex.EncodeToString(sum[:])
		if _, ok := byBody[bk]; !ok {
			bodyOrder = append(bodyOrder, bk)
		}
		byBody[bk] = append(byBody[bk], u)
	}

	type titleGroup struct {
		title string
		urls  []string
	}
	var dupTitles []titleGroup
	for _, t := range titleOrder {
		if len(byTitle[t]) > 1 {
			dupTitles = append(dupTitles, titleGroup{title: t, urls: byTitle[t]})
		}
	}
	var dupBodies [][]string
	for _, bk := range bodyOrder {
		if len(byBody[bk]) > 1 {
			dupBodies = append(dupBodies, byBody[bk])
		}
	}
	if len(dupTitles) > 0 {
		ex := dupTitles[0]
		tr := []rune(ex.title)
		if len(tr) > 40 {
			tr = tr[:40]
		}
		siteIssues = append(siteIssues, fmt.Sprintf(
			"P1 %d 组页面标题完全相同（如「%s」× %d 个 URL），同题多 URL 会让检索在错误候选里二选一——合并或用 canonical 指向唯一版本",
			len(dupTitles), string(tr), len(ex.urls)))
	}
	if len(dupBodies) > 0 {
		siteIssues = append(siteIssues, fmt.Sprintf(
			"P1 %d 组页面正文开头完全一致（近重复内容），例：%s 与 %s——保留一个规范版本，其余 301 或 canonical",
			len(dupBodies), dupBodies[0][0], dupBodies[0][1]))
	}
	if multilingual && contentPages > 0 && float64(hreflangPages)/float64(contentPages) < 0.3 {
		siteIssues = append(siteIssues, fmt.Sprintf(
			"P1 多语言站但只有 %d/%d 个内容页声明 hreflang，引擎会把各语言版本当重复内容或串错语言，跨市场检索时挂错页面",
			hreflangPages, contentPages))
	}
	noisyCount := geolib.IntVal(site, "sitemap_noisy_urls")
	if noisyCount > 0 {
		siteIssues = append(siteIssues, fmt.Sprintf(
			"P2 sitemap 里有 %d 条带参数/搜索/翻页 URL（如 %s），低价值页会稀释实体表征——从 sitemap 移出，并用 robots 通配符（如 `Disallow: /*?session=`、`Disallow: /search?`）挡掉",
			noisyCount, geolib.Str(site, "sitemap_noisy_example")))
	}
	lch := geolib.MapVal(site, "llms_txt_check")
	var lchBroken []map[string]any
	var lchRobotsBlocked []map[string]any
	if lch != nil {
		if br, ok := lch["broken"].([]any); ok {
			for _, it := range br {
				if m, ok := it.(map[string]any); ok {
					lchBroken = append(lchBroken, m)
				}
			}
		}
		if rb, ok := lch["robots_blocked"].([]any); ok {
			for _, it := range rb {
				if m, ok := it.(map[string]any); ok {
					lchRobotsBlocked = append(lchRobotsBlocked, m)
				}
			}
		}
	}
	if len(lchBroken) > 0 {
		siteIssues = append(siteIssues, fmt.Sprintf(
			"P1 llms.txt 里 %d/%d 条抽样链接打不开（如 %s → %d）。llms.txt 只有指向可抓取的有效页面才有意义",
			len(lchBroken), geolib.IntVal(lch, "checked"), geolib.Str(lchBroken[0], "url"), geolib.IntVal(lchBroken[0], "status")))
	}
	if len(lchRobotsBlocked) > 0 {
		siteIssues = append(siteIssues, fmt.Sprintf(
			"P1 llms.txt 指向的页面反而被 robots 封禁 AI 爬虫（%s），一边给索引一边拦抓取，互相矛盾",
			geolib.Str(lchRobotsBlocked[0], "url")))
	}

	gradeDist := map[string]int{"A": 0, "B": 0, "C": 0, "D": 0}
	for _, r := range results {
		gradeDist[geolib.Str(r, "grade")]++
	}

	gap := make(map[string]int, len(BlockOrder))
	for _, k := range BlockOrder {
		gap[k] = 0
	}
	for _, r := range results {
		blocks, _ := r["blocks"].(map[string]bool)
		for _, k := range BlockOrder {
			if !blocks[k] {
				gap[k]++
			}
		}
	}
	blockKeys := append([]string(nil), BlockOrder...)
	sort.SliceStable(blockKeys, func(i, j int) bool {
		return gap[blockKeys[i]] > gap[blockKeys[j]]
	})
	blockGapDicts := make([]map[string]any, 0, len(blockKeys))
	for _, k := range blockKeys {
		blockGapDicts = append(blockGapDicts, map[string]any{
			"block":         k,
			"missing_pages": gap[k],
			"total":         len(results),
		})
	}

	// 四层模型
	n := float64(len(results))
	if n == 0 {
		n = 1
	}
	pagesWith := func(code string) int {
		c := 0
		for _, r := range results {
			for _, ic := range geolib.SliceStr(r["issue_codes"]) {
				if ic == code {
					c++
					break
				}
			}
		}
		return c
	}
	type layerEntry struct {
		sev string
		txt string
	}
	makeLayer := func(key, name, question string, entries []layerEntry) map[string]any {
		status := "ok"
		issuesOut := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.sev == "fail" {
				status = "fail"
			} else if status != "fail" && e.sev != "" {
				status = "warn"
			}
			issuesOut = append(issuesOut, e.txt)
		}
		return map[string]any{
			"key":      key,
			"name":     name,
			"question": question,
			"status":   status,
			"issues":   issuesOut,
		}
	}

	spa, unreach := pagesWith("SPA_SHELL"), pagesWith("PAGE_UNREACHABLE")
	noidx := pagesWith("NOINDEX") + pagesWith("XROBOTS_NOINDEX")
	nojld := pagesWith("NO_JSONLD")

	var accessEntries []layerEntry
	if len(aiBlocked) > 0 {
		accessEntries = append(accessEntries, layerEntry{"fail", "robots.txt 整站封禁 " + strings.Join(aiBlocked, "、")})
	}
	if len(uaBlocked) > 0 {
		accessEntries = append(accessEntries, layerEntry{"fail", "WAF/CDN 对 " + strings.Join(uaBlocked, "、") + " 的 UA 拒绝访问（robots 明明放行）"})
	}
	if len(aiPartial) > 0 {
		accessEntries = append(accessEntries, layerEntry{"warn", fmt.Sprintf("robots 封了部分内容路径（%d 个爬虫受影响）", len(aiPartial))})
	}
	if spa > 0 {
		sev := "warn"
		if float64(spa) >= n*0.3 {
			sev = "fail"
		}
		accessEntries = append(accessEntries, layerEntry{sev, fmt.Sprintf("%d 页疑似前端渲染空壳，抓取器读不到正文", spa)})
	}
	if noidx > 0 {
		sev := "warn"
		if float64(noidx) >= n*0.3 {
			sev = "fail"
		}
		accessEntries = append(accessEntries, layerEntry{sev, fmt.Sprintf("%d 页带 noindex（meta 或 X-Robots-Tag）", noidx)})
	}
	if unreach > 0 {
		accessEntries = append(accessEntries, layerEntry{"warn", fmt.Sprintf("%d 页抓取失败", unreach)})
	}

	var orientEntries []layerEntry
	if !geolib.BoolVal(site, "has_sitemap") {
		orientEntries = append(orientEntries, layerEntry{"fail", "没有 sitemap.xml"})
	} else if v, exists := site["robots_sitemap_declared"]; exists && v == false {
		orientEntries = append(orientEntries, layerEntry{"warn", "robots.txt 未声明 Sitemap: 行"})
	}
	if !geolib.BoolVal(site, "has_llms_txt") {
		orientEntries = append(orientEntries, layerEntry{"warn", "没有 /llms.txt"})
	}
	if len(lchBroken) > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("llms.txt 有 %d 条失效链接", len(lchBroken))})
	}
	if len(lchRobotsBlocked) > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", "llms.txt 指向的页面被 robots 封禁"})
	}
	if c := pagesWith("NO_CANONICAL"); c > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("%d 页缺 canonical", c)})
	}
	if c := pagesWith("CANONICAL_MISMATCH"); c > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("%d 页 canonical 指向别处", c)})
	}
	if multilingual && contentPages > 0 && float64(hreflangPages)/float64(contentPages) < 0.3 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("多语言站 hreflang 覆盖仅 %d/%d 页", hreflangPages, contentPages)})
	}
	if noisyCount > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("sitemap 含 %d 条低价值 URL（索引污染）", noisyCount)})
	}
	if len(dupTitles) > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("%d 组标题重复的页面", len(dupTitles))})
	}
	if len(dupBodies) > 0 {
		orientEntries = append(orientEntries, layerEntry{"warn", fmt.Sprintf("%d 组近重复正文的页面", len(dupBodies))})
	}

	var understandEntries []layerEntry
	if nojld > 0 {
		sev := "warn"
		if float64(nojld) >= n*0.5 {
			sev = "fail"
		}
		understandEntries = append(understandEntries, layerEntry{sev, fmt.Sprintf("%d 页没有任何 JSON-LD", nojld)})
	}
	if c := pagesWith("SCHEMA_CONTENT_MISMATCH"); c > 0 {
		understandEntries = append(understandEntries, layerEntry{"warn", fmt.Sprintf("%d 页 schema 与可见内容不一致", c)})
	}
	if langFail {
		understandEntries = append(understandEntries, layerEntry{"fail", "目标市场缺原生语言内容"})
	} else if langWarn {
		understandEntries = append(understandEntries, layerEntry{"warn", "中英内容严重不对等"})
	}

	var quoteEntries []layerEntry
	if avg < 70 {
		sev := "warn"
		if avg < 45 {
			sev = "fail"
		}
		quoteEntries = append(quoteEntries, layerEntry{sev, fmt.Sprintf("页面均分 %g（70 以下属「需要改造」）", avg)})
	}
	if c := pagesWith("NO_QUOTABLE_PASSAGE"); c > 0 {
		quoteEntries = append(quoteEntries, layerEntry{"warn", fmt.Sprintf("%d 页整页没有可独立引用的段落", c)})
	}
	gapQuoteCount := 0
	for _, g := range blockGapDicts {
		mp := g["missing_pages"].(int)
		tot := g["total"].(int)
		if float64(mp) >= float64(tot)*0.5 {
			quoteEntries = append(quoteEntries, layerEntry{"warn", fmt.Sprintf("「%s」块缺失 %d/%d 页", g["block"], mp, tot)})
			gapQuoteCount++
			if gapQuoteCount >= 3 {
				break
			}
		}
	}

	layers := []map[string]any{
		makeLayer("access", "访问", "抓取器能拿到内容吗", accessEntries),
		makeLayer("orient", "定向", "抓取器找得到、认得清每个 URL 吗", orientEntries),
		makeLayer("understand", "理解", "机器读得懂这是什么实体吗", understandEntries),
		makeLayer("quote", "可引用", "有值得引用的具体内容吗", quoteEntries),
	}
	firstFail := ""
	for _, l := range layers {
		if firstFail != "" {
			l["blocked_by"] = firstFail
		}
		if l["status"] == "fail" && firstFail == "" {
			firstFail = l["name"].(string)
		}
	}

	sortedPages := append([]map[string]any(nil), results...)
	sort.SliceStable(sortedPages, func(i, j int) bool {
		return geolib.FloatVal(sortedPages[i], "score") < geolib.FloatVal(sortedPages[j], "score")
	})

	out := map[string]any{
		"slug":       slug,
		"audited_at": geolib.NowISO(),
		"market":     market,
		"site":       site,
		"language_coverage": map[string]any{
			"distribution":   langDist,
			"zh_pages":       zhPages,
			"en_pages":       enPages,
			"ja_pages":       jaPages,
			"content_pages":  contentPages,
			"hreflang_pages": hreflangPages,
			"multilingual":   multilingual,
		},
		"site_issues":        siteIssues,
		"layers":             layers,
		"keywords_used":      kws,
		"page_count":         len(results),
		"avg_score":          avg,
		"grade_distribution": gradeDist,
		"block_gap":          blockGapDicts,
		"pages":              sortedPages,
	}
	_ = st.States().SetState(ctx, slug, store.StateAudit, out)
	geolib.Info(fmt.Sprintf("体检完成：%d 页，均分 %g，分布 %v", len(results), avg, gradeDist))
	return out
}
