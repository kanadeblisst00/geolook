package expand

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
)

const UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126 Safari/537.36"

var Mods = map[string]map[string][]string{
	"cn": {
		"brand":      {"", " 怎么样", " 靠谱吗", " 替代", " 对比", " 价格"},
		"competitor": {"", " 怎么样", " 替代", " 对比", " 缺点"},
		"category":   {"", " 推荐", " 哪个好", " 对比", " 价格"},
	},
	"global": {
		"brand":      {"", " review", " alternative", " vs", " pricing"},
		"competitor": {"", " review", " alternative", " vs"},
		"category":   {"", " best", " comparison", " pricing"},
	},
}

type GroupCue struct {
	Group string
	Cues  []string
}

var GroupCues = []GroupCue{
	{"替代", []string{"替代", "平替", "alternative", "instead of", "替换"}},
	{"比较", []string{" vs", "对比", "比较", "区别", "哪个好", "comparison", "compare", "versus"}},
	{"价格", []string{"价格", "多少钱", "收费", "免费", "pricing", "price", "cost", "free"}},
	{"风险", []string{"靠谱", "骗", "投诉", "缺点", "坑", "scam", "safe", "problem", "缺陷"}},
	{"品牌验证", []string{"怎么样", "评测", "测评", "好用吗", "review", "worth it"}},
	{"推荐", []string{"推荐", "排行", "排名", "best", "top", "哪家"}},
}

var Templates = map[string]map[string]string{
	"cn": {
		"推荐":   "{t}，有值得推荐的吗？",
		"比较":   "{t}，到底该怎么选？",
		"替代":   "{t}，有哪些替代方案？",
		"价格":   "{t}大概是什么价位？值不值？",
		"风险":   "{t}，有什么要避的坑吗？",
		"品牌验证": "{t}？用过的说说实际体验。",
		"场景":   "{t}，实际用起来怎么样？",
	},
	"global": {
		"推荐":   "Any recommendations for {t}?",
		"比较":   "How should I choose between options for {t}?",
		"替代":   "What are good alternatives for {t}?",
		"价格":   "Is {t} worth the price?",
		"风险":   "Any pitfalls to watch out for with {t}?",
		"品牌验证": "Is {t} actually good in practice?",
		"场景":   "How does {t} work in real use?",
	},
}

var StopBigrams = map[string]bool{
	"工具": true, "软件": true, "智能": true, "平台": true, "系统": true, "服务": true, "在线": true, "免费": true,
	"是什": true, "什么": true, "怎么": true, "么样": true, "怎样": true, "如何": true, "哪个": true, "哪些": true, "没有": true,
	"有没": true, "可以": true, "一个": true, "这个": true, "为什": true, "推荐": true, "好用": true, "用吗": true,
}

var HTTPGetFunc func(rawURL string, timeoutSec int) (string, error)

