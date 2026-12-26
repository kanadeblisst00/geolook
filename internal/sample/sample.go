package sample

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

type Provider struct {
	Code     string
	Name     string
	Market   string
	Protocol string
	Base     string
	Model    string
	ModelEnv string
	KeyEnv   string
	Search   bool
	Note     string
	Extra    map[string]any
}

var ProviderOrder = []string{
	"glm", "doubao", "deepseek", "kimi", "minimax",
	"gemini", "openai", "claude", "grok", "perplexity",
}

var Providers = map[string]Provider{
	"glm": {
		Code: "glm", Name: "智谱GLM", Market: "cn",
		Base: "https://open.bigmodel.cn/api/paas/v4",
		Model: "glm-4-flash", ModelEnv: "GLM_MODEL", KeyEnv: "ZHIPUAI_API_KEY",
		Search: false, Note: "OpenAI 兼容端点，不联网；智谱清言网页版联网行为需人工采",
	},
	"doubao": {
		Code: "doubao", Name: "豆包(方舟API)", Market: "cn", Protocol: "ark",
		Base: "https://ark.cn-beijing.volces.com/api/v3",
		Model: "doubao-seed-1-6-250615", ModelEnv: "ARK_MODEL", KeyEnv: "ARK_API_KEY",
		Search: true, Note: "开通内容插件后走 responses+web_search 并返回引用；否则退回参数化知识采样",
	},
	"deepseek": {
		Code: "deepseek", Name: "DeepSeek", Market: "cn",
		Base: "https://api.deepseek.com/v1",
		Model: "deepseek-v4-flash", ModelEnv: "DEEPSEEK_MODEL", KeyEnv: "DEEPSEEK_API_KEY",
		Search: false, Note: "官方 API 不联网，测的是模型参数化知识里的品牌认知",
	},
	"kimi": {
		Code: "kimi", Name: "Kimi", Market: "cn",
		Base: "https://api.moonshot.cn/v1",
		Model: "kimi-k2-0905-preview", ModelEnv: "MOONSHOT_MODEL", KeyEnv: "MOONSHOT_API_KEY",
		Search: false, Note: "默认不联网；需要联网请在网页端采样",
	},
	"minimax": {
		Code: "minimax", Name: "MiniMax", Market: "cn",
		Base: "https://api.minimaxi.com/v1",
		Model: "MiniMax-M2", ModelEnv: "MINIMAX_MODEL", KeyEnv: "MINIMAX_API_KEY",
		Search: false, Note: "OpenAI 兼容端点，不联网；海螺 AI 网页版需人工采",
	},
	"gemini": {
		Code: "gemini", Name: "Gemini", Market: "global",
		Base: "https://generativelanguage.googleapis.com/v1beta/openai",
		Model: "gemini-2.5-flash", ModelEnv: "GEMINI_MODEL", KeyEnv: "GEMINI_API_KEY",
		Search: false, Note: "OpenAI 兼容端点不带 grounding；Google AI Overview 要在网页端采",
	},
	"openai": {
		Code: "openai", Name: "OpenAI(ChatGPT)", Market: "global",
		Base: "https://api.openai.com/v1",
		Model: "gpt-4o-mini", ModelEnv: "OPENAI_MODEL", KeyEnv: "OPENAI_API_KEY",
		Search: false, Note: "Chat Completions 默认不联网；ChatGPT 网页版的搜索行为要另外采",
	},
	"claude": {
		Code: "claude", Name: "Claude", Market: "global", Protocol: "anthropic",
		Base: "https://api.anthropic.com/v1",
		Model: "claude-sonnet-5", ModelEnv: "ANTHROPIC_MODEL", KeyEnv: "ANTHROPIC_API_KEY",
		Search: false, Note: "API 不联网；Claude 网页版（开 Web Search）需人工采",
	},
	"grok": {
		Code: "grok", Name: "Grok", Market: "global",
		Base: "https://api.x.ai/v1",
		Model: "grok-3-mini", ModelEnv: "GROK_MODEL", KeyEnv: "XAI_API_KEY",
		Search: false, Note: "xAI API，不联网；X 内嵌的 Grok 联网行为需在网页端采",
	},
	"perplexity": {
		Code: "perplexity", Name: "Perplexity", Market: "global",
		Base: "https://api.perplexity.ai",
		Model: "sonar", ModelEnv: "PERPLEXITY_MODEL", KeyEnv: "PERPLEXITY_API_KEY",
		Search: true, Note: "原生联网并返回 citations，海外采样里证据质量最好的一个",
	},
}

type ManualPlatform struct {
	Label  string
	Market string
}

var ManualOnly = map[string]ManualPlatform{
	"nano_ai":    {Label: "纳米AI搜索（360）", Market: "cn"},
	"baidu":      {Label: "百度 AI 搜索", Market: "cn"},
	"doubao_app": {Label: "豆包 App / 网页版（与方舟 API 结果不同，需分开采）", Market: "cn"},
	"chatgpt":    {Label: "ChatGPT 网页版（开 Search）", Market: "global"},
	"claude_web": {Label: "Claude 网页版（开 Web Search）", Market: "global"},
	"google_aio": {Label: "Google AI Overviews（搜索页顶部 AI 摘要，无则记「未触发」）", Market: "global"},
	"metaso":     {Label: "秘塔AI搜索（引用为角标非链接，答案可采、引用常为 0 条）", Market: "cn"},
}

var BuyerGroups = map[string]bool{"价格": true, "推荐": true, "比较": true, "替代": true}

var LLMPrefs = []string{"deepseek", "glm", "doubao", "openai", "gemini"}

func MarketOf(platform string) string {
	if p, ok := Providers[platform]; ok {
		return p.Market
	}
	if m, ok := ManualOnly[platform]; ok {
		return m.Market
	}
	geolib.Info(fmt.Sprintf("未识别的平台代码 %q，市场标记为 unknown（不进国内/海外统计）", platform))
	return "unknown"
}

func LabelOf(platform string) string {
	if p, ok := Providers[platform]; ok {
		return p.Name
	}
	if m, ok := ManualOnly[platform]; ok {
		return m.Label
	}
	return platform
}

func QuestionsFor(cfg map[string]any, platform string) []map[string]any {
	m := MarketOf(platform)
	out := make([]map[string]any, 0)
	defMkt := geolib.Str(cfg, "market")
	if defMkt == "" {
		defMkt = "cn"
	}
	qs, _ := cfg["questions"].([]any)
	for _, item := range qs {
		q, ok := item.(map[string]any)
		if !ok {
			continue
		}
		qm := geolib.Str(q, "market")
		if qm == "" {
			qm = defMkt
		}
		if qm == "both" || qm == m {
			out = append(out, q)
		}
	}
	return out
}

