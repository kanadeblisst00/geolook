package crawl

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"golang.org/x/net/html"
)

var Priority = []string{
	"product", "pricing", "price", "solution", "case", "customer", "doc", "docs",
	"help", "faq", "about", "news", "blog", "guide", "compare", "vs", "feature",
	"产品", "价格", "方案", "案例", "客户", "文档", "帮助", "关于", "新闻", "博客",
}

var (
	reRobotsSitemap = regexp.MustCompile(`(?im)^\s*sitemap:\s*(\S+)`)
	reSitemapLoc    = regexp.MustCompile(`<loc>\s*([^<]+?)\s*</loc>`)
	reLLMSURL       = regexp.MustCompile(`https?://[^\s)\]>\"'` + "`" + `]+`)
	reNoisyURL      = regexp.MustCompile(`(?i)/(search|tag|page/\d+|sessions?)($|/|\?)`)
)

var AIBots = []string{
	"GPTBot", "OAI-SearchBot", "ClaudeBot", "Claude-SearchBot", "PerplexityBot",
	"Bytespider", "Baiduspider", "Sogou web spider", "YisouSpider", "Google-Extended",
}

var AIUAProbesOrder = []string{"GPTBot", "ClaudeBot", "PerplexityBot", "Bytespider"}

var AIUAProbes = map[string]string{
	"GPTBot":        "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.2; +https://openai.com/gptbot",
	"ClaudeBot":     "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; ClaudeBot/1.0; +claudebot@anthropic.com",
	"PerplexityBot": "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; PerplexityBot/1.0; +https://perplexity.ai/perplexitybot",
	"Bytespider":    "Mozilla/5.0 (Linux; Android 5.0) AppleWebKit/537.36 (KHTML, like Gecko) Mobile Safari/537.36 (compatible; Bytespider; spider-feedback@bytedance.com)",
}

func DiscoverSitemap(root string, limits ...int) []string {
	robots := geolib.FetchText(geolib.NormalizeURL(root, "/robots.txt"))
	return DiscoverSitemapWithRobots(root, robots, limits...)
}

func DiscoverSitemapWithRobots(root, robots string, limits ...int) []string {
	limit := 300
	if len(limits) > 0 && limits[0] > 0 {
		limit = limits[0]
	}
	urls := make([]string, 0)
	seenMaps := make(map[string]bool)
	queue := []string{
		geolib.NormalizeURL(root, "/sitemap.xml"),
		geolib.NormalizeURL(root, "/sitemap_index.xml"),
	}
	for _, m := range reRobotsSitemap.FindAllStringSubmatch(robots, -1) {
		queue = append(queue, strings.TrimSpace(m[1]))
	}

	for len(queue) > 0 && len(urls) < limit && len(seenMaps) < 8 {
		sm := queue[0]
		queue = queue[1:]
		if sm == "" || seenMaps[sm] {
			continue
		}
		seenMaps[sm] = true
		xml := geolib.FetchText(sm)
		if xml == "" {
			continue
		}
		matches := reSitemapLoc.FindAllStringSubmatch(xml, -1)
		locs := make([]string, 0, len(matches))
		for _, m := range matches {
			locs = append(locs, m[1])
		}
		if strings.Contains(xml, "<sitemapindex") {
			if len(locs) > 20 {
				locs = locs[:20]
			}
			queue = append(queue, locs...)
		} else {
			urls = append(urls, locs...)
		}
	}
	return urls
}

func DiscoverLinks(root, rawHTML string, limits ...int) []string {
	limit := 200
	if len(limits) > 0 && limits[0] > 0 {
		limit = limits[0]
	}
	doc := geolib.ParseHTML(rawHTML)
	out := make([]string, 0)
	seen := make(map[string]bool)
	for _, a := range geolib.FindAllTags(doc, "a") {
		if !geolib.HasAttr(a, "href") {
			continue
		}
		u := geolib.NormalizeURL(root, geolib.Attr(a, "href"))
		if u != "" && geolib.SameSite(root, u) && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
		if len(out) >= limit {
			break
		}
	}
	return out
}

