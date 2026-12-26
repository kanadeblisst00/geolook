package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var Groups = []string{"推荐", "比较", "替代", "价格", "风险", "品牌验证", "场景"}

var (
	reFencedJSON   = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")
	reBareJSON     = regexp.MustCompile(`(?s)(\{.*\})`)
	reTrailingComm = regexp.MustCompile(`,\s*([}\]])`)
	reFakeComp     = regexp.MustCompile(`(?i)(工具\s*[A-Z一二三四五六七八九十]|某某|XX|示例|competitor\s*[a-z]|foobar|acme)`)
)

func SiteDigest(slug string, limits ...int) string {
	limit := 14000
	if len(limits) > 0 && limits[0] > 0 {
		limit = limits[0]
	}
	pdir := geolib.ProjectDir(slug)
	ctx := context.Background()
	st := store.MustDefault()
	pages, _ := st.Crawl().ListPages(ctx, slug)
	if len(pages) == 0 {
		matPath := filepath.Join(pdir, "content", "materials.md")
		if raw, err := os.ReadFile(matPath); err == nil {
			text := strings.TrimSpace(string(raw))
			var bodyLines []string
			for _, ln := range strings.Split(text, "\n") {
				t := strings.TrimSpace(ln)
				lt := strings.TrimLeft(ln, " \t")
				if t != "" && !strings.HasPrefix(lt, "#") && !strings.HasPrefix(lt, ">") && !strings.HasPrefix(lt, "（") {
					bodyLines = append(bodyLines, ln)
				}
			}
			body := strings.Join(bodyLines, "\n")
			if utf8.RuneCountInString(body) >= 40 {
				r := []rune(text)
				if len(r) > limit {
					text = string(r[:limit])
				}
				return "\n## 商品/品牌介绍材料（无自有网站，以下是唯一依据）\n" + text + "\n"
			}
		}
		return ""
	}
	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		aud = map[string]any{}
	}
	scoreMap := make(map[string]float64)
	if rawPages, ok := aud["pages"].([]any); ok {
		for _, it := range rawPages {
			if p, ok := it.(map[string]any); ok {
				scoreMap[geolib.Str(p, "url")] = geolib.FloatVal(p, "score")
			}
		}
	}
	root := geolib.Str(pages[0], "url")
	ordered := append([]map[string]any(nil), pages...)
	sort.SliceStable(ordered, func(i, j int) bool {
		ui, uj := geolib.Str(ordered[i], "url"), geolib.Str(ordered[j], "url")
		ri, rj := ui != root, uj != root
		if ri != rj {
			return !ri
		}
		return scoreMap[ui] > scoreMap[uj]
	})

	var parts []string
	used := 0
	for _, p := range ordered {
		txt := geolib.Str(p, "text")
		if txt == "" {
			continue
		}
		title := geolib.Str(p, "title")
		u := geolib.Str(p, "url")
		if title == "" {
			title = u
		}
		tr := []rune(txt)
		if len(tr) > 2600 {
			tr = tr[:2600]
		}
		block := fmt.Sprintf("\n## 页面：%s\nURL: %s\n%s\n", title, u, string(tr))
		blen := utf8.RuneCountInString(block)
		if used+blen > limit {
			break
		}
		parts = append(parts, block)
		used += blen
	}
	return strings.Join(parts, "")
}

func AskJSON(prompt, provider string, timeouts ...int) map[string]any {
	timeout := 300
	if len(timeouts) > 0 && timeouts[0] > 0 {
		timeout = timeouts[0]
	}
	plat := sample.PickLLM(provider)
	if plat == "" {
		return nil
	}
	res := sample.Ask(plat, prompt, timeout)
	if !geolib.BoolVal(res, "ok") {
		errRunes := []rune(geolib.Str(res, "error"))
		if len(errRunes) > 120 {
			errRunes = errRunes[:120]
		}
		geolib.Info("  LLM 调用失败：" + string(errRunes))
		return nil
	}
	txt := geolib.Str(res, "answer")
	m := reFencedJSON.FindStringSubmatch(txt)
	if len(m) < 2 {
		m = reBareJSON.FindStringSubmatch(txt)
	}
	if len(m) < 2 {
		return nil
	}
	rawJSON := m[1]
	var out map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &out); err == nil {
		return out
	}
	s := strings.ReplaceAll(strings.ReplaceAll(rawJSON, "，", ","), "：", ":")
	s = reTrailingComm.ReplaceAllString(s, "$1")
	if err := json.Unmarshal([]byte(s), &out); err == nil {
		return out
	}
	return nil
}

