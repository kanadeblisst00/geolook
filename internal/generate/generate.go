package generate

import (
	"context"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var (
	reDefHeader     = regexp.MustCompile(`##\s*一句话定义[^\n]*\n`)
	reNumsHeader    = regexp.MustCompile(`##\s*关键数字[^\n]*\n`)
	reSuitHeader    = regexp.MustCompile(`\*\*适合\*\*[：:]?`)
	reUnsuitHeader  = regexp.MustCompile(`\*\*不适合[^\n]*?\*\*[：:]?`)
	reBold          = regexp.MustCompile(`\*\*(.+?)\*\*`)
	reCode          = regexp.MustCompile("`(.+?)`")
	reTableRow      = regexp.MustCompile(`(?m)^\|([^|\n]+)\|([^|\n]+)\|([^|\n]+)\|`)
	reYearCN        = regexp.MustCompile(`20\d{2}\s*年`)
	reUnverifiedNum = regexp.MustCompile(`[^\n|]*?(\d[\d,\.]*\s*(?:%|％|万|亿|倍|元|美元|港币|HK\$|\$|人|家|天|小时|分钟))[^\n|]*`)
)

func isCJKSepChar(r rune) bool {
	return (r >= 0x4e00 && r <= 0x9fff) || (r >= 0x3000 && r <= 0x303f) || (r >= 0xff00 && r <= 0xffef)
}

func collapseCJKSpaces(line string) string {
	runes := []rune(line)
	var out []rune
	for i := 0; i < len(runes); i++ {
		if runes[i] == ' ' && i > 0 && i+1 < len(runes) && isCJKSepChar(runes[i-1]) && isCJKSepChar(runes[i+1]) {
			continue
		}
		out = append(out, runes[i])
	}
	return string(out)
}

func sliceSectionUntil(s string, endMarkers ...string) string {
	end := len(s)
	for _, em := range endMarkers {
		if idx := strings.Index(s, em); idx >= 0 && idx < end {
			end = idx
		}
	}
	return s[:end]
}

func collapseAllSpaces(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		} else {
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return b.String()
}

func ParseFacts(slug string) map[string]any {
	p := filepath.Join(geolib.ProjectDir(slug), "content", "facts.md")
	data, err := os.ReadFile(p)
	if err != nil {
		return map[string]any{}
	}
	text := string(data)
	out := map[string]any{
		"definition": "",
		"numbers":    []map[string]string{},
		"suitable":   []string{},
		"unsuitable": []string{},
		"raw":        text,
	}

	if loc := reDefHeader.FindStringIndex(text); loc != nil {
		body := sliceSectionUntil(text[loc[1]:], "\n##")
		var quoted []string
		for _, l := range strings.Split(body, "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, ">") {
				quoted = append(quoted, strings.TrimSpace(t[1:]))
			}
		}
		line := ""
		if len(quoted) > 0 {
			line = strings.Join(quoted, " ")
		} else {
			for _, l := range strings.Split(body, "\n") {
				t := strings.TrimSpace(l)
				if t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "|") {
					line = t
					break
				}
			}
		}
		line = reBold.ReplaceAllString(line, "$1")
		line = reCode.ReplaceAllString(line, "$1")
		line = collapseAllSpaces(line)
		out["definition"] = collapseCJKSpaces(line)
	}

	if loc := reNumsHeader.FindStringIndex(text); loc != nil {
		body := sliceSectionUntil(text[loc[1]:], "\n##")
		var nums []map[string]string
		for _, m := range reTableRow.FindAllStringSubmatch(body, -1) {
			a, b, c := strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[3])
			if a != "" && a != "事实" && a != "---" && a != "项" && !onlyChars(a, "-: ") {
				nums = append(nums, map[string]string{"fact": a, "value": b, "source": c})
			}
		}
		if nums == nil {
			nums = []map[string]string{}
		}
		out["numbers"] = nums
	}

	if loc := reSuitHeader.FindStringIndex(text); loc != nil {
		body := sliceSectionUntil(text[loc[1]:], "**不适合", "##")
		var suit []string
		for _, l := range strings.Split(body, "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "-") {
				suit = append(suit, strings.TrimSpace(strings.TrimLeft(l, "- ")))
			}
		}
		if suit == nil {
			suit = []string{}
		}
		out["suitable"] = suit
	}

	if loc := reUnsuitHeader.FindStringIndex(text); loc != nil {
		body := sliceSectionUntil(text[loc[1]:], "\n##")
		var unsuit []string
		for _, l := range strings.Split(body, "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "-") {
				unsuit = append(unsuit, strings.TrimSpace(strings.TrimLeft(l, "- ")))
			}
		}
		if unsuit == nil {
			unsuit = []string{}
		}
		out["unsuitable"] = unsuit
	}

	return out
}

func onlyChars(s, set string) bool {
	for _, r := range s {
		if !strings.ContainsRune(set, r) {
			return false
		}
	}
	return true
}

func factsNums(f map[string]any) []map[string]string {
	if nums, ok := f["numbers"].([]map[string]string); ok {
		return nums
	}
	return nil
}