func Rank(urls []string, root string) []string {
	rp, _ := url.Parse(root)
	rootHost := strings.TrimPrefix(strings.ToLower(rp.Host), "www.")
	rootTrim := strings.TrimRight(root, "/")

	seenOrder := make([]string, 0, len(urls)+1)
	seenMap := make(map[string]string)
	all := make([]string, 0, len(urls)+1)
	all = append(all, root)
	all = append(all, urls...)
	for _, u := range all {
		if !geolib.IsFetchable(u) {
			continue
		}
		k := strings.TrimRight(u, "/")
		if k == "" {
			k = u
		}
		if _, exists := seenMap[k]; !exists {
			seenMap[k] = u
			seenOrder = append(seenOrder, u)
		}
	}

	type rankKey struct {
		isRoot    int
		subdomain int
		hit       int
		depth     int
		length    int
	}
	keyOf := func(u string) rankKey {
		parts, _ := url.Parse(u)
		p := parts.Path
		if p == "" {
			p = "/"
		}
		depth := 0
		for _, seg := range strings.Split(p, "/") {
			if seg != "" {
				depth++
			}
		}
		low := strings.ToLower(u)
		hit := 1
		for _, kw := range Priority {
			if strings.Contains(low, kw) {
				hit = 0
				break
			}
		}
		host := strings.TrimPrefix(strings.ToLower(parts.Host), "www.")
		sub := 1
		if host == rootHost {
			sub = 0
		}
		isRoot := 1
		if strings.TrimRight(u, "/") == rootTrim {
			isRoot = 0
		}
		return rankKey{isRoot: isRoot, subdomain: sub, hit: hit, depth: depth, length: len(u)}
	}

	type rankedURL struct {
		u   string
		key rankKey
	}
	items := make([]rankedURL, len(seenOrder))
	for i, u := range seenOrder {
		items[i] = rankedURL{u: u, key: keyOf(u)}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a := items[i].key
		b := items[j].key
		if a.isRoot != b.isRoot {
			return a.isRoot < b.isRoot
		}
		if a.subdomain != b.subdomain {
			return a.subdomain < b.subdomain
		}
		if a.hit != b.hit {
			return a.hit < b.hit
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		return a.length < b.length
	})
	for i, it := range items {
		seenOrder[i] = it.u
	}
	return seenOrder
}

func hasRelToken(n *html.Node, token string) bool {
	rel := strings.ToLower(geolib.Attr(n, "rel"))
	if rel == "" {
		return false
	}
	for _, f := range strings.Fields(rel) {
		if f == token {
			return true
		}
	}
	return false
}

