package verify

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kanadeblisst00/geolook/internal/audit"
	"github.com/kanadeblisst00/geolook/internal/crawl"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/tasks"
)

var reReportStem = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})(?:-(\d{6}))?`)

func ReportKey(path string) (string, string) {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	m := reReportStem.FindStringSubmatch(stem)
	if len(m) == 0 {
		return "", stem
	}
	sub := m[2]
	if sub == "" {
		sub = "000000"
	}
	return m[1], sub
}

func SortVerifyFiles(files []string) {
	sort.SliceStable(files, func(i, j int) bool {
		d1, t1 := ReportKey(files[i])
		d2, t2 := ReportKey(files[j])
		if d1 != d2 {
			return d1 < d2
		}
		return t1 < t2
	})
}

func pagesByURL(aud map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any)
	if arr, ok := aud["pages"].([]any); ok {
		for _, it := range arr {
			if p, ok := it.(map[string]any); ok {
				out[geolib.Str(p, "url")] = p
			}
		}
	}
	return out
}

func CitedDomains(metrics map[string]any, market string) map[string]int {
	out := make(map[string]int)
	if metrics == nil {
		return out
	}
	for _, raw := range geolib.MapVal(metrics, "platforms") {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		pm := geolib.Str(m, "market")
		if pm == "" {
			pm = "cn"
		}
		if market != "" && pm != market {
			continue
		}
		tcd := geolib.MapVal(m, "top_cited_domains")
		for k := range tcd {
			out[k] += geolib.IntVal(tcd, k)
		}
	}
	return out
}

func MarketAvg(metrics map[string]any, market, field string) *float64 {
	if metrics == nil {
		return nil
	}
	var vals []float64
	for _, raw := range geolib.MapVal(metrics, "platforms") {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		pm := geolib.Str(m, "market")
		if pm == "" {
			pm = "cn"
		}
		if pm == market {
			if v, exists := m[field]; exists && v != nil {
				vals = append(vals, geolib.FloatVal(m, field))
			}
		}
	}
	if len(vals) == 0 {
		return nil
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	avg := sum / float64(len(vals))
	return &avg
}

func boolPtr(b bool) *bool { return &b }

func Check(task map[string]any, aud map[string]any, metrics map[string]any) (*bool, string, map[string]any) {
	acc := geolib.MapVal(task, "acceptance")
	if geolib.Str(acc, "type") != "auto" {
		return nil, "需人工确认", nil
	}
	expr := geolib.Str(acc, "check")
	site := geolib.MapVal(aud, "site")
	if site == nil {
		site = map[string]any{}
	}
	pages := pagesByURL(aud)
	aff := geolib.SliceStr(task["affected"])
	base := len(aff)

	switch {
	case expr == "site.no_ai_bot_block":
		blocked := geolib.SliceStr(site["ai_bots_blocked"])
		if len(blocked) == 0 {
			return boolPtr(true), "robots 未封禁任何 AI 抓取器", nil
		}
		return boolPtr(false), "仍封禁：" + strings.Join(blocked, "、"), nil

	case expr == "site.no_ai_ua_block":
		bad := geolib.SliceStr(site["ai_ua_blocked"])
		probe := geolib.MapVal(site, "ai_ua_probe")
		if len(probe) == 0 && len(bad) == 0 {
			return nil, "本次重抓没有 UA 探测数据（旧版抓取结果），先重跑 crawl", nil
		}
		if len(bad) == 0 {
			return boolPtr(true), "AI 爬虫 UA 探测首页全部放行", nil
		}
		return boolPtr(false), "仍被拒：" + strings.Join(bad, "、"), nil

	case expr == "site.robots_sitemap_declared":
		ok := geolib.BoolVal(site, "robots_sitemap_declared")
		if ok {
			return boolPtr(true), "robots.txt 已声明 Sitemap", nil
		}
		return boolPtr(false), "robots.txt 仍未声明 Sitemap", nil

	case expr == "site.llms_txt_valid":
		if !geolib.BoolVal(site, "has_llms_txt") {
			return boolPtr(false), "llms.txt 缺失", nil
		}
		lch := geolib.MapVal(site, "llms_txt_check")
		if len(lch) == 0 {
			return nil, "本次重抓没有 llms.txt 校验数据（旧版抓取结果），先重跑 crawl", nil
		}
		broken, _ := lch["broken"].([]any)
		rb, _ := lch["robots_blocked"].([]any)
		nbad := len(broken) + len(rb)
		note := fmt.Sprintf("仍有 %d 条失效/被封链接", nbad)
		if nbad == 0 {
			note = fmt.Sprintf("抽样 %d 条链接全部有效", geolib.IntVal(lch, "checked"))
		}
		return boolPtr(nbad == 0), note, map[string]any{"label": "llms.txt 失效链接", "cur": nbad, "target": 0, "op": "lte"}

	case expr == "pages.quotable":
		b := base
		if v, exists := task["baseline_count"]; exists && v != nil {
			b = geolib.IntVal(task, "baseline_count")
		}
		cur := 0
		for _, u := range aff {
			if p := pages[u]; p != nil {
				for _, ic := range geolib.SliceStr(p["issue_codes"]) {
					if ic == "NO_QUOTABLE_PASSAGE" {
						cur++
						break
					}
				}
			}
		}
		tgt := int(float64(b) * 0.5)
		return boolPtr(float64(cur) <= float64(b)*0.5),
			fmt.Sprintf("无可引段落的页面 %d（基线 %d，目标 ≤%d）", cur, b, tgt),
			map[string]any{"label": "无可引段落的页面", "cur": cur, "target": tgt, "op": "lte", "base": b}

	case expr == "pages.no_noindex":
		bad := 0
		for _, u := range aff {
			if p := pages[u]; p != nil {
				for _, ic := range geolib.SliceStr(p["issue_codes"]) {
					if ic == "NOINDEX" || ic == "XROBOTS_NOINDEX" {
						bad++
						break
					}
				}
			}
		}
		return boolPtr(bad == 0), fmt.Sprintf("%d/%d 页已去掉 noindex", base-bad, base),
			map[string]any{"label": "仍带 noindex 的页面", "cur": bad, "target": 0, "op": "lte", "base": base}

	case expr == "site.sitemap_clean":
		v, exists := site["sitemap_noisy_urls"]
		if !exists || v == nil {
			return nil, "本次重抓没有 sitemap 污染统计（旧版抓取结果），先重跑 crawl", nil
		}
		n := geolib.IntVal(site, "sitemap_noisy_urls")
		note := "sitemap 已无低价值 URL"
		if n != 0 {
			note = fmt.Sprintf("仍有 %d 条带参数/搜索/翻页 URL", n)
		}
		return boolPtr(n == 0), note, map[string]any{"label": "sitemap 低价值 URL", "cur": n, "target": 0, "op": "lte"}

	case strings.HasPrefix(expr, "site.hreflang_gte:"):
		tgt, err := strconv.ParseFloat(strings.SplitN(expr, ":", 2)[1], 64)
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		lc := geolib.MapVal(aud, "language_coverage")
		total := geolib.IntVal(lc, "content_pages")
		_, hasH := lc["hreflang_pages"]
		if total == 0 || !hasH {
			return nil, "本次体检没有 hreflang 统计（旧版结果），先重跑 crawl + audit", nil
		}
		hp := geolib.IntVal(lc, "hreflang_pages")
		cur := float64(hp) / float64(total)
		return boolPtr(cur >= tgt),
			fmt.Sprintf("hreflang 覆盖 %d/%d 页（%.0f%% / 目标 %.0f%%）", hp, total, cur*100, tgt*100),
			map[string]any{"label": "hreflang 覆盖率", "cur": geolib.Round(cur, 2), "target": tgt, "op": "gte", "pct": true}

	case expr == "site.has_sitemap":
		ok := geolib.BoolVal(site, "has_sitemap")
		msg := "sitemap 仍缺失"
		if ok {
			msg = fmt.Sprintf("sitemap 已上线（%d 条 URL）", geolib.IntVal(site, "sitemap_url_count"))
		}
		return boolPtr(ok), msg, nil

	case expr == "site.has_llms_txt":
		ok := geolib.BoolVal(site, "has_llms_txt")
		msg := "llms.txt 仍缺失"
		if ok {
			msg = "llms.txt 已上线"
		}
		return boolPtr(ok), msg, nil

	case strings.HasPrefix(expr, "site.avg_score_gte:"):
		tgt, err := strconv.ParseFloat(strings.SplitN(expr, ":", 2)[1], 64)
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		cur := geolib.FloatVal(aud, "avg_score")
		return boolPtr(cur >= tgt), fmt.Sprintf("当前均分 %v / 目标 %v", cur, tgt),
			map[string]any{"label": "站点体检均分", "cur": cur, "target": tgt, "op": "gte"}

	case strings.HasPrefix(expr, "site.en_pages_gte:"):
		tgt, err := strconv.Atoi(strings.SplitN(expr, ":", 2)[1])
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		cur := geolib.IntVal(geolib.MapVal(aud, "language_coverage"), "en_pages")
		return boolPtr(cur >= tgt), fmt.Sprintf("英文有效内容页 %d / 目标 %d", cur, tgt),
			map[string]any{"label": "英文有效内容页", "cur": cur, "target": tgt, "op": "gte"}

	case strings.HasPrefix(expr, "site.lang_balance:"):
		r, err := strconv.ParseFloat(strings.SplitN(expr, ":", 2)[1], 64)
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		lc := geolib.MapVal(aud, "language_coverage")
		en := geolib.IntVal(lc, "en_pages")
		zh := geolib.IntVal(lc, "zh_pages")
		if en == 0 || zh == 0 {
			return boolPtr(false), fmt.Sprintf("中文 %d 页 / 英文 %d 页，仍有一侧为空", zh, en), nil
		}
		maxZE := en
		if zh > maxZE {
			maxZE = zh
		}
		diff := en - zh
		if diff < 0 {
			diff = -diff
		}
		ok := float64(diff) <= float64(maxZE)*r
		return boolPtr(ok), fmt.Sprintf("中文 %d 页 / 英文 %d 页", zh, en),
			map[string]any{"label": "中英页数差比", "cur": geolib.Round(float64(diff)/float64(maxZE), 2), "target": r, "op": "lte"}

	case expr == "pages.static_text":
		bad := 0
		for _, u := range aff {
			pu, _ := url.Parse(u)
			path := ""
			if pu != nil {
				path = pu.Path
			}
			if audit.FuncPage.MatchString(path) {
				continue
			}
			if geolib.IntVal(pages[u], "word_count") < 120 {
				bad++
			}
		}
		return boolPtr(bad == 0), fmt.Sprintf("%d/%d 页已能抓到正文", base-bad, base),
			map[string]any{"label": "抓不到正文的页面", "cur": bad, "target": 0, "op": "lte", "base": base}

	case expr == "pages.has_jsonld":
		bad := 0
		for _, u := range aff {
			if p := pages[u]; p == nil || len(geolib.SliceStr(p["jsonld_types"])) == 0 {
				bad++
			}
		}
		return boolPtr(bad == 0), fmt.Sprintf("%d/%d 页已挂 JSON-LD", base-bad, base),
			map[string]any{"label": "未挂 JSON-LD 的页面", "cur": bad, "target": 0, "op": "lte", "base": base}

	case strings.HasPrefix(expr, "pages.block:"):
		blk := strings.SplitN(expr, ":", 2)[1]
		b := base
		if v, exists := task["baseline_count"]; exists && v != nil {
			b = geolib.IntVal(task, "baseline_count")
		}
		cur := 0
		if arr, ok := aud["pages"].([]any); ok {
			for _, it := range arr {
				p, _ := it.(map[string]any)
				if p == nil {
					continue
				}
				bm := geolib.MapVal(p, "blocks")
				if !geolib.BoolVal(bm, blk) {
					cur++
				}
			}
		}
		tgt := int(float64(b) * 0.5)
		return boolPtr(float64(cur) <= float64(b)*0.5),
			fmt.Sprintf("缺「%s」页面 %d（基线 %d，目标 ≤%d）", blk, cur, b, tgt),
			map[string]any{"label": fmt.Sprintf("缺「%s」块的页面", blk), "cur": cur, "target": tgt, "op": "lte", "base": b}

	case strings.HasPrefix(expr, "pages.wordcount_gte:"):
		n, err := strconv.Atoi(strings.SplitN(expr, ":", 2)[1])
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		b := base
		if v, exists := task["baseline_count"]; exists && v != nil {
			b = geolib.IntVal(task, "baseline_count")
		}
		cur := 0
		if arr, ok := aud["pages"].([]any); ok {
			for _, it := range arr {
				p, _ := it.(map[string]any)
				wc := geolib.IntVal(p, "word_count")
				if wc >= 100 && wc < n {
					cur++
				}
			}
		}
		tgt := int(float64(b) * 0.6)
		return boolPtr(float64(cur) <= float64(b)*0.6),
			fmt.Sprintf("正文 <%d 词的页面 %d（基线 %d，目标 ≤%d）", n, cur, b, tgt),
			map[string]any{"label": fmt.Sprintf("正文不足 %d 词的页面", n), "cur": cur, "target": tgt, "op": "lte", "base": b}

	case strings.HasPrefix(expr, "metrics.mention_rate_gte:"):
		parts := strings.Split(expr, ":")
		if len(parts) != 3 {
			return nil, "检查器出错：参数不足", nil
		}
		mk := parts[1]
		tgt, err := strconv.ParseFloat(parts[2], 64)
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		cur := MarketAvg(metrics, mk, "mention_rate")
		if cur == nil {
			return nil, mk + " 市场本期无采样数据", nil
		}
		return boolPtr(*cur >= tgt),
			fmt.Sprintf("%s 平均提及率 %.1f%% / 目标 %.0f%%", mk, (*cur)*100, tgt*100),
			map[string]any{"label": mk + " 平均提及率", "cur": geolib.Round(*cur, 3), "target": tgt, "op": "gte", "pct": true}

	case strings.HasPrefix(expr, "metrics.own_cite_gte:"):
		parts := strings.Split(expr, ":")
		if len(parts) != 3 {
			return nil, "检查器出错：参数不足", nil
		}
		mk := parts[1]
		tgt, err := strconv.ParseFloat(parts[2], 64)
		if err != nil {
			return nil, "检查器出错：" + err.Error(), nil
		}
		cur := MarketAvg(metrics, mk, "own_domain_cite_rate")
		if cur == nil {
			return nil, mk + " 市场本期无采样数据", nil
		}
		return boolPtr(*cur >= tgt),
			fmt.Sprintf("%s 引用官网率 %.1f%% / 目标 %.0f%%", mk, (*cur)*100, tgt*100),
			map[string]any{"label": mk + " 引用官网率", "cur": geolib.Round(*cur, 3), "target": tgt, "op": "gte", "pct": true}

	case strings.HasPrefix(expr, "external.any:"):
		rawT := strings.SplitN(expr, ":", 2)[1]
		var targets []string
		for _, d := range strings.Split(rawT, ",") {
			d = strings.TrimSpace(d)
			if d != "" {
				targets = append(targets, d)
			}
		}
		doms := CitedDomains(metrics, "")
		var hit []string
		for _, t := range targets {
			for d := range doms {
				if d == t || strings.HasSuffix(d, "."+t) {
					hit = append(hit, t)
					break
				}
			}
		}
		note := fmt.Sprintf("目标域名均未出现在采样引用中（%d 个）", len(targets))
		if len(hit) > 0 {
			note = "已被引用：" + strings.Join(hit, "、")
		}
		return boolPtr(len(hit) > 0), note,
			map[string]any{"label": "目标域名被引用数", "cur": len(hit), "target": 1, "op": "gte", "base": len(targets)}
	}
	return nil, fmt.Sprintf("未知检查器 `%s`", expr), nil
}

func Run(slug string, recrawl bool) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	if recrawl {
		geolib.Info("=== 重抓站点 ===")
		crawl.Run(slug, 0, 0.5)
		geolib.Info("=== 重跑体检 ===")
		audit.Run(slug)
	}

	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		aud = map[string]any{}
	}
	_, metrics, _, _ := st.Snapshots().LatestMetrics(ctx, slug)

	results := make([]map[string]any, 0)
	changed := 0
	var summary any
	_ = geolib.ProjectLock(slug, func() error {
		data := tasks.Load(slug)
		tasksList := tasks.TasksSlice(data)
		if len(tasksList) == 0 {
			geolib.Die("还没有工单，先运行：geolook plan --slug " + slug)
		}
		for _, t := range tasksList {
			ok, note, prog := Check(t, aud, metrics)
			prev := geolib.Str(t, "status")
			if prog != nil {
				prog["at"] = geolib.NowISO()
				if _, exists := t["progress_first"]; !exists || t["progress_first"] == nil {
					cp := make(map[string]any, len(prog))
					for k, v := range prog {
						cp[k] = v
					}
					t["progress_first"] = cp
				}
				t["progress"] = prog
			}
			if ok != nil && *ok && prev != "done" {
				t["status"] = "done"
				t["closed_at"] = geolib.NowISO()
				changed++
			} else if ok != nil && !*ok && prev == "done" {
				t["status"] = "todo"
				t["closed_at"] = nil
				changed++
			}
			resStr := "manual"
			verdict := "待人工"
			if ok != nil {
				if *ok {
					resStr = "pass"
					verdict = "通过"
				} else {
					resStr = "fail"
					verdict = "未达标"
				}
			}
			ev, _ := t["evidence"].([]any)
			ev = append(ev, map[string]any{
				"at":     geolib.NowISO(),
				"check":  geolib.MapVal(t, "acceptance")["check"],
				"result": resStr,
				"note":   note,
			})
			if len(ev) > 6 {
				ev = ev[len(ev)-6:]
			}
			t["evidence"] = ev
			results = append(results, map[string]any{
				"id":             t["id"],
				"title":          t["title"],
				"priority":       t["priority"],
				"market":         t["market"],
				"package":        t["package"],
				"verdict":        verdict,
				"note":           note,
				"was":            prev,
				"now":            t["status"],
				"progress":       prog,
				"progress_first": t["progress_first"],
			})
		}
		data["tasks"] = tasksList
		tasks.Save(slug, data)
		summary = data["summary"]
		return nil
	})

	var mDate any
	if metrics != nil {
		mDate = metrics["date"]
	}
	report := map[string]any{
		"slug":            slug,
		"verified_at":     geolib.NowISO(),
		"audit_avg_score": aud["avg_score"],
		"metrics_date":    mDate,
		"changed":         changed,
		"summary":         summary,
		"results":         results,
	}
	stamp := time.Now().Format("2006-01-02-150405")
	_ = st.Snapshots().SaveVerify(ctx, slug, stamp, report)

	p, f, m := 0, 0, 0
	for _, r := range results {
		switch geolib.Str(r, "verdict") {
		case "通过":
			p++
		case "未达标":
			f++
		default:
			m++
		}
	}
	geolib.Info(fmt.Sprintf("验收：通过 %d / 未达标 %d / 待人工 %d；状态变更 %d 条", p, f, m, changed))
	return report
}