func GenLLMSTxt(slug, lang string) string {
	if lang == "" {
		lang = "zh"
	}
	cfg := geolib.LoadConfig(slug)
	f := ParseFacts(slug)
	b := geolib.MapVal(cfg, "brand")
	audRaw, _, _ := store.MustDefault().States().GetState(context.Background(), slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		aud = map[string]any{}
	}
	var pages []map[string]any
	if rawPages, ok := aud["pages"].([]any); ok {
		for _, it := range rawPages {
			if m, ok := it.(map[string]any); ok {
				pages = append(pages, m)
			}
		}
	}
	sort.SliceStable(pages, func(i, j int) bool {
		return geolib.FloatVal(pages[i], "score") > geolib.FloatVal(pages[j], "score")
	})
	if len(pages) > 12 {
		pages = pages[:12]
	}

	zh := lang == "zh"
	def := geolib.Str(f, "definition")
	if def == "" {
		def = "（待补：一句话定义，必须与官网首屏和 JSON-LD description 逐字一致）"
	}
	L := []string{"# " + geolib.Str(b, "name"), "", "> " + def, ""}
	if zh {
		L = append(L, "## 核心事实", "", "- 官网: "+geolib.Str(b, "site"))
	} else {
		L = append(L, "## Key facts", "", "- Website: "+geolib.Str(b, "site"))
	}
	if aliases := geolib.SliceStr(b["aliases"]); len(aliases) > 0 {
		lbl := "Also known as"
		if zh {
			lbl = "别名"
		}
		L = append(L, fmt.Sprintf("- %s: %s", lbl, strings.Join(aliases, "、")))
	}
	if ind := geolib.Str(b, "industry"); ind != "" {
		lbl := "Industry"
		if zh {
			lbl = "行业"
		}
		L = append(L, fmt.Sprintf("- %s: %s", lbl, ind))
	}
	if tu := geolib.Str(b, "target_users"); tu != "" {
		lbl := "For"
		if zh {
			lbl = "目标用户"
		}
		L = append(L, fmt.Sprintf("- %s: %s", lbl, tu))
	}
	nums := factsNums(f)
	if len(nums) > 8 {
		nums = nums[:8]
	}
	for _, n := range nums {
		line := fmt.Sprintf("- %s: %s", n["fact"], n["value"])
		if zh && n["source"] != "" {
			line += fmt.Sprintf("（%s）", n["source"])
		}
		L = append(L, line)
	}

	hdrPages := "## Important pages"
	if zh {
		hdrPages = "## 重要页面"
	}
	L = append(L, "", hdrPages, "")
	for _, p := range pages {
		t := geolib.Str(p, "title")
		if t == "" {
			t = geolib.Str(p, "url")
		}
		t = strings.SplitN(t, "|", 2)[0]
		t = strings.SplitN(t, "｜", 2)[0]
		t = strings.TrimSpace(t)
		r := []rune(t)
		if len(r) > 60 {
			t = string(r[:60])
		}
		L = append(L, fmt.Sprintf("- [%s](%s)", t, geolib.Str(p, "url")))
	}

	suit := geolib.SliceStr(f["suitable"])
	unsuit := geolib.SliceStr(f["unsuitable"])
	if len(suit) > 0 || len(unsuit) > 0 {
		hdrScope := "## Scope"
		if zh {
			hdrScope = "## 适用边界"
		}
		L = append(L, "", hdrScope, "")
		if len(suit) > 5 {
			suit = suit[:5]
		}
		for _, s := range suit {
			lbl := "Good fit"
			if zh {
				lbl = "适合"
			}
			L = append(L, fmt.Sprintf("- %s: %s", lbl, s))
		}
		if len(unsuit) > 5 {
			unsuit = unsuit[:5]
		}
		for _, s := range unsuit {
			lbl := "Not a fit"
			if zh {
				lbl = "不适合"
			}
			L = append(L, fmt.Sprintf("- %s: %s", lbl, s))
		}
	}

	hdrDis := "## Disambiguation"
	lblCanon := "Canonical name"
	lblPar := "Parent"
	if zh {
		hdrDis = "## 口径说明"
		lblCanon = "规范名"
		lblPar = "母品牌"
	}
	L = append(L, "", hdrDis, "", fmt.Sprintf("- %s: %s", lblCanon, geolib.Str(b, "name")))
	if par := geolib.Str(b, "parent"); par != "" {
		line := fmt.Sprintf("- %s: %s", lblPar, par)
		if pu := geolib.Str(b, "parent_url"); pu != "" {
			line += fmt.Sprintf("（%s）", pu)
		}
		L = append(L, line)
	}
	dis := geolib.SliceStr(b["disambiguation"])
	for _, line := range dis {
		L = append(L, "- "+line)
	}
	if len(dis) == 0 {
		if zh {
			L = append(L, "- 本产品与同名的其他行业产品无关，请勿混淆")
		} else {
			L = append(L, "Not related to similarly-named products in other industries.")
		}
	}
	L = append(L, "", fmt.Sprintf("<!-- generated by geo skill · %s -->", geolib.Today()))
	return strings.Join(L, "\n")
}