func providerBase(p Provider) string {
	if p.Code == "openai" {
		if v := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")); v != "" {
			return v
		}
	}
	return p.Base
}

func pModel(p Provider) string {
	if p.ModelEnv != "" {
		if v := os.Getenv(p.ModelEnv); v != "" {
			return v
		}
	}
	return p.Model
}

func ModelFor(platform string) string {
	p, ok := Providers[platform]
	if !ok {
		return ""
	}
	return pModel(p)
}

func Available(platform string) bool {
	p, ok := Providers[platform]
	if !ok {
		return false
	}
	return os.Getenv(p.KeyEnv) != ""
}

func PickLLM(prefer string) string {
	if prefer != "" {
		if Available(prefer) {
			return prefer
		}
		return ""
	}
	for _, c := range LLMPrefs {
		if Available(c) {
			return c
		}
	}
	return ""
}

// HTTPPostFunc allows mocking LLM POST calls in tests.
var HTTPPostFunc func(req *http.Request, timeoutSec int) (*http.Response, error)

func doPost(req *http.Request, timeoutSec int) (*http.Response, error) {
	if HTTPPostFunc != nil {
		return HTTPPostFunc(req, timeoutSec)
	}
	c := &http.Client{
		Timeout:   time.Duration(timeoutSec) * time.Second,
		Transport: geolib.HTTPClient.Transport,
	}
	return c.Do(req)
}

func postJSON(rawURL string, headers map[string]string, payload any, timeout int) (int, []byte, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := doPost(req, timeout)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, b, nil
}

func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded")
}

func errText(status int, body []byte) string {
	r := []rune(string(body))
	if len(r) > 300 {
		r = r[:300]
	}
	return fmt.Sprintf("HTTP %d: %s", status, string(r))
}

func AskArk(p Provider, key, question string, timeout int) map[string]any {
	base := providerBase(p)
	H := map[string]string{"Authorization": "Bearer " + key, "Content-Type": "application/json"}
	model := pModel(p)

	status, raw, err := postJSON(base+"/responses", H, map[string]any{
		"model": model,
		"input": question,
		"tools": []map[string]any{{"type": "web_search"}},
	}, timeout)
	if err == nil {
		if status == 200 {
			var d map[string]any
			if json.Unmarshal(raw, &d) == nil {
				var answer strings.Builder
				var refs []map[string]string
				if outs, ok := d["output"].([]any); ok {
					for _, it := range outs {
						item, _ := it.(map[string]any)
						if contents, ok := item["content"].([]any); ok {
							for _, cc := range contents {
								c, _ := cc.(map[string]any)
								tp := geolib.Str(c, "type")
								if tp == "output_text" || tp == "text" {
									answer.WriteString(geolib.Str(c, "text"))
								}
								if anns, ok := c["annotations"].([]any); ok {
									for _, aa := range anns {
										ann, _ := aa.(map[string]any)
										if u := geolib.Str(ann, "url"); u != "" {
											refs = append(refs, map[string]string{"url": u, "title": geolib.Str(ann, "title")})
										}
									}
								}
							}
						}
						if ress, ok := item["results"].([]any); ok {
							for _, rr := range ress {
								if res, ok := rr.(map[string]any); ok {
									if u := geolib.Str(res, "url"); u != "" {
										refs = append(refs, map[string]string{"url": u, "title": geolib.Str(res, "title")})
									}
								}
							}
						}
					}
				}
				if answer.Len() > 0 {
					return map[string]any{
						"ok": true, "answer": answer.String(), "citations": dedupRefs(refs),
						"raw_model": model, "searched": true,
					}
				}
			}
		} else if !strings.Contains(string(raw), "ToolNotOpen") {
			return map[string]any{"ok": false, "answer": "", "error": errText(status, raw)}
		}
	}

	status, raw, err = postJSON(base+"/chat/completions", H, map[string]any{
		"model":    model,
		"messages": []map[string]any{{"role": "user", "content": question}},
	}, timeout)
	if err != nil {
		return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("RequestError: %v", err)}
	}
	if status != 200 {
		return map[string]any{"ok": false, "answer": "", "error": errText(status, raw)}
	}
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("JSONDecodeError: %v", err)}
	}
	ans := extractChoiceContent(d)
	return map[string]any{"ok": true, "answer": ans, "citations": []map[string]string{}, "raw_model": model, "searched": false}
}

func AskAnthropic(p Provider, key, question string, timeout int) map[string]any {
	base := providerBase(p)
	model := pModel(p)
	delays := []time.Duration{1 * time.Second, 3 * time.Second}
	headers := map[string]string{
		"x-api-key":         key,
		"anthropic-version": "2023-06-01",
		"content-type":      "application/json",
	}
	for attempt := 0; attempt <= len(delays); attempt++ {
		status, raw, err := postJSON(base+"/messages", headers, map[string]any{
			"model":      model,
			"max_tokens": 4096,
			"messages":   []map[string]any{{"role": "user", "content": question}},
		}, timeout)
		if err != nil {
			if isTimeoutErr(err) && attempt < len(delays) {
				geolib.SleepFunc(delays[attempt])
				continue
			}
			errName := "RequestError"
			if isTimeoutErr(err) {
				errName = "Timeout"
			}
			return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("%s: %v", errName, err)}
		}
		if status != 200 {
			if (status == 429 || status >= 500) && attempt < len(delays) {
				geolib.SleepFunc(delays[attempt])
				continue
			}
			return map[string]any{"ok": false, "answer": "", "error": errText(status, raw)}
		}
		var d map[string]any
		if err := json.Unmarshal(raw, &d); err != nil {
			return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("JSONDecodeError: %v", err)}
		}
		if geolib.Str(d, "stop_reason") == "refusal" {
			return map[string]any{"ok": false, "answer": "", "error": "安全分类器拒答（stop_reason=refusal）"}
		}
		var ans strings.Builder
		if blocks, ok := d["content"].([]any); ok {
			for _, bb := range blocks {
				b, _ := bb.(map[string]any)
				if geolib.Str(b, "type") == "text" {
					ans.WriteString(geolib.Str(b, "text"))
				}
			}
		}
		rawModel := geolib.Str(d, "model")
		if rawModel == "" {
			rawModel = model
		}
		return map[string]any{"ok": true, "answer": ans.String(), "citations": []map[string]string{}, "raw_model": rawModel}
	}
	return map[string]any{"ok": false, "answer": "", "error": "unknown error"}
}