const BrandPrompt = `你是 GEO（生成式引擎优化）分析师。下面是从一个产品官网抓取的正文内容。

请**只根据这些正文**抽取品牌事实，输出 JSON。这是硬性纪律：

- **绝对不要补充正文里没有的信息**。你可能"知道"这个品牌的其他情况，但那不算数
- 正文里找不到的字段，值写 "待确认"，不要猜、不要留空、不要用常识填充
- 数字必须原样引用正文，不要换算、不要取整、不要估计
- 如果品牌名可能被误解成其他行业（例如名字里有歧义词），在 disambiguation 里写明

输出 JSON，字段如下（不要输出任何解释文字）：

{
  "name": "品牌规范名",
  "aliases": ["别名或常见简写，从正文里出现过的写法中取"],
  "products": ["产品线或核心能力名称"],
  "industry": "所属行业/品类，用一个短语",
  "target_users": "目标用户，越具体越好",
  "business_goal": "推测的商业目标（注册转化/付费订阅/线索获取等）",
  "definition": "一句话定义。必须以品牌名开头，先说清目标客群和品类词，再说做什么。60-120字",
  "key_numbers": [{"fact":"这个数字说明什么","value":"数值原文","source":"来自哪个页面"}],
  "suitable": ["适合谁，2-4条"],
  "unsuitable": ["不适合谁，1-3条。正文没写就根据产品定位合理推断，并在末尾标(推断)"],
  "disambiguation": ["需要澄清的口径，1-3条。没有就给空数组"],
  "pricing": [{"name":"套餐名","price":"价格原文","currency":"币种","desc":"含什么"}],
  "uncertain": ["你没能从正文确认、但对 GEO 很重要的信息，例如成立时间、工商主体、可具名客户"]
}

官网正文：
`

func BrandFacts(slug, digest string) map[string]any {
	geolib.Info("  推导品牌事实…")
	return AskJSON(BrandPrompt+digest, "")
}

func QuestionBank(brand map[string]any, market string) []map[string]any {
	hints := map[string]string{
		"cn":     "只出国内（cn）问题，18-24 题",
		"global": "只出海外（global）问题，14-20 题",
		"both":   "国内 16-20 题 + 海外 12-16 题 + 通用 2 题",
	}
	geolib.Info("  设计问题库…")
	prompt := fmt.Sprintf(`你是 GEO 分析师。根据下面的品牌信息，设计一套「用户会拿去问 AI 的问题库」。

品牌：%s
品类：%s
目标用户：%s
一句话定义：%s

要求：

1. 分七组：推荐、比较、替代、价格、风险、品牌验证、场景。每组 2-4 题
2. **用目标市场用户的真实口语说法**，完整问句，不是关键词堆砌
3. 市场标记规则：
   - "cn"：中文问法。不要翻译腔，要像真人在国内 AI 里会打的字
   - "global"：**英文原生问法**，不是把中文题翻译过去。海外用户不会问"哪个更香"
   - "both"：只给品牌验证类（这类点名了品牌）
4. 绝大多数问题**不要出现品牌名**——考的是 AI 会不会主动想到你。只有品牌验证组可以点名
5. 市场范围：%s

输出 JSON（不要任何解释）：

{"questions":[{"id":"q001","group":"推荐","market":"cn","text":"问题原文"}]}

编号规则：国内题 q001 起，海外题 q101 起，通用题 q901 起。
`, geolib.Str(brand, "name"), geolib.Str(brand, "industry"), geolib.Str(brand, "target_users"), geolib.Str(brand, "definition"), hints[market])

	data := AskJSON(prompt, "")
	qs, _ := data["questions"].([]any)
	out := make([]map[string]any, 0)
	seen := make(map[string]bool)
	groupOK := make(map[string]bool, len(Groups))
	for _, g := range Groups {
		groupOK[g] = true
	}
	for _, qq := range qs {
		q, _ := qq.(map[string]any)
		if q == nil {
			continue
		}
		t := strings.TrimSpace(geolib.Str(q, "text"))
		mk := geolib.Str(q, "market")
		if mk != "cn" && mk != "global" && mk != "both" {
			mk = market
		}
		if t == "" || seen[t] || (market != "both" && mk != market && mk != "both") {
			continue
		}
		seen[t] = true
		qid := geolib.Str(q, "id")
		if qid == "" {
			qid = fmt.Sprintf("q%03d", len(out)+1)
		}
		grp := geolib.Str(q, "group")
		if !groupOK[grp] {
			grp = "推荐"
		}
		out = append(out, map[string]any{
			"id": qid, "group": grp, "market": mk, "text": t,
		})
	}
	return out
}