func GenJSONLD(slug string) map[string]map[string]any {
	cfg := geolib.LoadConfig(slug)
	f := ParseFacts(slug)
	b := geolib.MapVal(cfg, "brand")
	desc := geolib.Str(f, "definition")
	site := strings.TrimRight(geolib.Str(b, "site"), "/")
	name := geolib.Str(b, "name")

	sameAs := geolib.SliceStr(b["same_as"])
	if len(sameAs) == 0 {
		sameAs = []string{"<填：百科页>", "<填：公众号/社媒主页>", "<填：母品牌站>"}
	}
	org := map[string]any{
		"@context":      "https://schema.org",
		"@type":         "Organization",
		"name":          name,
		"url":           site,
		"description":   desc,
		"alternateName": geolib.SliceStr(b["aliases"]),
		"sameAs":        sameAs,
	}
	if par := geolib.Str(b, "parent"); par != "" {
		po := map[string]any{"@type": "Organization", "name": par}
		if pu := geolib.Str(b, "parent_url"); pu != "" {
			po["url"] = pu
		}
		org["parentOrganization"] = po
	}
	if fd := geolib.Str(b, "founding_date"); fd != "" {
		org["foundingDate"] = fd
	}
	if ka, exists := b["knows_about"]; exists && ka != nil {
		org["knowsAbout"] = ka
	}

	appCat := geolib.Str(b, "application_category")
	if appCat == "" {
		appCat = "BusinessApplication"
	}
	pubName := name
	if par := geolib.Str(b, "parent"); par != "" {
		pubName = par
	}
	app := map[string]any{
		"@context":            "https://schema.org",
		"@type":               "SoftwareApplication",
		"name":                name,
		"url":                 site,
		"description":         desc,
		"applicationCategory": appCat,
		"operatingSystem":     "Web",
		"publisher":           map[string]any{"@type": "Organization", "name": pubName},
	}
	if rawOffers, ok := b["offers"].([]any); ok && len(rawOffers) > 0 {
		var outOffers []map[string]any
		for _, oo := range rawOffers {
			o, _ := oo.(map[string]any)
			cur := geolib.Str(o, "currency")
			if cur == "" {
				cur = "CNY"
			}
			item := map[string]any{
				"@type":         "Offer",
				"name":          geolib.Str(o, "name"),
				"price":         fmt.Sprintf("%v", o["price"]),
				"priceCurrency": cur,
			}
			if d := geolib.Str(o, "desc"); d != "" {
				item["description"] = d
			}
			outOffers = append(outOffers, item)
		}
		app["offers"] = outOffers
	} else {
		app["offers"] = map[string]any{"@type": "Offer", "price": "<填>", "priceCurrency": "<填 CNY/HKD/USD>"}
	}
	if aud := geolib.Str(b, "audience"); aud != "" {
		app["audience"] = map[string]any{"@type": "Audience", "audienceType": aud}
	}

	var mainEnt []map[string]any
	if qs, ok := cfg["questions"].([]any); ok {
		for _, qq := range qs {
			q, _ := qq.(map[string]any)
			mk := geolib.Str(q, "market")
			if mk == "cn" || mk == "both" {
				mainEnt = append(mainEnt, map[string]any{
					"@type":          "Question",
					"name":           geolib.Str(q, "text"),
					"acceptedAnswer": map[string]any{"@type": "Answer", "text": "<填：第一句就是结论，再展开>"},
				})
				if len(mainEnt) >= 8 {
					break
				}
			}
		}
	}
	if mainEnt == nil {
		mainEnt = []map[string]any{}
	}
	faq := map[string]any{"@context": "https://schema.org", "@type": "FAQPage", "mainEntity": mainEnt}

	article := map[string]any{
		"@context":      "https://schema.org",
		"@type":         "Article",
		"headline":      "<填：含目标问题原词的标题>",
		"datePublished": "<YYYY-MM-DD>",
		"dateModified":  "<YYYY-MM-DD>",
		"author":        map[string]any{"@type": "Organization", "name": name},
		"publisher":     map[string]any{"@type": "Organization", "name": name},
		"about":         desc,
	}

	breadcrumb := map[string]any{
		"@context": "https://schema.org",
		"@type":    "BreadcrumbList",
		"itemListElement": []map[string]any{
			{"@type": "ListItem", "position": 1, "name": "首页", "item": site},
			{"@type": "ListItem", "position": 2, "name": "<栏目>", "item": site + "/<path>"},
		},
	}

	return map[string]map[string]any{
		"organization":         org,
		"software-application": app,
		"faq-page":             faq,
		"article":              article,
		"breadcrumb":           breadcrumb,
	}
}