func Ask(platform, question string, timeouts ...int) map[string]any {
	timeout := 120
	if len(timeouts) > 0 && timeouts[0] > 0 {
		timeout = timeouts[0]
	}
	p, ok := Providers[platform]
	if !ok {
		return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("未知平台 %s", platform)}
	}
	key := os.Getenv(p.KeyEnv)
	if key == "" {
		return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("缺少环境变量 %s", p.KeyEnv)}
	}
	if p.Protocol == "ark" {
		return AskArk(p, key, question, timeout)
	}
	if p.Protocol == "anthropic" {
		return AskAnthropic(p, key, question, timeout)
	}
	model := pModel(p)
	body := map[string]any{
		"model":       model,
		"messages":    []map[string]any{{"role": "user", "content": question}},
		"temperature": 0.7,
	}
	for k, v := range p.Extra {
		body[k] = v
	}
	base := providerBase(p)
	headers := map[string]string{"Authorization": "Bearer " + key, "Content-Type": "application/json"}
	delays := []time.Duration{1 * time.Second, 3 * time.Second}
	for attempt := 0; attempt <= len(delays); attempt++ {
		status, raw, err := postJSON(base+"/chat/completions", headers, body, timeout)
		if err != nil {
			if isTimeoutErr(err) && attempt < len(delays) {
				geolib.SleepFunc(delays[attempt])
				continue
			}
			errName := "RequestError"
			if isTimeoutErr(err) {
				errName = "Timeout"
			}
			return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("%s: %v", errName, err)}
		}
		if status != 200 {
			if (status == 429 || status >= 500) && attempt < len(delays) {
				geolib.SleepFunc(delays[attempt])
				continue
			}
			return map[string]any{"ok": false, "answer": "", "error": errText(status, raw)}
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil {
			return map[string]any{"ok": false, "answer": "", "error": fmt.Sprintf("JSONDecodeError: %v", err)}
		}
		answer := extractChoiceContent(data)
		var refs []map[string]string
		if si := geolib.MapVal(data, "search_info"); si != nil {
			if sr, ok := si["search_results"].([]any); ok {
				for _, it := range sr {
					m, _ := it.(map[string]any)
					if u := geolib.Str(m, "url"); u != "" {
						refs = append(refs, map[string]string{"url": u, "title": geolib.Str(m, "title")})
					}
				}
			}
		}
		if sr, ok := data["search_results"].([]any); ok {
			for _, it := range sr {
				if m, ok := it.(map[string]any); ok {
					if u := geolib.Str(m, "url"); u != "" {
						refs = append(refs, map[string]string{"url": u, "title": geolib.Str(m, "title")})
					}
				}
			}
		}
		if cits, ok := data["citations"].([]any); ok {
			for _, u := range cits {
				if s, ok := u.(string); ok && s != "" {
					refs = append(refs, map[string]string{"url": s, "title": ""})
				}
			}
		}
		rawModel := geolib.Str(data, "model")
		if rawModel == "" {
			rawModel = model
		}
		return map[string]any{
			"ok":        true,
			"answer":    answer,
			"citations": dedupRefs(refs),
			"raw_model": rawModel,
		}
	}
	return map[string]any{"ok": false, "answer": "", "error": "unknown error"}
}

func extractChoiceContent(data map[string]any) string {
	choices, _ := data["choices"].([]any)
	if len(choices) == 0 {
		return ""
	}
	c0, _ := choices[0].(map[string]any)
	msg, _ := c0["message"].(map[string]any)
	return geolib.Str(msg, "content")
}

func dedupRefs(refs []map[string]string) []map[string]string {
	seen := make(map[string]bool)
	out := make([]map[string]string, 0, len(refs))
	for _, r := range refs {
		u := r["url"]
		if !seen[u] {
			seen[u] = true
			out = append(out, r)
		}
	}
	return out
}

// ------------------------------------------------------------ 答案解析

var (
	URLRe   = regexp.MustCompile(`https?://[^\s\)\]\"'，。；]+`)
	reNeg   = regexp.MustCompile(`(?i)不是|并非|不属于|不同于|not |isn't|aren't`)
	NegCues = regexp.MustCompile(`(?i)不推荐|避雷|缺点|劣势|投诉|差评|跑路|骗局|割韭菜|不靠谱|慎用|翻车|已倒闭|停止运营|维权|退款难|not recommended|avoid|scam|complaints?|lawsuit|shut ?down|worse than|downsides?`)
)

func isLatinAlnum(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func EntitiesOf(cfg map[string]any) ([]string, map[string][]string) {
	b := geolib.MapVal(cfg, "brand")
	bname := geolib.Str(b, "name")
	names := make([]string, 0)
	alias := make(map[string][]string)
	if bname != "" {
		names = append(names, bname)
		list := []string{bname}
		if b != nil {
			list = append(list, geolib.SliceStr(b["aliases"])...)
		}
		alias[bname] = list
	}
	if comps, ok := cfg["competitors"].([]any); ok {
		for _, cc := range comps {
			c, _ := cc.(map[string]any)
			cn := geolib.Str(c, "name")
			if cn == "" {
				continue
			}
			if _, exists := alias[cn]; !exists {
				names = append(names, cn)
			}
			list := []string{cn}
			list = append(list, geolib.SliceStr(c["aliases"])...)
			alias[cn] = list
		}
	}
	return names, alias
}

type Span struct {
	Start int
	End   int
}

func AliasSpans(text, alias string) []Span {
	if alias == "" || text == "" {
		return nil
	}
	left := isLatinAlnum(alias[0])
	right := isLatinAlnum(alias[len(alias)-1])
	var re *regexp.Regexp
	if left || right {
		re = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(alias))
	} else {
		re = regexp.MustCompile(regexp.QuoteMeta(alias))
	}
	raw := re.FindAllStringIndex(text, -1)
	if len(raw) == 0 {
		return nil
	}
	out := make([]Span, 0, len(raw))
	for _, m := range raw {
		s, e := m[0], m[1]
		if left && s > 0 && isLatinAlnum(text[s-1]) {
			continue
		}
		if right && e < len(text) && isLatinAlnum(text[e]) {
			continue
		}
		out = append(out, Span{Start: s, End: e})
	}
	return out
}

func SentenceAt(text string, pos int) string {
	seps := []string{"。", "！", "？", "!", "?", "\n"}
	start := 0
	for _, sep := range seps {
		if idx := strings.LastIndex(text[:pos], sep); idx >= 0 {
			cand := idx + len(sep)
			if cand > start {
				start = cand
			}
		}
	}
	end := len(text)
	for _, sep := range seps {
		if idx := strings.Index(text[pos:], sep); idx >= 0 {
			cand := pos + idx + len(sep)
			if cand < end {
				end = cand
			}
		}
	}
	return text[start:end]
}