func Competitors(brand map[string]any, market string) []map[string]any {
	geolib.Info("  推导竞品候选…")
	prompt := fmt.Sprintf(`列出下面这个产品在市场上的**真实竞品**。

产品：%s
品类：%s
定位：%s

纪律：

- 只列**真实存在、可以搜到官网**的产品或公司名，**严禁发明名字**
- 严禁使用"工具A""某某Pro""XX方案"这类占位名
- 想不出足够多就少列几个，宁缺毋滥
- 国内竞品和海外竞品通常不是同一批，分开标
- 如果这个品类里用户其实是拿通用工具替代的（例如直接用 ChatGPT），把"通用大模型"也列进去

输出 JSON（不要解释）：

{"competitors":[{"name":"真实产品名","aliases":["别名"],"market":"cn"}]}
`, geolib.Str(brand, "name"), geolib.Str(brand, "industry"), geolib.Str(brand, "definition"))

	data := AskJSON(prompt, "")
	rows, _ := data["competitors"].([]any)
	out := make([]map[string]any, 0)
	bname := geolib.Str(brand, "name")
	for _, cc := range rows {
		c, _ := cc.(map[string]any)
		if c == nil {
			continue
		}
		n := strings.TrimSpace(geolib.Str(c, "name"))
		if n == "" || reFakeComp.MatchString(n) || n == bname {
			continue
		}
		mk := geolib.Str(c, "market")
		if mk != "cn" && mk != "global" && mk != "both" {
			mk = market
		}
		if market != "both" && mk != market && mk != "both" {
			continue
		}
		var aliases []string
		for _, a := range geolib.SliceStr(c["aliases"]) {
			if a != "" {
				aliases = append(aliases, a)
			}
		}
		if aliases == nil {
			aliases = []string{}
		}
		out = append(out, map[string]any{
			"name": n, "aliases": aliases, "market": mk, "confirmed": false,
		})
		if len(out) >= 14 {
			break
		}
	}
	return out
}