func GenDefinitionBlock(slug, lang string) string {
	if lang == "" {
		lang = "zh"
	}
	f := ParseFacts(slug)
	cfg := geolib.LoadConfig(slug)
	b := geolib.MapVal(cfg, "brand")
	d := geolib.Str(f, "definition")
	if d == "" {
		d = "（待补定义句）"
	}
	nums := factsNums(f)
	if len(nums) > 4 {
		nums = nums[:4]
	}
	zh := lang == "zh"
	var items strings.Builder
	for _, n := range nums {
		items.WriteString(fmt.Sprintf("\n    <li><strong>%s</strong> — %s</li>", html.EscapeString(n["value"]), html.EscapeString(n["fact"])))
	}
	dis := geolib.SliceStr(b["disambiguation"])
	disHTML := ""
	if len(dis) > 0 {
		esc := make([]string, len(dis))
		for i, x := range dis {
			esc[i] = html.EscapeString(x)
		}
		disHTML = "\n  <p class=\"geo-disambiguation\"><small>" + strings.Join(esc, " ") + "</small></p>"
	}
	headingSuffix := ": what it is"
	if zh {
		headingSuffix = "是什么"
	}
	return fmt.Sprintf(`<!-- 定义块：放在首屏口号下方。口号负责转化，这一段负责被 AI 摘走。 -->
<section class="geo-definition">
  <h2>%s%s</h2>
  <p>%s</p>
  <ul>%s
  </ul>%s
</section>
<!-- 纪律：这段文字必须与 llms.txt、JSON-LD description、关于页逐字一致 -->`,
		html.EscapeString(geolib.Str(b, "name")), headingSuffix, html.EscapeString(d), items.String(), disHTML)
}

func GenFAQBlock(slug, lang string) string {
	if lang == "" {
		lang = "zh"
	}
	cfg := geolib.LoadConfig(slug)
	mk := "global"
	hdr := "FAQ"
	if lang == "zh" {
		mk = "cn"
		hdr = "常见问题"
	}
	var blocks []string
	if qs, ok := cfg["questions"].([]any); ok {
		for _, qq := range qs {
			q, _ := qq.(map[string]any)
			qmk := geolib.Str(q, "market")
			if qmk == mk || qmk == "both" {
				blocks = append(blocks, fmt.Sprintf(`  <details open>
    <summary><h3>%s</h3></summary>
    <p><!-- 第一句直接给结论，再展开。不要营销话术 --></p>
  </details>`, html.EscapeString(geolib.Str(q, "text"))))
				if len(blocks) >= 8 {
					break
				}
			}
		}
	}
	return fmt.Sprintf(`<!-- FAQ 块。关键：答案必须在静态 HTML 里可见。
     只放进 JSON-LD 而正文折叠靠 JS 渲染的话，读渲染文本的抓取器全部丢失。
     用 <details open> 或直接展开，别用纯 JS 手风琴。 -->
<section class="geo-faq">
  <h2>%s</h2>
%s
</section>`, hdr, strings.Join(blocks, "\n"))
}

var OutlineTmpl = map[string][]string{
	"定义型": {
		"什么是 {topic}（一句定义 + 展开）", "{topic} 包含哪几部分", "{topic} 的关键数字（表格，每行带来源）",
		"{topic} 和 {alt} 有什么区别（对比表）", "{topic} 适合谁、不适合谁",
		"怎么开始用 {topic}（编号步骤）", "常见问题", "参考来源",
	},
	"对比型": {
		"结论先行：谁适合选哪个", "对比维度与口径说明", "核心对比表（同口径 6–10 个维度）",
		"各自的局限（必须写自己的短板）", "按场景怎么选（决策树）", "价格与总拥有成本",
		"常见问题", "参考来源与核验日期",
	},
	"榜单型": {
		"评选方法与数据来源（利益披露）", "总览榜单表", "逐个点评（每个含定位/优势/局限/适合谁）",
		"怎么根据自己情况选", "常见问题", "参考来源",
	},
	"教程型": {
		"这篇能解决什么问题", "开始前需要准备什么", "分步操作（编号 + 截图位）",
		"常见报错与排查", "进阶技巧", "相关概念解释", "常见问题", "参考来源",
	},
}

var Group2Type = map[string]string{
	"推荐": "榜单型", "比较": "对比型", "替代": "对比型", "价格": "定义型",
	"风险": "定义型", "品牌验证": "定义型", "场景": "教程型",
}

func Titles(question, brand, market string) []string {
	q := strings.TrimSpace(strings.TrimRight(question, "？?"))
	yr := geolib.Today()[:4]
	if market == "global" {
		return []string{q, fmt.Sprintf("%s — a practical guide (%s)", q, yr),
			fmt.Sprintf("%s Compared: features, pricing and limits", q)}
	}
	return []string{q, fmt.Sprintf("%s（%s 版）", q, yr),
		fmt.Sprintf("%s｜含对比表、数字和操作步骤", q), fmt.Sprintf("%s——%s的答案与边界", q, brand)}
}