func EntityHit(text string, aliases []string) (int, bool) {
	var hits []Span
	for _, a := range aliases {
		if a == "" {
			continue
		}
		hits = append(hits, AliasSpans(text, a)...)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Start != hits[j].Start {
			return hits[i].Start < hits[j].Start
		}
		return hits[i].End < hits[j].End
	})
	firstValid := -1
	negated := false
	for _, h := range hits {
		if reNeg.MatchString(SentenceAt(text, h.Start)) {
			negated = true
		} else {
			if firstValid == -1 || h.Start < firstValid {
				firstValid = h.Start
			}
		}
	}
	return firstValid, negated
}

func FirstPos(text string, names []string) int {
	pos, _ := EntityHit(text, names)
	return pos
}

func BrandInQuestion(question string, cfg map[string]any) bool {
	b := geolib.MapVal(cfg, "brand")
	if b == nil {
		return false
	}
	ql := strings.ToLower(question)
	if site := geolib.Str(b, "site"); site != "" {
		if pu, err := url.Parse(site); err == nil {
			host := strings.TrimPrefix(strings.ToLower(pu.Host), "www.")
			if host != "" && strings.Contains(ql, host) {
				return true
			}
		}
	}
	names := []string{geolib.Str(b, "name")}
	names = append(names, geolib.SliceStr(b["aliases"])...)
	for _, n := range names {
		if n != "" && strings.Contains(ql, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func sliceRuneWindow(s string, byteStart, byteEnd, before, after int) string {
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

func AnalyzeAnswer(answer string, cfg map[string]any, citations []map[string]string) map[string]any {
	b := geolib.MapVal(cfg, "brand")
	brand := geolib.Str(b, "name")
	names, alias := EntitiesOf(cfg)
	positions := make(map[string]int, len(names))
	needsReview := false
	for _, n := range names {
		pos, negated := EntityHit(answer, alias[n])
		positions[n] = pos
		needsReview = needsReview || negated
	}
	present := make(map[string]bool, len(names))
	var ordered []string
	for _, n := range names {
		p := positions[n]
		present[n] = p >= 0
		if p >= 0 {
			ordered = append(ordered, n)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return positions[ordered[i]] < positions[ordered[j]]
	})
	if ordered == nil {
		ordered = []string{}
	}

	urls := URLRe.FindAllString(answer, -1)
	for _, c := range citations {
		if u := c["url"]; u != "" {
			urls = append(urls, u)
		}
	}
	domSet := make(map[string]bool)
	for _, u := range urls {
		if pu, err := url.Parse(u); err == nil {
			h := strings.TrimPrefix(strings.ToLower(pu.Host), "www.")
			if h != "" {
				domSet[h] = true
			}
		}
	}
	citedDomains := make([]string, 0, len(domSet))
	for d := range domSet {
		citedDomains = append(citedDomains, d)
	}
	sort.Strings(citedDomains)

	own := ""
	if geolib.HasSite(cfg) {
		if pu, err := url.Parse(geolib.Str(b, "site")); err == nil {
			own = strings.TrimPrefix(strings.ToLower(pu.Host), "www.")
		}
	}
	ownCited := false
	if own != "" {
		for _, d := range citedDomains {
			if d == own || strings.HasSuffix(d, "."+own) {
				ownCited = true
				break
			}
		}
	}

	negSet := make(map[string]bool)
	if present[brand] {
		for _, a := range alias[brand] {
			for _, sp := range AliasSpans(answer, a) {
				win := sliceRuneWindow(answer, sp.Start, sp.End, 80, 160)
				for _, m := range NegCues.FindAllString(win, -1) {
					negSet[strings.ToLower(m)] = true
				}
			}
		}
	}
	negCues := make([]string, 0, len(negSet))
	for c := range negSet {
		negCues = append(negCues, c)
	}
	sort.Strings(negCues)

	brandRank := 0
	for idx, n := range ordered {
		if n == brand {
			brandRank = idx + 1
			break
		}
	}
	comps := make([]string, 0)
	for _, n := range names {
		if n != brand && present[n] {
			comps = append(comps, n)
		}
	}

	return map[string]any{
		"brand_mentioned":       present[brand],
		"brand_rank":            brandRank,
		"candidates":            ordered,
		"competitors_mentioned": comps,
		"cited_domains":         citedDomains,
		"own_domain_cited":      ownCited,
		"answer_chars":          utf8.RuneCountInString(answer),
		"needs_review":          needsReview || len(negCues) > 0,
		"negative_cues":         negCues,
	}
}

func DedupRows(rows []map[string]any) []map[string]any {
	type dkey struct {
		plat string
		qid  string
		rnd  string
		mode string
	}
	order := make([]dkey, 0, len(rows))
	seen := make(map[dkey]map[string]any, len(rows))
	for _, r := range rows {
		k := dkey{
			plat: geolib.Str(r, "platform"),
			qid:  geolib.Str(r, "question_id"),
			rnd:  fmt.Sprintf("%v", r["round"]),
			mode: geolib.Str(r, "sample_mode"),
		}
		if _, exists := seen[k]; !exists {
			order = append(order, k)
		}
		seen[k] = r
	}
	out := make([]map[string]any, 0, len(order))
	for _, k := range order {
		out = append(out, seen[k])
	}
	return out
}

func Aggregate(rows []map[string]any, cfg map[string]any) map[string]any {
	var platOrder []string
	byPlat := make(map[string][]map[string]any)
	for _, r := range rows {
		p := geolib.Str(r, "platform")
		if _, exists := byPlat[p]; !exists {
			platOrder = append(platOrder, p)
		}
		byPlat[p] = append(byPlat[p], r)
	}
	out := make(map[string]any, len(platOrder))
	hasSite := geolib.HasSite(cfg)
	for _, plat := range platOrder {
		allRs := byPlat[plat]
		var probe, rs []map[string]any
		for _, r := range allRs {
			if geolib.BoolVal(r, "brand_in_question") || BrandInQuestion(geolib.Str(r, "question"), cfg) {
				probe = append(probe, r)
			} else {
				rs = append(rs, r)
			}
		}
		n := len(rs)
		market := ""
		if n > 0 {
			market = geolib.Str(rs[0], "market")
		}
		if market == "" {
			market = MarketOf(plat)
		}

		mentioned := 0
		top1 := 0
		top3 := 0
		ownCited := 0
		var rankSum int
		var rankCount int
		comp := make(map[string]int)
		dom := make(map[string]int)
		for _, r := range rs {
			a := geolib.MapVal(r, "analysis")
			if geolib.BoolVal(a, "brand_mentioned") {
				mentioned++
				rk := geolib.IntVal(a, "brand_rank")
				if rk > 0 {
					rankSum += rk
					rankCount++
					if rk == 1 {
						top1++
					}
					if rk <= 3 {
						top3++
					}
				}
			}
			if geolib.BoolVal(a, "own_domain_cited") {
				ownCited++
			}
			for _, c := range geolib.SliceStr(a["competitors_mentioned"]) {
				comp[c]++
			}
			for _, d := range geolib.SliceStr(a["cited_domains"]) {
				dom[d]++
			}
		}

		var mentionRate, top1Rate, top3Rate, avgRank, ownCiteRate any
		if n > 0 {
			mentionRate = geolib.Round(float64(mentioned)/float64(n), 3)
			top1Rate = geolib.Round(float64(top1)/float64(n), 3)
			top3Rate = geolib.Round(float64(top3)/float64(n), 3)
			if hasSite {
				ownCiteRate = geolib.Round(float64(ownCited)/float64(n), 3)
			}
		}
		if rankCount > 0 {
			avgRank = geolib.Round(float64(rankSum)/float64(rankCount), 2)
		}

		probeRecRate := any(nil)
		probeOwnRate := any(nil)
		if len(probe) > 0 {
			pMent, pOwn := 0, 0
			for _, r := range probe {
				a := geolib.MapVal(r, "analysis")
				if geolib.BoolVal(a, "brand_mentioned") {
					pMent++
				}
				if geolib.BoolVal(a, "own_domain_cited") {
					pOwn++
				}
			}
			probeRecRate = geolib.Round(float64(pMent)/float64(len(probe)), 3)
			if hasSite {
				probeOwnRate = geolib.Round(float64(pOwn)/float64(len(probe)), 3)
			}
		}

		out[plat] = map[string]any{
			"market":               market,
			"label":                LabelOf(plat),
			"samples":              n,
			"mention_rate":         mentionRate,
			"top1_rate":            top1Rate,
			"top3_rate":            top3Rate,
			"avg_rank":             avgRank,
			"own_domain_cite_rate": ownCiteRate,
			"competitor_mentions":  comp,
			"top_cited_domains":    topNCounts(dom, 15),
			"probe": map[string]any{
				"samples":              len(probe),
				"recognized_rate":      probeRecRate,
				"own_domain_cite_rate": probeOwnRate,
			},
		}
	}
	return out
}

func topNCounts(m map[string]int, limit int) map[string]int {
	type kv struct {
		k string
		v int
	}
	arr := make([]kv, 0, len(m))
	for k, v := range m {
		arr = append(arr, kv{k, v})
	}
	sort.SliceStable(arr, func(i, j int) bool {
		if arr[i].v != arr[j].v {
			return arr[i].v > arr[j].v
		}
		return arr[i].k < arr[j].k
	})
	if limit > 0 && len(arr) > limit {
		arr = arr[:limit]
	}
	out := make(map[string]int, len(arr))
	for _, x := range arr {
		out[x.k] = x.v
	}
	return out
}

func ConfirmCompetitors(slug string, rows []map[string]any) {
	seen := make(map[string]bool)
	for _, r := range rows {
		a := geolib.MapVal(r, "analysis")
		if a == nil {
			continue
		}
		for _, c := range geolib.SliceStr(a["competitors_mentioned"]) {
			seen[c] = true
		}
	}
	if len(seen) == 0 {
		return
	}
	cfg := geolib.LoadConfig(slug)
	var confirmed []string
	if comps, ok := cfg["competitors"].([]any); ok {
		for _, cc := range comps {
			c, ok := cc.(map[string]any)
			if !ok {
				continue
			}
			if v, exists := c["confirmed"]; exists && v == false && seen[geolib.Str(c, "name")] {
				c["confirmed"] = true
				confirmed = append(confirmed, geolib.Str(c, "name"))
			}
		}
	}
	if len(confirmed) > 0 {
		_ = geolib.SaveConfig(slug, cfg)
		geolib.Info("  竞品经采样确认：" + strings.Join(confirmed, "、"))
	}
}

func Run(slug string, platforms []string, repeat int, limit int) map[string]any {
	if repeat <= 0 {
		repeat = 1
	}
	cfg := geolib.LoadConfig(slug)
	qs, _ := cfg["questions"].([]any)
	if len(qs) == 0 {
		geolib.Die("geo.json 里还没有问题库，先让 Claude 生成 questions（见 SKILL.md 步骤 2）")
	}

	plats := platforms
	if len(plats) == 0 {
		for _, p := range geolib.SliceStr(cfg["platforms"]) {
			if _, ok := Providers[p]; ok {
				plats = append(plats, p)
			}
		}
	}
	var runnable, skipped []string
	for _, p := range plats {
		if Available(p) {
			runnable = append(runnable, p)
		} else {
			skipped = append(skipped, p)
		}
	}
	if len(skipped) > 0 {
		var s []string
		for _, p := range skipped {
			s = append(s, fmt.Sprintf("%s(%s)", p, Providers[p].KeyEnv))
		}
		geolib.Info("跳过（缺 API Key）：" + strings.Join(s, "、"))
	}
	if len(runnable) == 0 {
		geolib.Info("没有可用的 API 平台。用 `geolook sample-sheet` 导出人工/浏览器采样清单。")
		return map[string]any{}
	}

	type job struct {
		plat string
		q    map[string]any
		rnd  int
	}
	var jobs []job
	for _, plat := range runnable {
		questions := QuestionsFor(cfg, plat)
		if limit > 0 && len(questions) > limit {
			questions = questions[:limit]
		}
		if len(questions) == 0 {
			geolib.Info(fmt.Sprintf("跳过 %s：问题库里没有 %s 市场的问题", plat, MarketOf(plat)))
			continue
		}
		geolib.Info(fmt.Sprintf("[%s] %s 市场 · %d 题 × %d 轮", plat, MarketOf(plat), len(questions), repeat))
		for _, q := range questions {
			for k := 1; k <= repeat; k++ {
				jobs = append(jobs, job{plat: plat, q: q, rnd: k})
			}
		}
	}

	ctx := context.Background()
	st := store.MustDefault()
	today := geolib.Today()

	var mu sync.Mutex
	done := 0
	total := len(jobs)
	var rows []map[string]any

	one := func(jb job) map[string]any {
		t0 := time.Now()
		qtext := geolib.Str(jb.q, "text")
		res := Ask(jb.plat, qtext)
		elapsedMs := int(time.Since(t0).Milliseconds())
		okVal := geolib.BoolVal(res, "ok")
		searched := Providers[jb.plat].Search
		if s, exists := res["searched"]; exists {
			searched, _ = s.(bool)
		}
		cits, _ := res["citations"].([]map[string]string)
		if cits == nil {
			cits = []map[string]string{}
		}
		ans := geolib.Str(res, "answer")
		var analysis map[string]any
		if okVal {
			analysis = AnalyzeAnswer(ans, cfg, cits)
		} else {
			analysis = map[string]any{
				"brand_mentioned": false, "brand_rank": 0, "candidates": []string{},
				"competitors_mentioned": []string{}, "cited_domains": []string{},
				"own_domain_cited": false, "answer_chars": 0, "needs_review": false, "negative_cues": []string{},
			}
		}
		rec := map[string]any{
			"date":              today,
			"ts":                geolib.NowISO(),
			"platform":          jb.plat,
			"platform_name":     Providers[jb.plat].Name,
			"market":            MarketOf(jb.plat),
			"terminal":          "api",
			"sample_mode":       "api",
			"evidence_level":    "B_api_可复现",
			"search_enabled":    searched,
			"question_id":       jb.q["id"],
			"question":          qtext,
			"round":             jb.rnd,
			"brand_in_question": BrandInQuestion(qtext, cfg),
			"ok":                okVal,
			"error":             res["error"],
			"elapsed_ms":        elapsedMs,
			"answer":            ans,
			"citations":         cits,
			"analysis":          analysis,
			"needs_review":      geolib.BoolVal(analysis, "needs_review"),
		}
		return rec
	}

	byPlat := make(map[string][]job)
	var platOrder []string
	for _, jb := range jobs {
		if _, ok := byPlat[jb.plat]; !ok {
			platOrder = append(platOrder, jb.plat)
		}
		byPlat[jb.plat] = append(byPlat[jb.plat], jb)
	}

	var wg sync.WaitGroup
	for _, plat := range platOrder {
		pJobs := byPlat[plat]
		wg.Add(1)
		go func(pJobs []job) {
			defer wg.Done()
			for _, jb := range pJobs {
				rec := one(jb)
				_ = st.Samples().AppendSamples(ctx, slug, today, []map[string]any{rec})
				mu.Lock()
				done++
				rows = append(rows, rec)
				flag := "·"
				if geolib.BoolVal(geolib.MapVal(rec, "analysis"), "brand_mentioned") {
					flag = "✓"
				} else if !geolib.BoolVal(rec, "ok") {
					flag = "✗"
				}
				qr := []rune(geolib.Str(rec, "question"))
				if len(qr) > 32 {
					qr = qr[:32]
				}
				fmt.Fprintf(geolib.Stderr, "[geo] %3d/%d %s [%s] %s\n", done, total, flag, geolib.Str(rec, "platform"), string(qr))
				mu.Unlock()
				geolib.SleepFunc(400 * time.Millisecond)
			}
		}(pJobs)
	}
	wg.Wait()

	storedRows, _ := st.Samples().ListSamplesByDate(ctx, slug, today)
	allRows := DedupRows(storedRows)
	var okRows []map[string]any
	for _, r := range allRows {
		if geolib.BoolVal(r, "ok") {
			okRows = append(okRows, r)
		}
	}
	metrics := map[string]any{
		"slug":           slug,
		"date":           today,
		"generated_at":   geolib.NowISO(),
		"question_count": len(qs),
		"sample_count":   len(allRows),
		"platforms":      Aggregate(okRows, cfg),
	}
	_ = st.Snapshots().UpsertMetrics(ctx, slug, today, metrics)
	ConfirmCompetitors(slug, okRows)
	geolib.Info(fmt.Sprintf("采样完成：%d 条", len(rows)))
	return metrics
}

func Sheet(slug, intent string, limit int) string {
	cfg := geolib.LoadConfig(slug)
	var plats []string
	for _, p := range geolib.SliceStr(cfg["platforms"]) {
		if _, isMan := ManualOnly[p]; isMan || !Available(p) {
			plats = append(plats, p)
		}
	}
	tag := "manual"
	titleSuffix := ""
	if intent == "buyer" {
		tag = "buyer"
		titleSuffix = "（买家意图周检）"
	}
	brandName := geolib.Str(geolib.MapVal(cfg, "brand"), "name")
	today := geolib.Today()
	lines := []string{
		fmt.Sprintf("# %s · AI 答案人工采样表 · %s%s", brandName, today, titleSuffix),
		"",
		"用法：每个平台逐题提问，把**完整答案原文**（含引用链接）粘到对应的 ```answer 代码块里，",
		"然后运行 `geolook sample-import --slug " + slug + " --file <本文件>`。",
		"",
		"**采样纪律（违反任何一条，这份样本就不算 A 级证据）：**",
		"",
		"1. **无痕/隐私模式**，且不登录账号——登录态的个性化会污染样本，测出来的是「AI 对你的画像」不是「AI 对大众的回答」",
		"2. 每题**新开对话**，不连续追问——上下文会让后面的答案带着前面的偏置",
		"3. 复制**完整答案原文**，包括引用链接/来源列表，不要只摘品牌相关的句子",
		"4. 答案里没有你的品牌时照样粘贴——「没提到」正是最重要的数据，别只记提到的",
		"5. 留空的题目会被跳过，不会被当成「品牌未被提及」",
		"",
	}
	for _, plat := range plats {
		qs := QuestionsFor(cfg, plat)
		if intent == "buyer" {
			var filtered []map[string]any
			for _, q := range qs {
				if BuyerGroups[geolib.Str(q, "group")] {
					filtered = append(filtered, q)
				}
			}
			qs = filtered
		}
		if limit > 0 && len(qs) > limit {
			qs = qs[:limit]
		}
		if len(qs) == 0 {
			continue
		}
		mk := "海外"
		if MarketOf(plat) == "cn" {
			mk = "国内"
		}
		lines = append(lines, fmt.Sprintf("## platform: %s", plat),
			fmt.Sprintf("> %s（%s市场 · %d 题）", LabelOf(plat), mk, len(qs)), "")
		for _, q := range qs {
			lines = append(lines, fmt.Sprintf("### %v · %s", q["id"], geolib.Str(q, "text")), "", "```answer", "", "```", "")
		}
	}
	path := filepath.Join(geolib.ProjectDir(slug), "samples", fmt.Sprintf("%s-%s.md", today, tag))
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
	geolib.Info("采样表已导出：" + path)
	return path
}

var (
	rePlatHeader  = regexp.MustCompile(`(?m)^##\s+platform:\s*(\S+)\s*$`)
	reAnswerBlock = regexp.MustCompile("(?ms)^###\\s+(\\S+)\\s*·\\s*(.+?)\\n(.*?)```answer\\n(.*?)```")
)

func SampleImport(slug, file string) map[string]any {
	cfg := geolib.LoadConfig(slug)
	raw, err := os.ReadFile(file)
	if err != nil {
		geolib.Die(err.Error())
	}
	text := string(raw)
	qmap := make(map[string]string)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, it := range qs {
			if q, ok := it.(map[string]any); ok {
				qmap[geolib.Str(q, "id")] = geolib.Str(q, "text")
			}
		}
	}

	var rows []map[string]any
	locs := rePlatHeader.FindAllStringSubmatchIndex(text, -1)
	for i, loc := range locs {
		platform := strings.TrimSpace(text[loc[2]:loc[3]])
		bodyStart := loc[1]
		bodyEnd := len(text)
		if i+1 < len(locs) {
			bodyEnd = locs[i+1][0]
		}
		body := text[bodyStart:bodyEnd]
		for _, m := range reAnswerBlock.FindAllStringSubmatch(body, -1) {
			qid := m[1]
			qtext := strings.TrimSpace(m[2])
			answer := strings.TrimSpace(m[4])
			if answer == "" {
				continue
			}
			qt := qmap[qid]
			if qt == "" {
				qt = qtext
			}
			analysis := AnalyzeAnswer(answer, cfg, nil)
			rec := map[string]any{
				"date":           geolib.Today(),
				"ts":             geolib.NowISO(),
				"platform":       platform,
				"platform_name":  LabelOf(platform),
				"market":         MarketOf(platform),
				"terminal":       "web",
				"sample_mode":    "manual",
				"evidence_level": "A_人工真实样本",
				"search_enabled": true,
				"question_id":       qid,
				"question":          qt,
				"round":             1,
				"brand_in_question": BrandInQuestion(qt, cfg),
				"ok":                true,
				"error":             nil,
				"answer":            answer,
				"citations":         []any{},
				"analysis":          analysis,
				"needs_review":      geolib.BoolVal(analysis, "needs_review"),
			}
			rows = append(rows, rec)
		}
	}
	if len(rows) == 0 {
		geolib.Die("没解析到任何答案，检查 ```answer 代码块是否填写")
	}
	var metrics map[string]any
	_ = geolib.ProjectLock(slug, func() error {
		metrics = StoreManualRows(slug, cfg, rows)
		return nil
	})
	geolib.Info(fmt.Sprintf("导入 %d 条人工样本", len(rows)))
	return metrics
}

// ---------------------------------------------------------------- 样本库

func SampleKey(r map[string]any) string {
	return store.SampleKey(r)
}

func SampleDates(slug string) []string {
	dates, _ := store.MustDefault().Samples().ListSampleDates(context.Background(), slug)
	return dates
}

func ListSamples(slug, date, platform, qid, flag string, limit int) map[string]any {
	if limit <= 0 {
		limit = 300
	}
	ctx := context.Background()
	st := store.MustDefault()
	rows := make([]map[string]any, 0)
	dateSet := make(map[string]bool)
	platSet := make(map[string]bool)
	for _, stem := range SampleDates(slug) {
		dayRows, _ := st.Samples().ListSamplesByDate(ctx, slug, stem)
		for _, r := range dayRows {
			d := geolib.Str(r, "date")
			if d == "" {
				d = stem
			}
			dateSet[d] = true
			p := geolib.Str(r, "platform")
			if p != "" {
				platSet[p] = true
			}
			if date != "" && d != date {
				continue
			}
			if platform != "" && p != platform {
				continue
			}
			if qid != "" && geolib.Str(r, "question_id") != qid {
				continue
			}
			if flag == "review" && !geolib.BoolVal(r, "needs_review") {
				continue
			}
			if flag == "edited" && !geolib.BoolVal(r, "manual_override") {
				continue
			}
			a := geolib.MapVal(r, "analysis")
			chars := geolib.IntVal(a, "answer_chars")
			if chars == 0 {
				chars = utf8.RuneCountInString(geolib.Str(r, "answer"))
			}
			cits, _ := r["citations"].([]any)
			rows = append(rows, map[string]any{
				"key":              SampleKey(r),
				"date":             d,
				"ts":               r["ts"],
				"platform":         p,
				"platform_name":    r["platform_name"],
				"market":           r["market"],
				"terminal":         r["terminal"],
				"sample_mode":      r["sample_mode"],
				"evidence_level":   r["evidence_level"],
				"session_mode":     r["session_mode"],
				"session_label":    r["session_label"],
				"question_id":      r["question_id"],
				"question":         r["question"],
				"ok":               r["ok"],
				"answer_chars":     chars,
				"brand_mentioned":  a["brand_mentioned"],
				"brand_rank":       a["brand_rank"],
				"competitors":      geolib.SliceStr(a["competitors_mentioned"]),
				"cited_domains":    geolib.SliceStr(a["cited_domains"]),
				"own_domain_cited": a["own_domain_cited"],
				"citations":        len(cits),
				"needs_review":     geolib.BoolVal(r, "needs_review"),
				"negative_cues":    geolib.SliceStr(a["negative_cues"]),
				"manual_override":  geolib.BoolVal(r, "manual_override"),
				"review_note":      geolib.Str(r, "review_note"),
			})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		di, dj := geolib.Str(rows[i], "date"), geolib.Str(rows[j], "date")
		if di != dj {
			return di > dj
		}
		pi, pj := geolib.Str(rows[i], "platform"), geolib.Str(rows[j], "platform")
		if pi != pj {
			return pi > pj
		}
		return geolib.Str(rows[i], "question_id") > geolib.Str(rows[j], "question_id")
	})
	total := len(rows)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	dates := make([]string, 0, len(dateSet))
	for d := range dateSet {
		dates = append(dates, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	plats := make([]string, 0, len(platSet))
	for p := range platSet {
		plats = append(plats, p)
	}
	sort.Strings(plats)
	return map[string]any{"rows": rows, "total": total, "dates": dates, "platforms": plats}
}

func GetSample(slug, key string) map[string]any {
	_, row, found, _ := store.MustDefault().Samples().FindByKey(context.Background(), slug, key)
	if !found {
		return nil
	}
	return row
}

var patchableFields = map[string]bool{
	"brand_mentioned": true, "brand_rank": true, "competitors_mentioned": true,
}

func PatchSample(slug, key string, patch map[string]any) map[string]any {
	var targetDate string
	var metrics map[string]any
	found := false
	_ = geolib.ProjectLock(slug, func() error {
		ctx := context.Background()
		st := store.MustDefault()
		cfg := geolib.LoadConfig(slug)
		td, ok, err := st.Samples().UpdateByKey(ctx, slug, key, func(r map[string]any) bool {
			if geolib.BoolVal(patch, "delete") {
				return true
			}
			a := geolib.MapVal(r, "analysis")
			if a == nil {
				a = map[string]any{}
				r["analysis"] = a
			}
			for k := range patchableFields {
				if v, exists := patch[k]; exists {
					a[k] = v
					r["manual_override"] = true
				}
			}
			if v, exists := patch["evidence_level"]; exists {
				ev := []rune(fmt.Sprintf("%v", v))
				if len(ev) > 32 {
					ev = ev[:32]
				}
				r["evidence_level"] = string(ev)
				r["manual_override"] = true
			}
			if v, exists := patch["review_note"]; exists {
				rn := []rune(fmt.Sprintf("%v", v))
				if len(rn) > 500 {
					rn = rn[:500]
				}
				r["review_note"] = string(rn)
			}
			if v, exists := patch["needs_review"]; exists {
				b, _ := v.(bool)
				r["needs_review"] = b
			}
			r["reviewed_at"] = geolib.NowISO()
			return false
		})
		if err != nil || !ok {
			return nil
		}
		found = true
		targetDate = td
		metrics = RecomputeMetrics(slug, cfg, targetDate)
		return nil
	})
	if !found {
		return map[string]any{"ok": false, "error": "找不到该样本"}
	}
	return map[string]any{"ok": true, "date": targetDate, "sample_count": geolib.IntVal(metrics, "sample_count")}
}

func RecomputeMetrics(slug string, cfg map[string]any, date string) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	storedRows, _ := st.Samples().ListSamplesByDate(ctx, slug, date)
	var rows []map[string]any
	for _, r := range DedupRows(storedRows) {
		if geolib.BoolVal(r, "ok") {
			rows = append(rows, r)
		}
	}
	qs, _ := cfg["questions"].([]any)
	metrics := map[string]any{
		"slug":           slug,
		"date":           date,
		"generated_at":   geolib.NowISO(),
		"question_count": len(qs),
		"sample_count":   len(rows),
		"platforms":      Aggregate(rows, cfg),
	}
	_ = st.Snapshots().UpsertMetrics(ctx, slug, date, metrics)
	return metrics
}

func StoreManualRows(slug string, cfg map[string]any, rows []map[string]any) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	today := geolib.Today()
	_ = st.Samples().AppendSamples(ctx, slug, today, rows)
	combined, _ := st.Samples().ListSamplesByDate(ctx, slug, today)
	var allRows []map[string]any
	for _, r := range DedupRows(combined) {
		if geolib.BoolVal(r, "ok") {
			allRows = append(allRows, r)
		}
	}
	qs, _ := cfg["questions"].([]any)
	metrics := map[string]any{
		"slug":           slug,
		"date":           today,
		"generated_at":   geolib.NowISO(),
		"question_count": len(qs),
		"sample_count":   len(allRows),
		"platforms":      Aggregate(allRows, cfg),
	}
	_ = st.Snapshots().UpsertMetrics(ctx, slug, today, metrics)
	ConfirmCompetitors(slug, allRows)
	return metrics
}

var SessionModes = map[string][2]string{
	"sandbox":       {"一次性沙箱（无历史无 Cookie，未登录）", "A_人工真实样本"},
	"incognito":     {"无痕未登录", "A_人工真实样本"},
	"clean_profile": {"专用采样 Profile（已登录，无自查历史）", "A_人工真实样本"},
	"personal":      {"个人日常账号（含个性化，仅供参考）", "D_待复核"},
}

func CollectImport(slug string, records []map[string]any) map[string]any {
	cfg := geolib.LoadConfig(slug)
	qmap := make(map[string]string)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, it := range qs {
			if q, ok := it.(map[string]any); ok {
				qmap[geolib.Str(q, "id")] = geolib.Str(q, "text")
			}
		}
	}
	var rows []map[string]any
	today := geolib.Today()
	for _, r := range records {
		plat := strings.TrimSpace(geolib.Str(r, "platform"))
		answer := strings.TrimSpace(geolib.Str(r, "answer"))
		_, isProv := Providers[plat]
		_, isMan := ManualOnly[plat]
		if (!isProv && !isMan) || answer == "" {
			continue
		}
		var cites []map[string]string
		if rawCits, ok := r["citations"].([]any); ok {
			for _, cc := range rawCits {
				if len(cites) >= 30 {
					break
				}
				if c, ok := cc.(map[string]any); ok {
					if u := geolib.Str(c, "url"); u != "" {
						ur := []rune(u)
						if len(ur) > 500 {
							ur = ur[:500]
						}
						tr := []rune(geolib.Str(c, "title"))
						if len(tr) > 200 {
							tr = tr[:200]
						}
						cites = append(cites, map[string]string{"url": string(ur), "title": string(tr)})
					}
				}
			}
		}
		if cites == nil {
			cites = []map[string]string{}
		}
		sm := geolib.Str(r, "session_mode")
		if _, ok := SessionModes[sm]; !ok {
			sm = "incognito"
		}
		qid := truncateRunes(geolib.Str(r, "question_id"), 32)
		qtxt := qmap[qid]
		if qtxt == "" {
			qtxt = truncateRunes(geolib.Str(r, "question"), 500)
		}
		ansTrunc := truncateRunes(answer, 20000)
		analysis := AnalyzeAnswer(ansTrunc, cfg, cites)
		rec := map[string]any{
			"date":           today,
			"ts":             geolib.NowISO(),
			"platform":       plat,
			"platform_name":  LabelOf(plat),
			"market":         MarketOf(plat),
			"terminal":       "web",
			"sample_mode":    "extension",
			"session_mode":   sm,
			"session_label":  SessionModes[sm][0],
			"evidence_level": SessionModes[sm][1],
			"search_enabled": true,
			"question_id":       qid,
			"question":          qtxt,
			"round":             1,
			"brand_in_question": BrandInQuestion(qtxt, cfg),
			"ok":                true,
			"error":             nil,
			"answer":            ansTrunc,
			"citations":         cites,
			"page_url":          truncateRunes(geolib.Str(r, "page_url"), 500),
			"analysis":          analysis,
			"needs_review":      geolib.BoolVal(analysis, "needs_review") || sm == "personal",
		}
		rows = append(rows, rec)
	}
	if len(rows) == 0 {
		return map[string]any{"ok": false, "imported": 0, "error": "没有可导入的样本（平台码未知或答案为空）"}
	}
	metrics := StoreManualRows(slug, cfg, rows)
	geolib.Info(fmt.Sprintf("插件回传导入 %d 条样本", len(rows)))
	return map[string]any{"ok": true, "imported": len(rows), "sample_count": geolib.IntVal(metrics, "sample_count")}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}