func RenderFacts(slug string, brand map[string]any) string {
	cfg := geolib.LoadConfig(slug)
	site := geolib.Str(geolib.MapVal(cfg, "brand"), "site")
	name := geolib.Str(brand, "name")
	aliases := strings.Join(geolib.SliceStr(brand["aliases"]), "、")
	if aliases == "" {
		aliases = "待确认"
	}
	ind := geolib.Str(brand, "industry")
	if ind == "" {
		ind = "待确认"
	}
	bNameCell := name
	if bNameCell == "" {
		bNameCell = "待确认"
	}

	L := []string{
		fmt.Sprintf("# %s · 品牌事实卡", name), "",
		fmt.Sprintf("> 由 `bootstrap` 从官网正文自动抽取（%s），**每条都需人工复核**。", geolib.Today()),
		"> 证据等级：`A 官方已证实` / `B 第三方可佐证` / `C 内部待授权` / `D 需补证` / `E 禁止使用`。",
		"> 标「待确认」的字段官网上找不到，**必须人工补齐或明确不对外说**。", "",
		"## 实体", "", "| 项 | 值 | 证据 |", "|---|---|---|",
		fmt.Sprintf("| 规范名 | %s | A 官网 |", bNameCell),
		fmt.Sprintf("| 别名 | %s | A 官网 |", aliases),
		fmt.Sprintf("| 官网 | %s | A |", site),
		fmt.Sprintf("| 行业 | %s | A 官网 |", ind),
	}
	for _, u := range geolib.SliceStr(brand["uncertain"]) {
		L = append(L, fmt.Sprintf("| %s | **待确认** | D 需补证 |", u))
	}
	def := geolib.Str(brand, "definition")
	if def == "" {
		def = "（待补：以品牌名开头，先说目标客群和品类词）"
	}
	L = append(L, "", "## 一句话定义", "",
		"> "+def, "",
		"**这句话必须在四处逐字一致**：官网首屏、关于页、JSON-LD `description`、`llms.txt`。",
		"口径不一致是 AI 描述品牌漂移的头号原因。", "")

	if dis := geolib.SliceStr(brand["disambiguation"]); len(dis) > 0 {
		L = append(L, "## 实体消歧", "", "以下口径需要在官网、百科和对外材料中保持一致：", "")
		for i, d := range dis {
			L = append(L, fmt.Sprintf("%d. %s", i+1, d))
		}
		L = append(L, "")
	}

	L = append(L, "## 关键数字", "", "| 事实 | 数值 | 来源 | 证据 |", "|---|---|---|---|")
	nums, _ := brand["key_numbers"].([]any)
	for _, nn := range nums {
		n, _ := nn.(map[string]any)
		src := geolib.Str(n, "source")
		if src == "" {
			src = "官网"
		}
		L = append(L, fmt.Sprintf("| %s | %s | %s | A |", geolib.Str(n, "fact"), geolib.Str(n, "value"), src))
	}
	if len(nums) == 0 {
		L = append(L, "| （官网未提取到可用数字，需人工补充） | 待确认 | — | D |")
	}
	L = append(L, "")

	if pr, ok := brand["pricing"].([]any); ok && len(pr) > 0 {
		L = append(L, "## 定价", "", "| 版本 | 价格 | 含什么 |", "|---|---|---|")
		for _, pp := range pr {
			p, _ := pp.(map[string]any)
			L = append(L, fmt.Sprintf("| %s | %s %s | %s |",
				geolib.Str(p, "name"), geolib.Str(p, "price"), geolib.Str(p, "currency"), geolib.Str(p, "desc")))
		}
		L = append(L, "")
	}

	suit := geolib.SliceStr(brand["suitable"])
	if len(suit) == 0 {
		suit = []string{"待确认"}
	}
	unsuit := geolib.SliceStr(brand["unsuitable"])
	if len(unsuit) == 0 {
		unsuit = []string{"待确认"}
	}
	L = append(L, "## 适用与不适用", "", "**适合**：", "")
	for _, x := range suit {
		L = append(L, "- "+x)
	}
	L = append(L, "", "**不适合**：", "")
	for _, x := range unsuit {
		L = append(L, "- "+x)
	}
	L = append(L, "", "> 写清楚「不适合谁」反而提高可信度和被引用率——只说好话的内容 AI 会当成营销文案。", "")

	if comps, ok := cfg["competitors"].([]any); ok && len(comps) > 0 {
		L = append(L, "## 竞品", "", "| 竞品 | 市场 | 状态 |", "|---|---|---|")
		for _, cc := range comps {
			c, _ := cc.(map[string]any)
			st := "**未经采样确认**"
			if v, exists := c["confirmed"]; !exists || v != false {
				st = "已采样确认"
			}
			L = append(L, fmt.Sprintf("| %s | %s | %s |", geolib.Str(c, "name"), geolib.Str(c, "market"), st))
		}
		L = append(L, "> 「未经采样确认」的竞品是 LLM 候选，尚未在真实 AI 答案里出现过，对外内容不要点名。", "")
	}

	L = append(L,
		"## 禁用表达", "",
		"- 不要说：任何官网上没有、也无法核实的客户名、数据、资质",
		"- 不要说：绝对化表述（国内第一、行业领先）",
		"- 不要说：把 AI 生成的结果描述成无需人工审核即可使用", "",
		"## 待人工处理", "",
		"1. 逐条核对上表，把「待确认」补齐或确认不对外说",
		"2. 补充工商主体、成立时间等实体信息（AI 回答「是家什么公司」时会用到）",
		"3. 争取至少 1 个可具名的客户案例——匿名案例在 GEO 里可引用性很低", "",
	)
	return strings.Join(L, "\n")
}