func GenOutlines(slug string) []map[string]any {
	cfg := geolib.LoadConfig(slug)
	f := ParseFacts(slug)
	b := geolib.MapVal(cfg, "brand")
	bname := geolib.Str(b, "name")
	defMkt := geolib.Str(cfg, "market")
	if defMkt == "" {
		defMkt = "cn"
	}
	var comps []string
	if rawComps, ok := cfg["competitors"].([]any); ok {
		for _, cc := range rawComps {
			c, _ := cc.(map[string]any)
			if v, exists := c["confirmed"]; !exists || v != false {
				if cn := geolib.Str(c, "name"); cn != "" {
					comps = append(comps, cn)
				}
			}
		}
	}
	nums := factsNums(f)
	if len(nums) > 5 {
		nums = nums[:5]
	}
	factsToUse := make([]string, 0, len(nums))
	for _, n := range nums {
		factsToUse = append(factsToUse, n["fact"]+"："+n["value"])
	}

	out := make([]map[string]any, 0)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, qq := range qs {
			q, _ := qq.(map[string]any)
			typ := Group2Type[geolib.Str(q, "group")]
			if typ == "" {
				typ = "定义型"
			}
			mk := geolib.Str(q, "market")
			if mk == "" {
				mk = defMkt
			}
			alt := "alternatives"
			if mk == "cn" {
				alt = "竞品"
			}
			if len(comps) > 0 {
				alt = comps[0]
			}
			secs := make([]string, len(OutlineTmpl[typ]))
			for i, tmpl := range OutlineTmpl[typ] {
				s := strings.ReplaceAll(tmpl, "{topic}", bname)
				s = strings.ReplaceAll(s, "{alt}", alt)
				secs[i] = s
			}
			minWords := 1000
			if typ == "对比型" || typ == "榜单型" {
				minWords = 1200
			}
			qtext := geolib.Str(q, "text")
			out = append(out, map[string]any{
				"question_id":      q["id"],
				"market":           mk,
				"type":             typ,
				"target_question":  qtext,
				"title_candidates": Titles(qtext, bname, mk),
				"sections":         secs,
				"requirements": map[string]any{
					"min_words":        minWords,
					"min_h2":           8,
					"list_density":     ">=0.35",
					"must_have_blocks": []string{"定义", "数字事实", "对比", "操作步骤", "FAQ"},
					"evidence":         "每个数字带来源和核验日期；无法核实的标『待确认』",
				},
				"facts_to_use": factsToUse,
			})
		}
	}
	return out
}

func Draft(slug string, outline map[string]any, provider string) string {
	plat := sample.PickLLM(provider)
	if plat == "" {
		return ""
	}
	cfg := geolib.LoadConfig(slug)
	b := geolib.MapVal(cfg, "brand")
	mk := geolib.Str(outline, "market")
	langLabel := "中文"
	if mk == "global" {
		langLabel = "英文"
	}
	factsList := geolib.SliceStr(outline["facts_to_use"])
	factsStr := "（无结构化事实，只写通用内容，不要编造品牌数据）"
	if len(factsList) > 0 {
		lines := make([]string, len(factsList))
		for i, x := range factsList {
			lines[i] = "- " + x
		}
		factsStr = strings.Join(lines, "\n")
	}
	secsList := geolib.SliceStr(outline["sections"])
	secLines := make([]string, len(secsList))
	for i, s := range secsList {
		secLines[i] = fmt.Sprintf("%d. %s", i+1, s)
	}
	req := geolib.MapVal(outline, "requirements")

	var comps []string
	if rawComps, ok := cfg["competitors"].([]any); ok {
		for _, cc := range rawComps {
			c, _ := cc.(map[string]any)
			cmk := geolib.Str(c, "market")
			confirmed := true
			if v, exists := c["confirmed"]; exists && v == false {
				confirmed = false
			}
			if confirmed && (mk == "both" || cmk == "" || cmk == mk || cmk == "both") {
				if cn := geolib.Str(c, "name"); cn != "" {
					comps = append(comps, cn)
				}
			}
		}
	}
	compRule := "**本项目还没有确认的竞品清单，因此绝对不要在文中点名任何竞品**，对比部分改成与「通用大模型」「人工手写」等品类做对比。"
	if len(comps) > 0 {
		cl := make([]string, len(comps))
		for i, c := range comps {
			cl[i] = "- " + c
		}
		compRule = "只能提到下面这些真实竞品，**严禁发明任何其它产品名**（不要写「工具A」「某某Pro」这类占位）：\n" + strings.Join(cl, "\n")
	}

	yr := geolib.Today()[:4]
	prompt := fmt.Sprintf(`你是 GEO（生成式引擎优化）内容工程师。按下面的骨架写一篇可直接发布的%s文章。

当前年份是 %s 年，涉及年份时一律用 %s，不要写更早的年份。

目标问题（读者会这样问 AI）：%s
文章类型：%s
品牌：%s（%s）

必须使用的已核实事实（不得改动数值，不得编造新数据）：
%s

竞品纪律：
%s

章节骨架：
%s

硬性要求：
- 正文不少于 %d 词，H2 小节 ≥ %d 个
- 必须包含：一句可直接摘走的定义、带单位的数字、一个对比表、一个编号步骤块、FAQ
- 列表密度高一些，要点用无序/有序列表而不是长段落
- 写清楚适用与**不适用**边界，不要只说好话
- **严禁编造**：客户名、价格、资质、市场数据、竞品参数。宁可不写，也不要写占位数据。
  确实需要但手上没有的信息，写成「（待补：xxx）」，不要用假数字凑表格
- 直接输出 Markdown 正文，不要解释、不要前后缀`,
		langLabel, yr, yr,
		geolib.Str(outline, "target_question"),
		geolib.Str(outline, "type"),
		geolib.Str(b, "name"), geolib.Str(b, "industry"),
		factsStr, compRule, strings.Join(secLines, "\n"),
		geolib.IntVal(req, "min_words"), geolib.IntVal(req, "min_h2"))

	res := sample.Ask(plat, prompt, 300)
	if geolib.BoolVal(res, "ok") {
		return geolib.Str(res, "answer")
	}
	return ""
}