func AnalyzePage(u string, res geolib.FetchResult) map[string]any {
	doc := geolib.ParseHTML(res.HTML)
	text := geolib.MainText(doc)
	blocks := geolib.JSONLD(doc)

	h1 := make([]string, 0)
	h2 := make([]string, 0)
	h3Count := 0
	paraCount := 0
	liCount := 0
	tableCount := 0
	imgCount := 0
	hreflangCount := 0
	canonicalHref := ""
	descContent := ""
	robotsContent := ""
	ext := 0
	title := ""
	foundTitle := false
	htmlLang := ""
	foundHTML := false

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "html":
				if !foundHTML {
					foundHTML = true
					htmlLang = geolib.Attr(n, "lang")
				}
			case "title":
				if !foundTitle {
					foundTitle = true
					title = geolib.GetText(n, " ", true)
				}
			case "h1":
				h1 = append(h1, geolib.GetText(n, " ", true))
			case "h2":
				h2 = append(h2, geolib.GetText(n, " ", true))
			case "h3":
				h3Count++
			case "p":
				if strings.TrimSpace(geolib.GetText(n, "", false)) != "" {
					paraCount++
				}
			case "li":
				liCount++
			case "table":
				tableCount++
			case "img":
				imgCount++
			case "link":
				if hasRelToken(n, "alternate") && geolib.HasAttr(n, "hreflang") {
					hreflangCount++
				}
				if canonicalHref == "" && hasRelToken(n, "canonical") {
					canonicalHref = geolib.Attr(n, "href")
				}
			case "meta":
				name := geolib.Attr(n, "name")
				if descContent == "" && name == "description" {
					descContent = geolib.Attr(n, "content")
				}
				if robotsContent == "" && name == "robots" {
					robotsContent = geolib.Attr(n, "content")
				}
			case "a":
				if geolib.HasAttr(n, "href") {
					nu := geolib.NormalizeURL(u, geolib.Attr(n, "href"))
					if nu != "" && strings.HasPrefix(nu, "http") && !geolib.SameSite(u, nu) {
						ext++
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	var errVal any
	if res.Error != nil {
		errVal = *res.Error
	}

	textRunes := []rune(text)
	if len(textRunes) > 20000 {
		text = string(textRunes[:20000])
	}

	return map[string]any{
		"url":              u,
		"final_url":        res.FinalURL,
		"status":           res.Status,
		"ua_fallback":      res.UAFallback,
		"error":            errVal,
		"title":            title,
		"meta_description": descContent,
		"meta_robots":      robotsContent,
		"x_robots_tag":     res.XRobotsTag,
		"hreflang_count":   hreflangCount,
		"canonical":        canonicalHref,
		"lang":             htmlLang,
		"h1":               h1,
		"h2":               h2,
		"h3_count":         h3Count,
		"para_count":       paraCount,
		"li_count":         liCount,
		"table_count":      tableCount,
		"img_count":        imgCount,
		"external_links":   ext,
		"jsonld_types":     geolib.JSONLDTypes(blocks),
		"jsonld_raw":       blocks,
		"word_count":       geolib.WordCount(text),
		"language":         geolib.PageLanguage(text, htmlLang),
		"cjk_ratio":        geolib.CJKRatio(text),
		"text":             text,
		"fetched_at":       geolib.NowISO(),
	}
}

func CheckRobots(robotsTxt string, samplePaths []string) ([]string, []map[string]any) {
	groups := geolib.RobotsParse(robotsTxt)
	blocked := make([]string, 0)
	partial := make([]map[string]any, 0)
	for _, bot := range AIBots {
		okRoot, _ := geolib.RobotsDecision(groups, bot, "/")
		if !okRoot {
			blocked = append(blocked, bot)
			continue
		}
		type badItem struct {
			path string
			rule string
		}
		var bad []badItem
		for _, p := range samplePaths {
			ok, r := geolib.RobotsDecision(groups, bot, p)
			if !ok {
				bad = append(bad, badItem{path: p, rule: r})
			}
		}
		if len(bad) > 0 {
			paths := make([]string, 0, 3)
			for i := 0; i < len(bad) && i < 3; i++ {
				paths = append(paths, bad[i].path)
			}
			var ruleVal any
			if bad[0].rule != "" {
				ruleVal = bad[0].rule
			}
			partial = append(partial, map[string]any{
				"bot":     bot,
				"rule":    ruleVal,
				"paths":   paths,
				"count":   len(bad),
				"sampled": len(samplePaths),
			})
		}
	}
	return blocked, partial
}

func ProbeAIUA(root string, home geolib.FetchResult, robotsTxt string, delay float64) (map[string]int, []string) {
	probe := make(map[string]int)
	uaBlocked := make([]string, 0)
	if home.Status != 200 {
		return probe, uaBlocked
	}
	groups := geolib.RobotsParse(robotsTxt)
	for _, bot := range AIUAProbesOrder {
		ua := AIUAProbes[bot]
		if ok, _ := geolib.RobotsDecision(groups, bot, "/"); !ok {
			continue
		}
		res := geolib.Fetch(root, 10, 0, ua)
		probe[bot] = res.Status
		switch res.Status {
		case 401, 403, 406, 429, 451, 503:
			uaBlocked = append(uaBlocked, bot)
		}
		geolib.SleepFunc(time.Duration(delay * float64(time.Second)))
	}
	return probe, uaBlocked
}

func CheckLLMSTxt(root, llmsTxt, robotsTxt string) map[string]any {
	if llmsTxt == "" {
		return nil
	}
	urls := make([]string, 0)
	seen := make(map[string]bool)
	for _, u := range reLLMSURL.FindAllString(llmsTxt, -1) {
		u = strings.TrimRight(u, ".,;:")
		if geolib.SameSite(root, u) && geolib.IsFetchable(u) && !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	groups := geolib.RobotsParse(robotsTxt)
	broken := make([]map[string]any, 0)
	robotsBlocked := make([]map[string]any, 0)
	sample := urls
	if len(sample) > 6 {
		sample = sample[:6]
	}
	for _, u := range sample {
		pu, _ := url.Parse(u)
		p := "/"
		if pu != nil && pu.Path != "" {
			p = pu.Path
		}
		denied := make([]string, 0)
		for _, b := range []string{"GPTBot", "ClaudeBot", "PerplexityBot"} {
			if ok, _ := geolib.RobotsDecision(groups, b, p); !ok {
				denied = append(denied, b)
			}
		}
		if len(denied) > 0 {
			robotsBlocked = append(robotsBlocked, map[string]any{"url": u, "bots": denied})
		}
		res := geolib.Fetch(u, 10, 0, "")
		if res.Status != 200 {
			broken = append(broken, map[string]any{"url": u, "status": res.Status})
		}
		geolib.SleepFunc(300 * time.Millisecond)
	}
	return map[string]any{
		"total_links":    len(urls),
		"checked":        len(sample),
		"broken":         broken,
		"robots_blocked": robotsBlocked,
	}
}

func CrawlFailureHint(pages []map[string]any) string {
	statuses := make(map[int]int)
	var statusOrder []int
	errors := make(map[string]int)
	sampleErr := ""

	for _, p := range pages {
		st := geolib.IntVal(p, "status")
		if _, exists := statuses[st]; !exists {
			statusOrder = append(statusOrder, st)
		}
		statuses[st]++
		errStr := geolib.Str(p, "error")
		if errStr != "" {
			if sampleErr == "" {
				sampleErr = errStr
			}
			head := strings.TrimSpace(strings.SplitN(errStr, ":", 2)[0])
			errors[head]++
		}
	}
	sort.SliceStable(statusOrder, func(i, j int) bool {
		return statuses[statusOrder[i]] > statuses[statusOrder[j]]
	})
	distParts := make([]string, 0, len(statusOrder))
	for _, s := range statusOrder {
		label := "未连通"
		if s != 0 {
			label = fmt.Sprintf("HTTP %d", s)
		}
		distParts = append(distParts, fmt.Sprintf("%s×%d", label, statuses[s]))
	}
	lines := []string{"状态分布：" + strings.Join(distParts, "、")}
	if sampleErr != "" {
		r := []rune(sampleErr)
		if len(r) > 120 {
			sampleErr = string(r[:120])
		}
		lines = append(lines, "错误样例："+sampleErr)
	}
	n := float64(len(pages))
	if float64(statuses[403]+statuses[406]) >= n*0.8 {
		lines = append(lines, "→ 浏览器能打开但脚本被拦，典型是 WAF/CDN 拦截（Cloudflare Bot "+
			"Fight、宝塔/安全狗防火墙等）。把抓取机 IP 加白名单，或临时放行工具 UA。"+
			"注意：这套规则很可能同样拦住 AI 引擎的抓取器——这本身就是要修的 GEO 问题")
	} else if errors["SSLError"] > 0 {
		lines = append(lines, "→ TLS 证书链问题：浏览器会自动补中间证书，客户端不会。"+
			"用 https://www.ssllabs.com/ssltest/ 检查并补齐中间证书（Chain issues）")
	} else if errors["ConnectionError"] > 0 || errors["ConnectTimeout"] > 0 || errors["ReadTimeout"] > 0 {
		lines = append(lines, "→ 网络层不通：确认抓取机能解析该域名（DNS）、目标站是否只对特定地区开放、"+
			"防火墙是否放行出站 443")
	} else if float64(statuses[401]+statuses[302]) >= n*0.8 {
		lines = append(lines, "→ 站点要求登录/跳转：AI 抓取器同样进不去，需要提供可公开访问的页面")
	}
	return strings.Join(lines, "\n")
}

func CheckCrawlHealth(pages []map[string]any) {
	if len(pages) == 0 {
		return
	}
	ok := 0
	for _, p := range pages {
		if geolib.IntVal(p, "status") == 200 {
			ok++
		}
	}
	if ok == 0 {
		geolib.Die("抓取失败：没有页面返回 200。\n" + CrawlFailureHint(pages))
	}
	if len(pages) >= 5 && float64(ok)/float64(len(pages)) < 0.2 {
		geolib.Die(fmt.Sprintf("抓取失败：仅 %d/%d 页可访问（<20%%）。\n%s", ok, len(pages), CrawlFailureHint(pages)))
	}
}

func Run(slug string, maxPages int, delay float64) map[string]any {
	if delay <= 0 {
		delay = 0.5
	}
	cfg := geolib.LoadConfig(slug)
	if !geolib.HasSite(cfg) {
		geolib.Info("无自有网站项目：跳过抓取（采样、竞品、阵地、内容、验收不受影响）")
		return map[string]any{"slug": slug, "no_site": true, "pages_crawled": 0, "pages_ok": 0}
	}
	brand := geolib.MapVal(cfg, "brand")
	root := strings.TrimRight(geolib.Str(brand, "site"), "/")
	pagesCfg := geolib.MapVal(cfg, "pages")
	limit := maxPages
	if limit <= 0 {
		limit = geolib.IntVal(pagesCfg, "max")
		if limit <= 0 {
			limit = 25
		}
	}
	outdir := filepath.Join(geolib.ProjectDir(slug), "evidence")
	htmlDir := filepath.Join(outdir, "html")
	_ = os.MkdirAll(htmlDir, 0o755)

	geolib.Info(fmt.Sprintf("抓取 %s（上限 %d 页）", root, limit))

	robotsTxt := geolib.FetchText(geolib.NormalizeURL(root, "/robots.txt"))
	llmsTxt := geolib.FetchText(geolib.NormalizeURL(root, "/llms.txt"))
	sitemapURLs := DiscoverSitemapWithRobots(root, robotsTxt)

	home := geolib.Fetch(root, 12, 1, "")
	var linkURLs []string
	if home.HTML != "" {
		linkURLs = DiscoverLinks(root, home.HTML)
	}
	var seeds []string
	if pagesCfg != nil {
		for _, s := range geolib.SliceStr(pagesCfg["seed"]) {
			if s != "" {
				seeds = append(seeds, s)
			}
		}
	}
	all := make([]string, 0, len(seeds)+len(sitemapURLs)+len(linkURLs))
	all = append(all, seeds...)
	all = append(all, sitemapURLs...)
	all = append(all, linkURLs...)
	candidates := Rank(all, root)
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	crawlOne := func(i int, u string) map[string]any {
		var res geolib.FetchResult
		if strings.TrimRight(u, "/") == root {
			res = home
		} else {
			res = geolib.Fetch(u, 12, 1, "")
		}
		if res.Status != 0 && res.HTML != "" {
			_ = os.WriteFile(filepath.Join(htmlDir, fmt.Sprintf("%03d.html", i)), []byte(res.HTML), 0o644)
		}
		page := AnalyzePage(u, res)
		page["snapshot"] = fmt.Sprintf("evidence/html/%03d.html", i)
		return page
	}

	type idxURL struct {
		idx int
		u   string
	}
	var hostOrder []string
	groups := make(map[string][]idxURL)
	for idx, u := range candidates {
		i := idx + 1
		pu, _ := url.Parse(u)
		host := ""
		if pu != nil {
			host = strings.ToLower(pu.Host)
		}
		if _, ok := groups[host]; !ok {
			hostOrder = append(hostOrder, host)
		}
		groups[host] = append(groups[host], idxURL{idx: i, u: u})
	}

	pagesByIdx := make(map[int]map[string]any, len(candidates))
	var mu sync.Mutex
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for _, host := range hostOrder {
		items := groups[host]
		wg.Add(1)
		go func(items []idxURL) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			for _, it := range items {
				page := crawlOne(it.idx, it.u)
				mu.Lock()
				pagesByIdx[it.idx] = page
				mu.Unlock()
				geolib.Info(fmt.Sprintf("  [%d/%d] %d %s", it.idx, len(candidates), geolib.IntVal(page, "status"), it.u))
				geolib.SleepFunc(time.Duration(delay * float64(time.Second)))
			}
		}(items)
	}
	wg.Wait()

	pages := make([]map[string]any, 0, len(candidates))
	for i := 1; i <= len(candidates); i++ {
		if p, ok := pagesByIdx[i]; ok {
			pages = append(pages, p)
		}
	}

	sampleLimit := 12
	if len(candidates) < sampleLimit {
		sampleLimit = len(candidates)
	}
	samplePaths := make([]string, 0, sampleLimit)
	for _, u := range candidates[:sampleLimit] {
		pu, _ := url.Parse(u)
		p := "/"
		if pu != nil && pu.Path != "" {
			p = pu.Path
		}
		samplePaths = append(samplePaths, p)
	}

	blocked, partial := CheckRobots(robotsTxt, samplePaths)
	uaProbe, uaBlocked := ProbeAIUA(root, home, robotsTxt, delay)
	llmsCheck := CheckLLMSTxt(root, llmsTxt, robotsTxt)

	noisy := make([]string, 0)
	for _, u := range sitemapURLs {
		if strings.Contains(u, "?") || reNoisyURL.MatchString(u) {
			noisy = append(noisy, u)
		}
	}
	var noisyEx any
	if len(noisy) > 0 {
		noisyEx = noisy[0]
	}

	pagesOK := 0
	uaFallbackPages := 0
	for _, p := range pages {
		if geolib.IntVal(p, "status") == 200 {
			pagesOK++
		}
		if geolib.BoolVal(p, "ua_fallback") {
			uaFallbackPages++
		}
	}

	site := map[string]any{
		"slug":                    slug,
		"root":                    root,
		"crawled_at":              geolib.NowISO(),
		"has_robots":              robotsTxt != "",
		"has_llms_txt":            llmsTxt != "",
		"has_sitemap":             len(sitemapURLs) > 0,
		"sitemap_url_count":       len(sitemapURLs),
		"robots_sitemap_declared": reRobotsSitemap.MatchString(robotsTxt),
		"sitemap_noisy_urls":      len(noisy),
		"sitemap_noisy_example":   noisyEx,
		"ai_bots_blocked":         blocked,
		"ai_bots_partial":         partial,
		"ai_ua_probe":             uaProbe,
		"ai_ua_blocked":           uaBlocked,
		"llms_txt_check":          llmsCheck,
		"pages_crawled":           len(pages),
		"pages_ok":                pagesOK,
		"ua_fallback_pages":       uaFallbackPages,
	}
	if uaFallbackPages > 0 {
		geolib.Info(fmt.Sprintf("注意：%d 页是换纯浏览器 UA 才抓到的——WAF 在拦带工具标记的抓取，AI 引擎的爬虫很可能同样被拦，建议加白名单", uaFallbackPages))
	}
	st := store.MustDefault()
	_ = st.States().SetState(context.Background(), slug, store.StateSite, site)
	_ = st.Crawl().ReplacePages(context.Background(), slug, pages)
	geolib.Info(fmt.Sprintf("完成：%d/%d 页可访问 → 数据库 + %s", pagesOK, len(pages), htmlDir))
	CheckCrawlHealth(pages)
	return site
}