func Run(slug string, skipLLM bool) map[string]any {
	cfg := geolib.LoadConfig(slug)
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	digest := SiteDigest(slug)
	if digest == "" {
		geolib.Die("没有抓取结果，先运行 crawl")
	}
	srcLabel := "介绍材料"
	if geolib.HasSite(cfg) {
		srcLabel = "官网正文"
	}
	geolib.Info(fmt.Sprintf("自动引导：从 %d 字%s推导项目底座", utf8.RuneCountInString(digest), srcLabel))
	if skipLLM {
		geolib.Info("  --skip-llm：跳过 LLM 推导，只建空底座")
		return cfg
	}
	brand := BrandFacts(slug, digest)
	if brand == nil {
		geolib.Info("  LLM 不可用或返回无法解析，底座留空，需人工填写")
		return cfg
	}

	b := geolib.MapVal(cfg, "brand")
	if n := geolib.Str(brand, "name"); n != "" {
		b["name"] = n
	}
	for _, k := range []string{"aliases", "products"} {
		if arr := geolib.SliceStr(brand[k]); len(arr) > 0 {
			var clean []string
			for _, x := range arr {
				if x != "" && x != "待确认" {
					clean = append(clean, x)
				}
			}
			if len(clean) > 0 {
				b[k] = clean
			}
		}
	}
	for _, k := range []string{"industry", "target_users", "business_goal"} {
		if v := geolib.Str(brand, k); v != "" && v != "待确认" {
			b[k] = v
		}
	}
	if dis := geolib.SliceStr(brand["disambiguation"]); len(dis) > 0 {
		b["disambiguation"] = dis
	}
	if pr, ok := brand["pricing"].([]any); ok && len(pr) > 0 {
		var offers []map[string]any
		for _, pp := range pr {
			p, _ := pp.(map[string]any)
			cur := geolib.Str(p, "currency")
			if cur == "" {
				cur = "CNY"
			}
			offers = append(offers, map[string]any{
				"name":     geolib.Str(p, "name"),
				"price":    fmt.Sprintf("%v", p["price"]),
				"currency": cur,
				"desc":     geolib.Str(p, "desc"),
			})
		}
		b["offers"] = offers
	}

	if cs := Competitors(brand, market); len(cs) > 0 {
		cfg["competitors"] = cs
	}
	if qs := QuestionBank(brand, market); len(qs) > 0 {
		cfg["questions"] = qs
	}
	uncertain := geolib.SliceStr(brand["uncertain"])
	cfg["bootstrap"] = map[string]any{
		"at":           geolib.NowISO(),
		"source":       "官网正文 + LLM 抽取",
		"uncertain":    uncertain,
		"needs_review": true,
	}
	_ = geolib.SaveConfig(slug, cfg)

	fp := filepath.Join(geolib.ProjectDir(slug), "content", "facts.md")
	_ = os.MkdirAll(filepath.Dir(fp), 0o755)
	rendered := RenderFacts(slug, brand)
	if _, err := os.Stat(fp); err == nil {
		_ = os.WriteFile(filepath.Join(filepath.Dir(fp), fmt.Sprintf("facts.bootstrap-%s.md", geolib.Today())), []byte(rendered), 0o644)
		geolib.Info("  已有 facts.md，自动版另存为 facts.bootstrap-<日期>.md，请人工合并")
	} else {
		_ = os.WriteFile(fp, []byte(rendered), 0o644)
	}

	var qs []map[string]any
	switch arr := cfg["questions"].(type) {
	case []map[string]any:
		qs = arr
	case []any:
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				qs = append(qs, m)
			}
		}
	}
	cnN, glN, bothN := 0, 0, 0
	for _, q := range qs {
		switch geolib.Str(q, "market") {
		case "cn":
			cnN++
		case "global":
			glN++
		case "both":
			bothN++
		}
	}
	compLen := 0
	switch arr := cfg["competitors"].(type) {
	case []map[string]any:
		compLen = len(arr)
	case []any:
		compLen = len(arr)
	}
	geolib.Info(fmt.Sprintf("完成：竞品 %d 个、问题 %d 题（国内 %d / 海外 %d / 通用 %d）", compLen, len(qs), cnN, glN, bothN))
	if len(uncertain) > 0 {
		lim := uncertain
		if len(lim) > 5 {
			lim = lim[:5]
		}
		geolib.Info(fmt.Sprintf("  %s未提供、需人工补齐：%s", srcLabel, strings.Join(lim, "、")))
	}
	return cfg
}