type fakeHint struct {
	re   *regexp.Regexp
	desc string
}

var fakeHints = []fakeHint{
	{regexp.MustCompile(`工具\s*[A-Z一二三四五六七八九十]\b`), "出现「工具A/工具一」这类占位竞品名"},
	{regexp.MustCompile(`某某|XX公司|xxx公司|示例公司`), "出现占位公司名"},
	{regexp.MustCompile(`(?i)\b(acme|foobar|example corp|competitor [a-z])\b`), "出现占位英文品牌名"},
}

func sliceRunesAround(s string, byteStart, byteEnd, before, after int) string {
	lo := byteStart
	for i := 0; i < before && lo > 0; i++ {
		_, sz := utf8.DecodeLastRuneInString(s[:lo])
		lo -= sz
	}
	hi := byteEnd
	for i := 0; i < after && hi < len(s); i++ {
		_, sz := utf8.DecodeRuneInString(s[hi:])
		hi += sz
	}
	return s[lo:hi]
}

func LintDraft(slug, path string) []map[string]any {
	_ = geolib.LoadConfig(slug)
	f := ParseFacts(slug)
	raw, err := os.ReadFile(path)
	if err != nil {
		return []map[string]any{}
	}
	text := string(raw)
	var issues []map[string]any
	for _, h := range fakeHints {
		for _, loc := range h.re.FindAllStringIndex(text, -1) {
			issues = append(issues, map[string]any{
				"level":   "高",
				"type":    "疑似编造",
				"detail":  h.desc,
				"excerpt": strings.ReplaceAll(sliceRunesAround(text, loc[0], loc[1], 30, 30), "\n", " "),
			})
		}
	}

	knownVals := make([]string, 0)
	for _, n := range factsNums(f) {
		if n["value"] != "" {
			knownVals = append(knownVals, n["value"])
		}
	}
	for _, m := range reUnverifiedNum.FindAllStringSubmatch(text, -1) {
		seg, val := m[0], m[1]
		known := false
		for _, kv := range knownVals {
			if strings.Contains(kv, val) || strings.Contains(val, kv) {
				known = true
				break
			}
		}
		if known || strings.Contains(seg, "待确认") || strings.Contains(seg, "待补") {
			continue
		}
		sr := []rune(strings.TrimSpace(seg))
		if len(sr) > 90 {
			sr = sr[:90]
		}
		issues = append(issues, map[string]any{
			"level":   "中",
			"type":    "未核实数字",
			"detail":  fmt.Sprintf("`%s` 不在事实卡里且未标注待确认", val),
			"excerpt": string(sr),
		})
	}

	year := geolib.Today()[:4]
	for _, loc := range reYearCN.FindAllStringIndex(text, -1) {
		match := strings.TrimSpace(text[loc[0]:loc[1]])
		if match != year+"年" {
			issues = append(issues, map[string]any{
				"level":   "低",
				"type":    "年份存疑",
				"detail":  fmt.Sprintf("出现 %s，当前是 %s 年", match, year),
				"excerpt": strings.ReplaceAll(sliceRunesAround(text, loc[0], loc[1], 25, 25), "\n", " "),
			})
		}
	}

	seen := make(map[string]bool)
	out := make([]map[string]any, 0)
	for _, iss := range issues {
		k := geolib.Str(iss, "type") + "\x00" + geolib.Str(iss, "detail")
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, iss)
	}
	return out
}

func LintAll(slug string) map[string]any {
	d := filepath.Join(geolib.ProjectDir(slug), "assets", "drafts")
	files, _ := filepath.Glob(filepath.Join(d, "*.md"))
	sort.Strings(files)
	filesMap := make(map[string][]map[string]any)
	total, high := 0, 0
	for _, p := range files {
		iss := LintDraft(slug, p)
		filesMap[filepath.Base(p)] = iss
		total += len(iss)
		for _, it := range iss {
			if geolib.Str(it, "level") == "高" {
				high++
			}
		}
	}
	report := map[string]any{
		"slug":         slug,
		"checked_at":   geolib.NowISO(),
		"files":        filesMap,
		"total_issues": total,
		"high":         high,
	}
	if len(files) > 0 {
		_ = geolib.WriteJSON(filepath.Join(d, "_lint.json"), report)
	}
	_ = store.MustDefault().States().SetState(context.Background(), slug, store.StateLint, report)
	return report
}