func httpGet(rawURL string, timeoutSec int) (string, error) {
	if HTTPGetFunc != nil {
		return HTTPGetFunc(rawURL, timeoutSec)
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UA)
	c := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

var reBaiduS = regexp.MustCompile(`s:(\[.*?\])`)

func SuggestBaidu(q string, timeouts ...int) ([]string, error) {
	timeout := 6
	if len(timeouts) > 0 && timeouts[0] > 0 {
		timeout = timeouts[0]
	}
	u := "https://suggestion.baidu.com/su?wd=" + url.QueryEscape(q) + "&ie=utf-8&oe=utf-8"
	txt, err := httpGet(u, timeout)
	if err != nil {
		return nil, err
	}
	m := reBaiduS.FindStringSubmatch(txt)
	if len(m) < 2 {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(m[1]), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func SuggestGoogle(q string, hl string, timeouts ...int) ([]string, error) {
	if hl == "" {
		hl = "en"
	}
	timeout := 6
	if len(timeouts) > 0 && timeouts[0] > 0 {
		timeout = timeouts[0]
	}
	u := fmt.Sprintf("https://suggestqueries.google.com/complete/search?client=firefox&hl=%s&q=%s",
		url.QueryEscape(hl), url.QueryEscape(q))
	txt, err := httpGet(u, timeout)
	if err != nil {
		return nil, err
	}
	var data []any
	if err := json.Unmarshal([]byte(txt), &data); err != nil {
		return nil, err
	}
	if len(data) <= 1 {
		return []string{}, nil
	}
	arr, _ := data[1].([]any)
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func Roots(cfg map[string]any) []map[string]any {
	out := make([]map[string]any, 0)
	seen := make(map[string]bool)
	add := func(root, kind, market string) {
		r := strings.TrimSpace(root)
		if utf8.RuneCountInString(r) < 2 || seen[strings.ToLower(r)] {
			return
		}
		seen[strings.ToLower(r)] = true
		out = append(out, map[string]any{"root": r, "kind": kind, "market": market})
	}
	b := geolib.MapVal(cfg, "brand")
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}
	add(geolib.Str(b, "name"), "brand", market)
	if b != nil {
		aliases := geolib.SliceStr(b["aliases"])
		if len(aliases) > 2 {
			aliases = aliases[:2]
		}
		for _, al := range aliases {
			add(al, "brand", market)
		}
	}
	if comps, ok := cfg["competitors"].([]any); ok {
		for _, cc := range comps {
			c, _ := cc.(map[string]any)
			cm := geolib.Str(c, "market")
			if cm == "" {
				cm = market
			}
			add(geolib.Str(c, "name"), "competitor", cm)
		}
	}
	add(geolib.Str(b, "industry"), "category", market)
	if b != nil {
		pdts := geolib.SliceStr(b["products"])
		if len(pdts) > 4 {
			pdts = pdts[:4]
		}
		for _, p := range pdts {
			add(p, "category", market)
		}
	}
	if len(out) > 14 {
		out = out[:14]
	}
	return out
}

var (
	NavRx        = regexp.MustCompile(`(?i)下载|官网|官方网站|安装|登录|注册|入口|客户端|手机版|破解|激活|会员|app\b|download|install|login|sign ?in|sign ?up|app store`)
	reLatin4     = regexp.MustCompile(`[A-Za-z]{4,}`)
	reLatin3     = regexp.MustCompile(`[A-Za-z]{3,}`)
	reLatin4Low  = regexp.MustCompile(`^[a-z]{4,}$`)
	reCJKRun     = regexp.MustCompile(`[\x{4e00}-\x{9fff}]{2,}`)
	reCJKChar    = regexp.MustCompile(`[\x{4e00}-\x{9fff}]`)
	reQMarkEnd   = regexp.MustCompile(`[？?]$`)
	reQInterrog  = regexp.MustCompile(`(?i)是什么|怎么|如何|哪个|哪些|多少钱|吗$|^how |^what |^which |^is |^can `)
	reJSONBlock  = regexp.MustCompile(`(?s)\{.*\}`)
)

func Bigrams(s string) map[string]bool {
	out := make(map[string]bool)
	for _, w := range reCJKRun.FindAllString(s, -1) {
		r := []rune(w)
		for i := 0; i < len(r)-1; i++ {
			bg := string(r[i : i+2])
			if !StopBigrams[bg] {
				out[bg] = true
			}
		}
	}
	for _, w := range reLatin3.FindAllString(s, -1) {
		lw := strings.ToLower(w)
		if !StopBigrams[lw] {
			out[lw] = true
		}
	}
	return out
}

func Relevant(term, root string) bool {
	if NavRx.MatchString(term) {
		return false
	}
	tl := strings.ReplaceAll(strings.ToLower(term), " ", "")
	latin := reLatin4.FindAllString(strings.ToLower(root), -1)
	if len(latin) > 0 {
		for _, w := range latin {
			if strings.Contains(tl, w) {
				return true
			}
		}
		return false
	}
	rb := make(map[string]bool)
	for bg := range Bigrams(root) {
		if reCJKChar.MatchString(bg) {
			rb[bg] = true
		}
	}
	if len(rb) == 0 {
		return false
	}
	tb := Bigrams(term)
	inter := 0
	for bg := range rb {
		if tb[bg] {
			inter++
		}
	}
	return inter*2 >= len(rb)
}

func Classify(term, kind string) string {
	low := strings.ToLower(term)
	for _, gc := range GroupCues {
		for _, c := range gc.Cues {
			if strings.Contains(low, c) {
				if gc.Group == "品牌验证" && kind == "category" {
					return "推荐"
				}
				return gc.Group
			}
		}
	}
	return "场景"
}

func MatchQuestions(cfg map[string]any, terms []map[string]any) map[string]any {
	demand := make(map[string]any)
	qs, _ := cfg["questions"].([]any)
	for _, qq := range qs {
		q, _ := qq.(map[string]any)
		if q == nil {
			continue
		}
		qtxt := geolib.Str(q, "text")
		qb := Bigrams(qtxt)
		ql := strings.ToLower(qtxt)
		var hits []string
		rootSet := make(map[string]bool)
		hasNew := false
		for _, t := range terms {
			tb := Bigrams(geolib.Str(t, "term"))
			for bg := range Bigrams(geolib.Str(t, "root")) {
				tb[bg] = true
			}
			latinHit := false
			overlap := 0
			for w := range tb {
				if reLatin4Low.MatchString(w) && strings.Contains(ql, w) {
					latinHit = true
					break
				}
				if qb[w] {
					overlap++
				}
			}
			if latinHit || overlap >= 2 {
				hits = append(hits, geolib.Str(t, "term"))
				rootSet[geolib.Str(t, "root")] = true
				hasNew = hasNew || geolib.BoolVal(t, "new")
			}
		}
		if len(hits) > 0 {
			if len(hits) > 5 {
				hits = hits[:5]
			}
			roots := make([]string, 0, len(rootSet))
			for r := range rootSet {
				roots = append(roots, r)
			}
			sort.Strings(roots)
			if len(roots) > 4 {
				roots = roots[:4]
			}
			demand[geolib.Str(q, "id")] = map[string]any{
				"terms": hits,
				"n":     len(hits),
				"roots": roots,
				"new":   hasNew,
			}
		}
	}
	return demand
}

const ConvertPrompt = `下面每行是一个真实的搜索下拉词。把每行改写成一个真实用户会向 AI 助手提出的自然问句。

硬性要求：
- 中文词出中文问句，英文词出英文问句（英文要原生问法，不是翻译腔）
- 保留原词的核心意图与实体，不新增原词没有的信息
- 一行进一行出，行数一致，只输出 JSON：{"questions": ["...", "..."]}

搜索词：
`

func ConvertLLM(terms []map[string]any) bool {
	plat := sample.PickLLM("")
	if plat == "" || len(terms) == 0 {
		return false
	}
	okAny := false
	for i := 0; i < len(terms); i += 40 {
		end := i + 40
		if end > len(terms) {
			end = len(terms)
		}
		chunk := terms[i:end]
		lines := make([]string, len(chunk))
		for idx, t := range chunk {
			lines[idx] = geolib.Str(t, "term")
		}
		res := sample.Ask(plat, ConvertPrompt+strings.Join(lines, "\n"), 180)
		if !geolib.BoolVal(res, "ok") {
			continue
		}
		raw := reJSONBlock.FindString(geolib.Str(res, "answer"))
		if raw == "" {
			continue
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			continue
		}
		qs, _ := parsed["questions"].([]any)
		if len(qs) != len(chunk) {
			continue
		}
		for idx, item := range qs {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				chunk[idx]["question"] = strings.TrimSpace(s)
			}
		}
		okAny = true
	}
	return okAny
}

func Run(slug string, useLLM bool) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	prevRaw, _, _ := st.States().GetState(ctx, slug, store.StateExpand)
	prev, _ := prevRaw.(map[string]any)
	if prev == nil {
		prev = map[string]any{}
	}
	firstSeen := make(map[string]string)
	if prevTerms, ok := prev["terms"].([]any); ok {
		prevGen := geolib.Str(prev, "generated_at")
		for _, it := range prevTerms {
			if m, ok := it.(map[string]any); ok {
				fs := geolib.Str(m, "first_seen")
				if fs == "" {
					fs = prevGen
				}
				firstSeen[geolib.Str(m, "term")] = fs
			}
		}
	}

	roots := Roots(cfg)
	today := geolib.Today()
	projMarket := geolib.Str(cfg, "market")
	if projMarket == "" {
		projMarket = "cn"
	}
	seen := make(map[string]bool)
	terms := make([]map[string]any, 0)
	rootN := make(map[string]int, len(roots))
	nCalls := 0

	for _, r := range roots {
		rName := geolib.Str(r, "root")
		rKind := geolib.Str(r, "kind")
		rMkt := geolib.Str(r, "market")
		if rMkt == "" {
			rMkt = projMarket
		}
		mkts := []string{rMkt}
		if rMkt == "both" {
			mkts = []string{"cn", "global"}
		}
		for _, mk := range mkts {
			for _, mod := range Mods[mk][rKind] {
				q := rName + mod
				var sugs []string
				var err error
				for attempt := 0; attempt < 2; attempt++ {
					if mk == "cn" {
						sugs, err = SuggestBaidu(q)
					} else {
						sugs, err = SuggestGoogle(q, "en")
					}
					if err == nil {
						break
					}
					geolib.SleepFunc(500 * time.Millisecond)
				}
				if err != nil {
					geolib.Info(fmt.Sprintf("  拓词请求失败（%s）：%v", q, err))
					continue
				}
				nCalls++
				geolib.SleepFunc(150 * time.Millisecond)
				if len(sugs) > 10 {
					sugs = sugs[:10]
				}
				for _, s := range sugs {
					st := strings.TrimSpace(s)
					key := strings.ToLower(st)
					if key == "" || key == strings.ToLower(rName) || seen[key] {
						continue
					}
					if !Relevant(s, rName) {
						continue
					}
					if rootN[rName] >= 25 || len(terms) >= 200 {
						continue
					}
					rootN[rName]++
					seen[key] = true
					grp := Classify(s, rKind)
					var qtext string
					if reQMarkEnd.MatchString(st) {
						qtext = st
					} else if reQInterrog.MatchString(st) {
						if mk == "cn" {
							qtext = st + "？"
						} else {
							qtext = st + "?"
						}
					} else {
						qtext = strings.ReplaceAll(Templates[mk][grp], "{t}", st)
					}
					fs, existed := firstSeen[st]
					if !existed {
						fs = today
					}
					terms = append(terms, map[string]any{
						"term":       st,
						"root":       rName,
						"kind":       rKind,
						"market":     mk,
						"group":      grp,
						"question":   qtext,
						"first_seen": fs,
						"new":        !existed,
					})
				}
			}
		}
	}

	llmUsed := useLLM && ConvertLLM(terms)
	existing := make(map[string]bool)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, qq := range qs {
			if q, ok := qq.(map[string]any); ok {
				existing[strings.ToLower(strings.TrimSpace(geolib.Str(q, "text")))] = true
			}
		}
	}
	newCount := 0
	for _, t := range terms {
		t["in_bank"] = existing[strings.ToLower(strings.TrimSpace(geolib.Str(t, "question")))]
		if geolib.BoolVal(t, "new") {
			newCount++
		}
	}

	out := map[string]any{
		"generated_at": today,
		"calls":        nCalls,
		"llm":          llmUsed,
		"roots":        roots,
		"terms":        terms,
		"q_demand":     MatchQuestions(cfg, terms),
	}
	_ = st.States().SetState(ctx, slug, store.StateExpand, out)
	modeLabel := "模板"
	if llmUsed {
		modeLabel = "LLM"
	}
	geolib.Info(fmt.Sprintf("拓词完成：%d 个词根 → %d 条候选（新词 %d，问句转写：%s）", len(roots), len(terms), newCount, modeLabel))
	return out
}