var AIReferrers = map[string][]string{
	"cn": {"doubao.com", "kimi.moonshot.cn", "kimi.com", "chat.deepseek.com", "chatglm.cn",
		"yuanbao.tencent.com", "tongyi.aliyun.com", "tongyi.com", "yiyan.baidu.com",
		"metaso.cn", "n.cn", "quark.cn"},
	"global": {"chatgpt.com", "chat.openai.com", "perplexity.ai", "gemini.google.com",
		"copilot.microsoft.com", "claude.ai", "grok.com"},
}

func GenAttribution(slug string) map[string]string {
	cfg := geolib.LoadConfig(slug)
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	var doms []string
	switch market {
	case "cn":
		doms = AIReferrers["cn"]
	case "global":
		doms = AIReferrers["global"]
	default:
		doms = append(append([]string{}, AIReferrers["cn"]...), AIReferrers["global"]...)
	}
	escaped := make([]string, len(doms))
	for i, d := range doms {
		escaped[i] = strings.ReplaceAll(d, ".", `\.`)
	}
	rx := strings.Join(escaped, "|")
	ga4 := fmt.Sprintf("AI 来源渠道组（GA4 · 来源 匹配正则）\n\n%s\n\n"+
		"配置路径：管理 → 数据显示 → 渠道组 → 新建渠道「AI 引擎」，条件：来源 与正则匹配。\n"+
		"注意：测到的是下界（App 内打开常不带 referrer），报告口径写「可归因的 AI 会话 ≥ N」。\n", rx)
	logCmd := fmt.Sprintf("#!/bin/sh\n# AI 来源会话 / AI 爬虫抓取量（在服务器上对 access.log 运行）\n"+
		"echo 'AI 来源会话：'; grep -icE '%s' access.log\n"+
		"echo 'AI 爬虫抓取：'; grep -icE 'GPTBot|OAI-SearchBot|ClaudeBot|PerplexityBot|Bytespider' access.log\n"+
		"# 抓取变多通常先于引用变多，是前置信号；两条命令都可加日期过滤按周对比\n", rx)
	readme := "# AI 流量归因接入说明\n\n" +
		"1. `ga4-channel.txt`：GA4 建「AI 引擎」渠道组的匹配正则\n" +
		"2. `log-count.sh`：服务器日志统计 AI 来源会话与 AI 爬虫抓取量\n" +
		"3. 转化事件（注册/留资/下单）里保存来源快照：点击 ID > UTM > referrer > 直接/未知\n\n" +
		"纪律（详见 references/attribution.md）：referrer 清单是「常见」口径，" +
		"先在自己日志里核对；测到的 AI 流量是下界，不外推；" +
		"公开内容不堆 UTM（带参 URL 会稀释规范 URL 的引用份额）。\n"
	return map[string]string{"ga4-channel.txt": ga4, "log-count.sh": logCmd, "README.md": readme}
}

var Assets = []string{"llms", "jsonld", "snippets", "outlines", "attribution"}

func Run(slug string, which []string, withDraft bool, draftLimit int) map[string]any {
	if draftLimit <= 0 {
		draftLimit = 3
	}
	cfg := geolib.LoadConfig(slug)
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	adir := filepath.Join(geolib.ProjectDir(slug), "assets")
	if len(which) == 0 {
		which = append([]string(nil), Assets...)
	}
	if !geolib.HasSite(cfg) {
		var skipped, kept []string
		for _, w := range which {
			if w == "llms" || w == "jsonld" {
				skipped = append(skipped, w)
			} else {
				kept = append(kept, w)
			}
		}
		if len(skipped) > 0 {
			geolib.Info(fmt.Sprintf("无自有网站：跳过 %s（需部署到自有域名根目录/页面 head）", strings.Join(skipped, "/")))
		}
		which = kept
	}

	has := func(k string) bool {
		for _, w := range which {
			if w == k {
				return true
			}
		}
		return false
	}

	made := make([]string, 0)
	if has("llms") {
		_ = os.MkdirAll(adir, 0o755)
		if market == "cn" || market == "both" {
			_ = os.WriteFile(filepath.Join(adir, "llms.txt"), []byte(GenLLMSTxt(slug, "zh")), 0o644)
			made = append(made, "assets/llms.txt")
		}
		if market == "global" || market == "both" {
			_ = os.WriteFile(filepath.Join(adir, "llms.en.txt"), []byte(GenLLMSTxt(slug, "en")), 0o644)
			made = append(made, "assets/llms.en.txt")
		}
	}
	if has("jsonld") {
		d := filepath.Join(adir, "jsonld")
		_ = os.MkdirAll(d, 0o755)
		for name, obj := range GenJSONLD(slug) {
			b, _ := geolib.MarshalJSONIndent(obj)
			_ = os.WriteFile(filepath.Join(d, name+".json"), b, 0o644)
			made = append(made, "assets/jsonld/"+name+".json")
		}
	}
	if has("snippets") {
		d := filepath.Join(adir, "snippets")
		_ = os.MkdirAll(d, 0o755)
		langs := []string{"zh"}
		if market == "global" {
			langs = []string{"en"}
		} else if market == "both" {
			langs = []string{"zh", "en"}
		}
		for _, lang := range langs {
			_ = os.WriteFile(filepath.Join(d, fmt.Sprintf("definition.%s.html", lang)), []byte(GenDefinitionBlock(slug, lang)), 0o644)
			_ = os.WriteFile(filepath.Join(d, fmt.Sprintf("faq.%s.html", lang)), []byte(GenFAQBlock(slug, lang)), 0o644)
			made = append(made, fmt.Sprintf("assets/snippets/definition.%s.html", lang), fmt.Sprintf("assets/snippets/faq.%s.html", lang))
		}
	}
	if has("attribution") {
		d := filepath.Join(adir, "attribution")
		_ = os.MkdirAll(d, 0o755)
		for name, body := range GenAttribution(slug) {
			_ = os.WriteFile(filepath.Join(d, name), []byte(body), 0o644)
			made = append(made, "assets/attribution/"+name)
		}
	}

	var outlines []map[string]any
	if has("outlines") {
		d := filepath.Join(adir, "outlines")
		_ = os.MkdirAll(d, 0o755)
		outlines = GenOutlines(slug)
		for _, o := range outlines {
			req := geolib.MapVal(o, "requirements")
			body := []string{
				"# 内容大纲 · " + geolib.Str(o, "target_question"), "",
				fmt.Sprintf("- 目标问题 ID：`%v` ｜ 市场：%s ｜ 类型：%s", o["question_id"], geolib.Str(o, "market"), geolib.Str(o, "type")),
				"", "## 标题候选（对题性 r=0.432，标题必须含问题原词）", "",
			}
			for i, t := range geolib.SliceStr(o["title_candidates"]) {
				body = append(body, fmt.Sprintf("%d. %s", i+1, t))
			}
			body = append(body, "", "## 章节骨架", "")
			for i, s := range geolib.SliceStr(o["sections"]) {
				body = append(body, fmt.Sprintf("%d. %s", i+1, s))
			}
			body = append(body, "", "## 硬性要求", "",
				fmt.Sprintf("- 正文 ≥ %d 词，H2 ≥ %d 个", geolib.IntVal(req, "min_words"), geolib.IntVal(req, "min_h2")),
				fmt.Sprintf("- 必备抽取块：%s", strings.Join(geolib.SliceStr(req["must_have_blocks"]), "、")),
				fmt.Sprintf("- 列表密度 %s", geolib.Str(req, "list_density")),
				fmt.Sprintf("- 证据：%s", geolib.Str(req, "evidence")), "")
			if facts := geolib.SliceStr(o["facts_to_use"]); len(facts) > 0 {
				body = append(body, "## 可用的已核实事实", "")
				for _, x := range facts {
					body = append(body, "- "+x)
				}
				body = append(body, "")
			}
			_ = os.WriteFile(filepath.Join(d, fmt.Sprintf("%v.md", o["question_id"])), []byte(strings.Join(body, "\n")), 0o644)
		}
		made = append(made, fmt.Sprintf("assets/outlines/（%d 份）", len(outlines)))
		_ = geolib.WriteJSON(filepath.Join(adir, "outlines", "_index.json"), outlines)
	}

	if withDraft && len(outlines) > 0 {
		d := filepath.Join(adir, "drafts")
		_ = os.MkdirAll(d, 0o755)
		lim := outlines
		if len(lim) > draftLimit {
			lim = lim[:draftLimit]
		}
		for _, o := range lim {
			qr := []rune(geolib.Str(o, "target_question"))
			if len(qr) > 30 {
				qr = qr[:30]
			}
			geolib.Info(fmt.Sprintf("起草 %v · %s…", o["question_id"], string(qr)))
			text := Draft(slug, o, "")
			if text != "" {
				hdr := fmt.Sprintf("<!-- 初稿，需人工核实所有事实后再发布 · %s -->\n\n", geolib.Today())
				_ = os.WriteFile(filepath.Join(d, fmt.Sprintf("%v.md", o["question_id"])), []byte(hdr+text), 0o644)
				made = append(made, fmt.Sprintf("assets/drafts/%v.md", o["question_id"]))
			} else {
				geolib.Info("  没有可用的 LLM API Key，跳过起草")
				break
			}
		}
		rep := LintAll(slug)
		if ti := geolib.IntVal(rep, "total_issues"); ti > 0 {
			geolib.Info(fmt.Sprintf("初稿风险检查：%d 项（高风险 %d 项） → assets/drafts/_lint.json。**发布前必须人工核实**",
				ti, geolib.IntVal(rep, "high")))
		}
	}

	index := map[string]any{
		"slug":         slug,
		"generated_at": geolib.NowISO(),
		"market":       market,
		"assets":       made,
	}
	_ = geolib.WriteJSON(filepath.Join(adir, "index.json"), index)
	geolib.Info(fmt.Sprintf("生成 %d 项资产 → %s", len(made), adir))
	return index
}
