package analytics

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kanadeblisst00/geolook/internal/audit"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var Weights = map[string]int{
	"mention": 30, "cite": 25, "channel": 20, "content": 15, "fact": 10,
}

var WeightKeys = []string{"mention", "cite", "channel", "content", "fact"}

func ownHost(cfg map[string]any) string {
	b := geolib.MapVal(cfg, "brand")
	site := geolib.Str(b, "site")
	pu, err := url.Parse(site)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(pu.Host), "www.")
}

func isOwn(domain, own string) bool {
	if own == "" {
		return false
	}
	d := strings.TrimPrefix(strings.ToLower(domain), "www.")
	return d == own || strings.HasSuffix(d, "."+own)
}

func okRowsFromList(rows []map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range rows {
		if geolib.BoolVal(r, "ok") {
			out = append(out, r)
		}
	}
	return out
}

func unprompted(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if !geolib.BoolVal(r, "brand_in_question") {
			out = append(out, r)
		}
	}
	return out
}

func citeShare(rows []map[string]any, own string) (*float64, int, int) {
	total, mine := 0, 0
	for _, r := range rows {
		a := geolib.MapVal(r, "analysis")
		for _, d := range geolib.SliceStr(a["cited_domains"]) {
			total++
			if isOwn(d, own) {
				mine++
			}
		}
	}
	if total == 0 {
		return nil, mine, total
	}
	v := float64(mine) / float64(total)
	return &v, mine, total
}

func mentionRate(rows []map[string]any) *float64 {
	if len(rows) == 0 {
		return nil
	}
	hits := 0
	for _, r := range rows {
		if geolib.BoolVal(geolib.MapVal(r, "analysis"), "brand_mentioned") {
			hits++
		}
	}
	v := float64(hits) / float64(len(rows))
	return &v
}

func medianInt(vals []int) any {
	if len(vals) == 0 {
		return nil
	}
	cp := append([]int(nil), vals...)
	sort.Ints(cp)
	return cp[len(cp)/2]
}

// ---------------------------------------------------------------- 健康分

func Health(slug string, bp map[string]any, factcheck []map[string]any, rowsLatest []map[string]any) map[string]any {
	return healthWithCfg(geolib.LoadConfig(slug), bp, factcheck, rowsLatest)
}

func healthWithCfg(cfg map[string]any, bp map[string]any, factcheck []map[string]any, rowsLatest []map[string]any) map[string]any {
	own := ownHost(cfg)
	up := unprompted(rowsLatest)
	var citeVal *float64
	if geolib.HasSite(cfg) {
		citeVal, _, _ = citeShare(up, own)
	}
	subs := map[string]*float64{
		"mention": mentionRate(up),
		"cite":    citeVal,
		"channel": nil,
		"content": nil,
		"fact":    nil,
	}
	if bp != nil {
		if cov := geolib.MapVal(bp, "coverage"); cov != nil {
			if ct := geolib.IntVal(cov, "channel_total"); ct > 0 {
				v := float64(geolib.IntVal(cov, "channel_covered")) / float64(ct)
				subs["channel"] = &v
			}
			if condT := geolib.IntVal(cov, "content_total"); condT > 0 {
				v := float64(geolib.IntVal(cov, "content_done")) / float64(condT)
				subs["content"] = &v
			}
		}
	}
	checkedCount, okCount := 0, 0
	for _, f := range factcheck {
		st := geolib.Str(f, "state")
		if st == "一致" || st == "被说错" || st == "缺失" {
			checkedCount++
			if st == "一致" {
				okCount++
			}
		}
	}
	if checkedCount > 0 {
		v := float64(okCount) / float64(checkedCount)
		subs["fact"] = &v
	}

	wsum := 0.0
	weighted := 0.0
	measured := make([]string, 0)
	subsOut := make(map[string]any, len(WeightKeys))
	for _, k := range WeightKeys {
		v := subs[k]
		if v != nil {
			w := float64(Weights[k])
			wsum += w
			weighted += w * (*v)
			measured = append(measured, k)
			subsOut[k] = geolib.Round(*v, 3)
		} else {
			subsOut[k] = nil
		}
	}
	var scoreOut any
	if wsum > 0 {
		scoreOut = geolib.Round(weighted/wsum*100.0, 1)
	}
	return map[string]any{
		"score":    scoreOut,
		"subs":     subsOut,
		"weights":  Weights,
		"measured": measured,
	}
}

// ---------------------------------------------------------------- 各引擎

func Verdict(m *float64, ownCited bool, peers []*float64) string {
	if m == nil {
		return "本期无样本"
	}
	if *m == 0 {
		return "完全不可见——先看该引擎偏好的阵地缺什么"
	}
	vals := []float64{*m}
	uniq := map[float64]bool{*m: true}
	maxV := *m
	for _, p := range peers {
		if p != nil {
			vals = append(vals, *p)
			uniq[*p] = true
			if *p > maxV {
				maxV = *p
			}
		}
	}
	var rel string
	if len(vals) < 2 || len(uniq) < 2 {
		rel = "样本不足，不下结论"
	} else if *m >= maxV {
		rel = "表现最好的引擎，值得优先加固"
	} else if *m >= 0.05 {
		rel = "有存在感但不稳定"
	} else {
		rel = "偶发提及，尚未进入候选集"
	}
	if !ownCited {
		return rel + "；从未引用你的域名"
	}
	return rel
}

func BrandDist(rows []map[string]any) []map[string]any {
	n := len(rows)
	if n == 0 {
		return []map[string]any{}
	}
	var order []string
	cnt := make(map[string]int)
	for _, r := range rows {
		a := geolib.MapVal(r, "analysis")
		for _, name := range geolib.SliceStr(a["candidates"]) {
			if _, ok := cnt[name]; !ok {
				order = append(order, name)
			}
			cnt[name]++
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		return cnt[order[i]] > cnt[order[j]]
	})
	out := make([]map[string]any, 0, len(order))
	for _, k := range order {
		out = append(out, map[string]any{
			"name": k,
			"hits": cnt[k],
			"rate": geolib.Round(float64(cnt[k])/float64(n), 3),
		})
	}
	return out
}

func Engines(slug string, rowsLatest []map[string]any, metrics map[string]any) []map[string]any {
	return enginesWithCfg(geolib.LoadConfig(slug), rowsLatest, metrics)
}

func enginesWithCfg(cfg map[string]any, rowsLatest []map[string]any, metrics map[string]any) []map[string]any {
	own := ownHost(cfg)
	var platOrder []string
	by := make(map[string][]map[string]any)
	for _, r := range rowsLatest {
		p := geolib.Str(r, "platform")
		if _, ok := by[p]; !ok {
			platOrder = append(platOrder, p)
		}
		by[p] = append(by[p], r)
	}
	mkt := make(map[string]string, len(platOrder))
	ment := make(map[string]*float64, len(platOrder))
	for _, p := range platOrder {
		rs := by[p]
		m := geolib.Str(rs[0], "market")
		if m == "" {
			m = "cn"
		}
		mkt[p] = m
		ment[p] = mentionRate(unprompted(rs))
	}

	b := geolib.MapVal(cfg, "brand")
	brandNames := []string{geolib.Str(b, "name")}
	if b != nil {
		brandNames = append(brandNames, geolib.SliceStr(b["aliases"])...)
	}

	platsMeta := geolib.MapVal(metrics, "platforms")
	out := make([]map[string]any, 0, len(platOrder))
	for _, plat := range platOrder {
		rs := by[plat]
		up := unprompted(rs)
		m := ment[plat]
		var ranks []int
		negN := 0
		for _, r := range up {
			a := geolib.MapVal(r, "analysis")
			if geolib.BoolVal(a, "brand_mentioned") {
				if rk := geolib.IntVal(a, "brand_rank"); rk > 0 {
					ranks = append(ranks, rk)
				}
			}
			if len(geolib.SliceStr(a["negative_cues"])) > 0 {
				negN++
			}
		}
		share, mine, total := citeShare(up, own)
		meta := geolib.MapVal(platsMeta, plat)
		label := geolib.Str(meta, "label")
		if label == "" {
			label = plat
		}

		var ex map[string]any
		for _, r := range up {
			if geolib.BoolVal(geolib.MapVal(r, "analysis"), "brand_mentioned") {
				ex = r
				break
			}
		}
		if ex == nil && len(up) > 0 {
			ex = up[0]
		} else if ex == nil && len(rs) > 0 {
			ex = rs[0]
		}
		var example any
		if ex != nil {
			ans := geolib.Str(ex, "answer")
			ansLow := strings.ToLower(ans)
			minByte := -1
			matchedName := ""
			for _, n := range brandNames {
				if n == "" {
					continue
				}
				nl := strings.ToLower(n)
				if idx := strings.Index(ansLow, nl); idx >= 0 {
					if minByte == -1 || idx < minByte {
						minByte = idx
						matchedName = n
					}
				}
			}
			ansRunes := []rune(ans)
			runePos := -1
			brandLen := 0
			if minByte >= 0 {
				runePos = utf8.RuneCountInString(ansLow[:minByte])
				if runePos > len(ansRunes) {
					runePos = len(ansRunes)
				}
				brandLen = utf8.RuneCountInString(matchedName)
			}
			lo := 0
			if runePos >= 0 && runePos-120 > 0 {
				lo = runePos - 120
			}
			hi := lo + 320
			if hi > len(ansRunes) {
				hi = len(ansRunes)
			}
			brandPos := -1
			if runePos >= 0 {
				brandPos = runePos - lo
			}
			exA := geolib.MapVal(ex, "analysis")
			example = map[string]any{
				"question":      geolib.Str(ex, "question"),
				"date":          geolib.Str(ex, "date"),
				"excerpt":       string(ansRunes[lo:hi]),
				"brand_pos":     brandPos,
				"brand_len":     brandLen,
				"mentioned":     geolib.BoolVal(exA, "brand_mentioned"),
				"rank":          exA["brand_rank"],
				"n_cites":       len(geolib.SliceStr(exA["cited_domains"])),
				"own_cited":     geolib.BoolVal(exA, "own_domain_cited"),
				"negative_cues": geolib.SliceStr(exA["negative_cues"]),
			}
		}

		var lat []int
		searched := false
		ownCitedAny := false
		for _, r := range rs {
			if ms := geolib.IntVal(r, "elapsed_ms"); ms > 0 {
				lat = append(lat, ms)
			}
			if geolib.BoolVal(r, "search_enabled") {
				searched = true
			}
			if geolib.BoolVal(geolib.MapVal(r, "analysis"), "own_domain_cited") {
				ownCitedAny = true
			}
		}
		sort.Ints(lat)
		var avgMs any
		if len(lat) > 0 {
			avgMs = lat[len(lat)/2]
		}

		var peers []*float64
		for _, p := range platOrder {
			if p != plat && mkt[p] == mkt[plat] {
				peers = append(peers, ment[p])
			}
		}

		var mentionOut, shareOut any
		if m != nil {
			mentionOut = geolib.Round(*m, 3)
		}
		if share != nil {
			shareOut = geolib.Round(*share, 3)
		}

		topSources := topDomainKeys(geolib.MapVal(meta, "top_cited_domains"), 4)
		bd := BrandDist(up)
		if len(bd) > 8 {
			bd = bd[:8]
		}

		out = append(out, map[string]any{
			"platform":    plat,
			"label":       label,
			"market":      mkt[plat],
			"searched":    searched,
			"samples":     len(up),
			"mention":     mentionOut,
			"pos_median":  medianInt(ranks),
			"cite_share":  shareOut,
			"cite_counts": []int{mine, total},
			"top_sources": topSources,
			"avg_ms":      avgMs,
			"neg_n":       negN,
			"brand_dist":  bd,
			"verdict":     Verdict(m, ownCitedAny, peers),
			"example":     example,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return geolib.FloatVal(out[i], "mention") > geolib.FloatVal(out[j], "mention")
	})
	return out
}

func topDomainKeys(m map[string]any, limit int) []string {
	if len(m) == 0 {
		return []string{}
	}
	type kv struct {
		k string
		v int
	}
	arr := make([]kv, 0, len(m))
	for k := range m {
		arr = append(arr, kv{k: k, v: geolib.IntVal(m, k)})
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
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, x.k)
	}
	return out
}

// ---------------------------------------------------------------- 竞品

func Competitors(slug string, rowsLatest []map[string]any) map[string]any {
	return competitorsWithCfg(geolib.LoadConfig(slug), rowsLatest)
}

func competitorsWithCfg(cfg map[string]any, rowsLatest []map[string]any) map[string]any {
	compsRaw, _ := cfg["competitors"].([]any)
	up := unprompted(rowsLatest)
	bym := map[string][]map[string]any{
		"cn":     make([]map[string]any, 0),
		"global": make([]map[string]any, 0),
	}
	for _, r := range up {
		mk := geolib.Str(r, "market")
		if mk == "" {
			mk = "cn"
		}
		if mk == "cn" || mk == "global" {
			bym[mk] = append(bym[mk], r)
		}
	}
	compMarkets := func(c map[string]any) []string {
		m := geolib.Str(c, "market")
		if m == "cn" || m == "global" {
			return []string{m}
		}
		return []string{"cn", "global"}
	}

	ownSite := strings.ToLower(geolib.Str(geolib.MapVal(cfg, "brand"), "site"))
	ownHostStr := ""
	if ownSite != "" {
		parts := strings.Split(ownSite, "//")
		last := parts[len(parts)-1]
		host := strings.SplitN(last, "/", 2)[0]
		ownHostStr = strings.TrimPrefix(host, "www.")
	}

	tables := make(map[string][]map[string]any, 2)
	sourceGap := make(map[string][]map[string]any, 2)
	for _, market := range []string{"cn", "global"} {
		rows := bym[market]
		n := len(rows)
		var pOrder []string
		byp := make(map[string][]map[string]any)
		mineDoms := make(map[string]bool)
		for _, r := range rows {
			p := geolib.Str(r, "platform")
			if _, ok := byp[p]; !ok {
				pOrder = append(pOrder, p)
			}
			byp[p] = append(byp[p], r)
			a := geolib.MapVal(r, "analysis")
			if geolib.BoolVal(a, "brand_mentioned") {
				for _, d := range geolib.SliceStr(a["cited_domains"]) {
					mineDoms[d] = true
				}
			}
		}

		var gapOrder []string
		gapCount := make(map[string]int)
		t := make([]map[string]any, 0)
		for _, cc := range compsRaw {
			c, _ := cc.(map[string]any)
			mkts := compMarkets(c)
			inMkt := false
			for _, mm := range mkts {
				if mm == market {
					inMkt = true
					break
				}
			}
			if !inMkt {
				continue
			}
			cname := geolib.Str(c, "name")
			var crows []map[string]any
			for _, r := range rows {
				if containsStr(geolib.SliceStr(geolib.MapVal(r, "analysis")["competitors_mentioned"]), cname) {
					crows = append(crows, r)
				}
			}
			hit := len(crows)
			tops := make([]map[string]any, 0)
			for _, plat := range pOrder {
				rs := byp[plat]
				h := 0
				for _, r := range rs {
					if containsStr(geolib.SliceStr(geolib.MapVal(r, "analysis")["competitors_mentioned"]), cname) {
						h++
					}
				}
				if h > 0 {
					lbl := geolib.Str(rs[0], "platform_name")
					if lbl == "" {
						lbl = plat
					}
					tops = append(tops, map[string]any{
						"platform": plat,
						"label":    lbl,
						"rate":     geolib.Round(float64(h)/float64(len(rs)), 2),
					})
				}
			}
			sort.SliceStable(tops, func(i, j int) bool {
				return geolib.FloatVal(tops[i], "rate") > geolib.FloatVal(tops[j], "rate")
			})
			if len(tops) > 3 {
				tops = tops[:3]
			}

			var domOrder []string
			doms := make(map[string]int)
			for _, r := range crows {
				for _, d := range geolib.SliceStr(geolib.MapVal(r, "analysis")["cited_domains"]) {
					if d != "" && d != ownHostStr {
						if _, ok := doms[d]; !ok {
							domOrder = append(domOrder, d)
						}
						doms[d]++
					}
				}
			}
			for _, d := range domOrder {
				if !mineDoms[d] {
					if _, ok := gapCount[d]; !ok {
						gapOrder = append(gapOrder, d)
					}
					gapCount[d] += doms[d]
				}
			}
			sort.SliceStable(domOrder, func(i, j int) bool {
				return doms[domOrder[i]] > doms[domOrder[j]]
			})
			if len(domOrder) > 6 {
				domOrder = domOrder[:6]
			}
			topSrcs := make([]map[string]any, 0, len(domOrder))
			for _, d := range domOrder {
				topSrcs = append(topSrcs, map[string]any{
					"domain":  d,
					"hits":    doms[d],
					"covered": mineDoms[d],
				})
			}

			var presence any
			if n > 0 {
				presence = geolib.Round(float64(hit)/float64(n), 3)
			}
			cmkt := geolib.Str(c, "market")
			if cmkt == "" {
				cmkt = "both"
			}
			t = append(t, map[string]any{
				"name":        cname,
				"market":      cmkt,
				"presence":    presence,
				"hits":        hit,
				"top_engines": tops,
				"top_sources": topSrcs,
			})
		}
		sort.SliceStable(t, func(i, j int) bool {
			return geolib.FloatVal(t[i], "presence") > geolib.FloatVal(t[j], "presence")
		})
		tables[market] = t

		sort.SliceStable(gapOrder, func(i, j int) bool {
			return gapCount[gapOrder[i]] > gapCount[gapOrder[j]]
		})
		gaps := make([]map[string]any, 0)
		for _, d := range gapOrder {
			if gapCount[d] >= 2 {
				gaps = append(gaps, map[string]any{"domain": d, "hits": gapCount[d]})
				if len(gaps) >= 10 {
					break
				}
			}
		}
		sourceGap[market] = gaps
	}

	var allRows []map[string]any
	for _, market := range []string{"cn", "global"} {
		allRows = append(allRows, tables[market]...)
	}
	sort.SliceStable(allRows, func(i, j int) bool {
		return geolib.FloatVal(allRows[i], "presence") > geolib.FloatVal(allRows[j], "presence")
	})
	flatSeen := make(map[string]bool)
	table := make([]map[string]any, 0)
	for _, x := range allRows {
		nm := geolib.Str(x, "name")
		if !flatSeen[nm] {
			flatSeen[nm] = true
			table = append(table, x)
		}
	}

	var qOrder []string
	byq := make(map[string][]map[string]any)
	for _, r := range up {
		qid := geolib.Str(r, "question_id")
		if qid == "" {
			qid = geolib.Str(r, "question")
		}
		if _, ok := byq[qid]; !ok {
			qOrder = append(qOrder, qid)
		}
		byq[qid] = append(byq[qid], r)
	}
	lost := make([]map[string]any, 0)
	won := make([]map[string]any, 0)
	for _, qid := range qOrder {
		rs := byq[qid]
		me := 0.0
		if m := mentionRate(rs); m != nil {
			me = *m
		}
		var rOrder []string
		rivals := make(map[string]int)
		for _, r := range rs {
			for _, cname := range geolib.SliceStr(geolib.MapVal(r, "analysis")["competitors_mentioned"]) {
				if _, ok := rivals[cname]; !ok {
					rOrder = append(rOrder, cname)
				}
				rivals[cname]++
			}
		}
		var topRival any
		rivalRate := 0.0
		if len(rOrder) > 0 {
			best := rOrder[0]
			for _, cn := range rOrder[1:] {
				if rivals[cn] > rivals[best] {
					best = cn
				}
			}
			topRival = best
			rivalRate = geolib.Round(float64(rivals[best])/float64(len(rs)), 2)
		}
		mk := geolib.Str(rs[0], "market")
		if mk == "" {
			mk = "cn"
		}
		row := map[string]any{
			"qid":        qid,
			"question":   geolib.Str(rs[0], "question"),
			"market":     mk,
			"samples":    len(rs),
			"mine":       geolib.Round(me, 2),
			"rival":      topRival,
			"rival_rate": rivalRate,
		}
		if me == 0 && topRival != nil {
			lost = append(lost, row)
		} else if me > 0 && len(rivals) == 0 {
			won = append(won, row)
		}
	}
	sort.SliceStable(lost, func(i, j int) bool {
		return geolib.FloatVal(lost[i], "rival_rate") > geolib.FloatVal(lost[j], "rival_rate")
	})
	sort.SliceStable(won, func(i, j int) bool {
		return geolib.FloatVal(won[i], "mine") > geolib.FloatVal(won[j], "mine")
	})
	if len(lost) > 8 {
		lost = lost[:8]
	}
	if len(won) > 8 {
		won = won[:8]
	}
	return map[string]any{
		"tables":     tables,
		"table":      table,
		"lost":       lost,
		"won":        won,
		"source_gap": sourceGap,
		"sample_n":   len(up),
		"sample_ns":  map[string]int{"cn": len(bym["cn"]), "global": len(bym["global"])},
	}
}

func containsStr(arr []string, target string) bool {
	for _, s := range arr {
		if s == target {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- 问题层

func Diagnose(m *float64, rankMed any, rival string, rivalRate float64, negN int) map[string]any {
	if m == nil {
		return nil
	}
	if negN > 0 {
		return map[string]any{
			"type":   "疑似负面",
			"sev":    "P0",
			"detail": fmt.Sprintf("%d 条样本在品牌附近出现负面语境，到样本回放人工复核", negN),
		}
	}
	if *m == 0 && rival != "" && rivalRate >= 0.5 {
		return map[string]any{
			"type":   "竞品主导",
			"sev":    "P0",
			"detail": fmt.Sprintf("你 0%%，%s 出现率 %.0f%%——看它被谁引用", rival, rivalRate*100),
		}
	}
	if *m == 0 {
		return map[string]any{"type": "完全缺席", "sev": "P1", "detail": "无提示样本中从未被提及"}
	}
	if rk, ok := rankMed.(int); ok && rk > 3 {
		return map[string]any{
			"type":   "排名靠后",
			"sev":    "P2",
			"detail": fmt.Sprintf("被提及但位次中位 %d——内容要争首推理由", rk),
		}
	}
	return map[string]any{"type": "表现正常", "sev": "ok", "detail": ""}
}

type GroupMetaEntry struct {
	Name string
	Kind string
	Note string
}

var GroupMeta = []GroupMetaEntry{
	{"推荐", "买家", "「有什么推荐」——最直接的选型入口"},
	{"比较", "买家", "「A 和 B 哪个好」——竞品同框，输赢最明显"},
	{"替代", "买家", "「有没有 X 的替代」——对手用户在换供应商"},
	{"价格", "买家", "「多少钱/怎么收费」——离付款最近"},
	{"场景", "教育", "具体场景怎么用——承接长尾需求"},
	{"风险", "教育", "顾虑与边界——不答就被别人替你答"},
	{"品牌验证", "探测", "点名问你是谁——考的是认知准确度，不计入提及率"},
}

func QuestionGroups(qs []map[string]any) []map[string]any {
	known := make(map[string]GroupMetaEntry, len(GroupMeta))
	names := make([]string, 0, len(GroupMeta))
	for _, g := range GroupMeta {
		known[g.Name] = g
		names = append(names, g.Name)
	}
	extraSet := make(map[string]bool)
	for _, q := range qs {
		g := geolib.Str(q, "group")
		if _, ok := known[g]; g != "" && !ok {
			extraSet[g] = true
		}
	}
	var extras []string
	for g := range extraSet {
		extras = append(extras, g)
	}
	sort.Strings(extras)
	names = append(names, extras...)

	out := make([]map[string]any, 0)
	for _, name := range names {
		var rows []map[string]any
		for _, q := range qs {
			if geolib.Str(q, "group") == name {
				rows = append(rows, q)
			}
		}
		if len(rows) == 0 {
			continue
		}
		probeCnt := 0
		sampledCnt := 0
		hitCnt := 0
		noContent := 0
		lost := 0
		for _, q := range rows {
			if geolib.BoolVal(q, "brand_probe") {
				probeCnt++
				continue
			}
			if q["mention"] != nil {
				sampledCnt++
				if geolib.FloatVal(q, "mention") > 0 {
					hitCnt++
				}
			}
			if geolib.Str(q, "content") != "已成稿" {
				noContent++
			}
			if diag := geolib.MapVal(q, "diagnosis"); diag != nil {
				tp := geolib.Str(diag, "type")
				if tp == "竞品主导" || tp == "完全缺席" {
					lost++
				}
			}
		}
		meta, ok := known[name]
		if !ok {
			meta = GroupMetaEntry{Name: name, Kind: "其他", Note: ""}
		}
		var mr any
		if sampledCnt > 0 {
			mr = geolib.Round(float64(hitCnt)/float64(sampledCnt), 3)
		}
		out = append(out, map[string]any{
			"group":        name,
			"kind":         meta.Kind,
			"note":         meta.Note,
			"total":        len(rows),
			"probe":        probeCnt,
			"sampled":      sampledCnt,
			"mention_rate": mr,
			"no_content":   noContent,
			"lost":         lost,
		})
	}
	return out
}

func Questions(slug string, rowsLatest []map[string]any, bp map[string]any) []map[string]any {
	return questionsWithCfg(geolib.LoadConfig(slug), rowsLatest, bp)
}

func questionsWithCfg(cfg map[string]any, rowsLatest []map[string]any, bp map[string]any) []map[string]any {
	status := make(map[string]string)
	if bp != nil {
		if contents, ok := bp["contents"].([]any); ok {
			for _, cc := range contents {
				if c, ok := cc.(map[string]any); ok {
					status[geolib.Str(c, "id")] = geolib.Str(c, "status")
				}
			}
		}
	}
	byq := make(map[string][]map[string]any)
	for _, r := range rowsLatest {
		qid := geolib.Str(r, "question_id")
		byq[qid] = append(byq[qid], r)
	}
	brand := geolib.MapVal(cfg, "brand")
	brandNames := []string{geolib.Str(brand, "name")}
	if brand != nil {
		brandNames = append(brandNames, geolib.SliceStr(brand["aliases"])...)
	}
	isProbe := func(q map[string]any, rs []map[string]any) bool {
		for _, r := range rs {
			if geolib.BoolVal(r, "brand_in_question") {
				return true
			}
		}
		text := strings.ToLower(geolib.Str(q, "text"))
		for _, n := range brandNames {
			if n != "" && strings.Contains(text, strings.ToLower(n)) {
				return true
			}
		}
		return false
	}

	qsRaw, _ := cfg["questions"].([]any)
	out := make([]map[string]any, 0, len(qsRaw))
	for _, qq := range qsRaw {
		q, _ := qq.(map[string]any)
		qid := geolib.Str(q, "id")
		rs := byq[qid]
		m := mentionRate(rs)
		probe := isProbe(q, rs)
		var ranks []int
		var rOrder []string
		rivals := make(map[string]int)
		negN := 0
		for _, r := range rs {
			a := geolib.MapVal(r, "analysis")
			if geolib.BoolVal(a, "brand_mentioned") {
				if rk := geolib.IntVal(a, "brand_rank"); rk > 0 {
					ranks = append(ranks, rk)
				}
			}
			for _, c := range geolib.SliceStr(a["competitors_mentioned"]) {
				if _, ok := rivals[c]; !ok {
					rOrder = append(rOrder, c)
				}
				rivals[c]++
			}
			if len(geolib.SliceStr(a["negative_cues"])) > 0 {
				negN++
			}
		}
		topName := ""
		topRate := 0.0
		if len(rOrder) > 0 {
			best := rOrder[0]
			for _, cn := range rOrder[1:] {
				if rivals[cn] > rivals[best] {
					best = cn
				}
			}
			topName = best
			if len(rs) > 0 {
				topRate = float64(rivals[best]) / float64(len(rs))
			}
		}
		var mOut any
		if m != nil {
			mOut = geolib.Round(*m, 2)
		}
		var diag any
		if !probe {
			d := Diagnose(m, medianInt(ranks), topName, topRate, negN)
			if d != nil {
				diag = d
			}
		}
		mk := geolib.Str(q, "market")
		if mk == "" {
			mk = "cn"
		}
		cstatus := status[qid]
		if cstatus == "" {
			cstatus = "缺口"
		}
		out = append(out, map[string]any{
			"id":          q["id"],
			"text":        geolib.Str(q, "text"),
			"group":       geolib.Str(q, "group"),
			"market":      mk,
			"brand_probe": probe,
			"mention":     mOut,
			"samples":     len(rs),
			"diagnosis":   diag,
			"content":     cstatus,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := geolib.BoolVal(out[i], "brand_probe"), geolib.BoolVal(out[j], "brand_probe")
		if pi != pj {
			return !pi
		}
		mi, mj := geolib.FloatVal(out[i], "mention"), geolib.FloatVal(out[j], "mention")
		if mi != mj {
			return mi < mj
		}
		ci := geolib.Str(out[i], "content") == "已成稿"
		cj := geolib.Str(out[j], "content") == "已成稿"
		if ci != cj {
			return !ci
		}
		return false
	})
	return out
}

// ---------------------------------------------------------------- 趋势

type sampleDay struct {
	stem string
	rows []map[string]any
}

func loadSampleDays(slug string) []sampleDay {
	ctx := context.Background()
	st := store.MustDefault()
	dates, _ := st.Samples().ListSampleDates(ctx, slug)
	days := make([]sampleDay, 0, len(dates))
	for _, d := range dates {
		rows, _ := st.Samples().ListSamplesByDate(ctx, slug, d)
		days = append(days, sampleDay{stem: d, rows: okRowsFromList(rows)})
	}
	return days
}

func Trend(slug string) []map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	bpRaw, _, _ := st.States().GetState(ctx, slug, store.StateBlueprint)
	bp, _ := bpRaw.(map[string]any)
	fc := readFactcheckState(ctx, st, slug)
	return trendWithData(cfg, bp, fc, loadSampleDays(slug))
}

func trendWithData(cfg, bp map[string]any, fc []map[string]any, days []sampleDay) []map[string]any {
	own := ownHost(cfg)
	pts := make([]map[string]any, 0)
	for _, day := range days {
		if len(day.rows) == 0 {
			continue
		}
		h := healthWithCfg(cfg, bp, fc, day.rows)
		up := unprompted(day.rows)
		m := mentionRate(up)
		sh, _, _ := citeShare(up, own)
		var mOut, sOut any
		if m != nil {
			mOut = geolib.Round(*m, 3)
		}
		if sh != nil {
			sOut = geolib.Round(*sh, 3)
		}
		pts = append(pts, map[string]any{
			"date":    day.stem,
			"health":  h["score"],
			"mention": mOut,
			"cite":    sOut,
			"samples": len(day.rows),
		})
	}
	return pts
}

func QuestionDelta(slug string) []map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	dates, _ := st.Samples().ListSampleDates(ctx, slug)
	if len(dates) < 2 {
		return []map[string]any{}
	}
	prev := dates[len(dates)-2]
	curr := dates[len(dates)-1]
	prevRows, _ := st.Samples().ListSamplesByDate(ctx, slug, prev)
	currRows, _ := st.Samples().ListSamplesByDate(ctx, slug, curr)
	days := []sampleDay{
		{stem: prev, rows: okRowsFromList(prevRows)},
		{stem: curr, rows: okRowsFromList(currRows)},
	}
	return questionDeltaWithData(geolib.LoadConfig(slug), days)
}

func questionDeltaWithData(cfg map[string]any, days []sampleDay) []map[string]any {
	if len(days) < 2 {
		return []map[string]any{}
	}
	perQ := func(dayRows []map[string]any) map[string]*float64 {
		grouped := make(map[string][]map[string]any)
		for _, r := range unprompted(dayRows) {
			qid := geolib.Str(r, "question_id")
			if qid != "" {
				grouped[qid] = append(grouped[qid], r)
			}
		}
		out := make(map[string]*float64, len(grouped))
		for k, v := range grouped {
			out[k] = mentionRate(v)
		}
		return out
	}
	dPrev := days[len(days)-2]
	dCurr := days[len(days)-1]
	before := perQ(dPrev.rows)
	after := perQ(dCurr.rows)
	defMkt := geolib.Str(cfg, "market")
	if defMkt == "" {
		defMkt = "cn"
	}
	qtext := make(map[string]string)
	qmkt := make(map[string]string)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, qq := range qs {
			if q, ok := qq.(map[string]any); ok {
				id := geolib.Str(q, "id")
				qtext[id] = geolib.Str(q, "text")
				mk := geolib.Str(q, "market")
				if mk == "" {
					mk = defMkt
				}
				qmkt[id] = mk
			}
		}
	}
	qidSet := make(map[string]bool)
	for k := range before {
		qidSet[k] = true
	}
	for k := range after {
		qidSet[k] = true
	}
	qids := make([]string, 0, len(qidSet))
	for k := range qidSet {
		qids = append(qids, k)
	}
	sort.Strings(qids)

	d0 := dPrev.stem
	d1 := dCurr.stem
	rows := make([]map[string]any, 0, len(qids))
	for _, qid := range qids {
		b, a := before[qid], after[qid]
		var bOut, aOut any
		if b != nil {
			bOut = geolib.Round(*b, 2)
		}
		if a != nil {
			aOut = geolib.Round(*a, 2)
		}
		qt := qtext[qid]
		if qt == "" {
			qt = qid
		}
		mk := qmkt[qid]
		if mk == "" {
			mk = "cn"
		}
		note := ""
		if a == nil {
			note = "本期未测"
		}
		rows = append(rows, map[string]any{
			"qid":      qid,
			"question": qt,
			"market":   mk,
			"before":   bOut,
			"after":    aOut,
			"note":     note,
			"dates":    []string{d0, d1},
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		aiNil := rows[i]["after"] == nil
		ajNil := rows[j]["after"] == nil
		if aiNil != ajNil {
			return !aiNil
		}
		di := geolib.FloatVal(rows[i], "after") - geolib.FloatVal(rows[i], "before")
		dj := geolib.FloatVal(rows[j], "after") - geolib.FloatVal(rows[j], "before")
		return di > dj
	})
	return rows
}

func readFactcheckState(ctx context.Context, st store.Store, slug string) []map[string]any {
	raw, ok, _ := st.States().GetState(ctx, slug, store.StateFactcheck)
	if !ok {
		return []map[string]any{}
	}
	arr, _ := raw.([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func Build(slug string) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	bpRaw, _, _ := st.States().GetState(ctx, slug, store.StateBlueprint)
	bp, _ := bpRaw.(map[string]any)
	fc := readFactcheckState(ctx, st, slug)
	days := loadSampleDays(slug)
	var latestDate any
	var rowsLatest []map[string]any
	if len(days) > 0 {
		last := days[len(days)-1]
		latestDate = last.stem
		rowsLatest = last.rows
	}
	_, metrics, _, _ := st.Snapshots().LatestMetrics(ctx, slug)
	qs := questionsWithCfg(cfg, rowsLatest, bp)
	up := unprompted(rowsLatest)
	var upCN, upGL []map[string]any
	for _, r := range up {
		mk := geolib.Str(r, "market")
		if mk == "" {
			mk = "cn"
		}
		if mk == "cn" {
			upCN = append(upCN, r)
		} else if mk == "global" {
			upGL = append(upGL, r)
		}
	}
	return map[string]any{
		"latest_date":     latestDate,
		"health":          healthWithCfg(cfg, bp, fc, rowsLatest),
		"engines":         enginesWithCfg(cfg, rowsLatest, metrics),
		"question_groups": QuestionGroups(qs),
		"brand_dist": map[string]any{
			"cn":     BrandDist(upCN),
			"global": BrandDist(upGL),
		},
		"competitors": competitorsWithCfg(cfg, rowsLatest),
		"questions":   qs,
		"trend":       trendWithData(cfg, bp, fc, days),
		"factcheck":   fc,
		"q_delta":     questionDeltaWithData(cfg, days),
	}
}

// ---------------------------------------------------------------- 内容预检

var BlockLift = map[string]string{
	"定义": "+57.3%", "数字事实": "+61.6%", "对比": "+55.3%", "操作步骤": "+41.2%", "FAQ": "利于召回",
}

var (
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reMDH2        = regexp.MustCompile(`(?m)^##\s|^<h2`)
	reMDTable     = regexp.MustCompile(`(?m)^\|.*\|$`)
)

func Precheck(text string) map[string]any {
	body := reHTMLComment.ReplaceAllString(text, "")
	wc := geolib.WordCount(body)
	h2 := len(reMDH2.FindAllString(body, -1))
	blocks := map[string]bool{
		"定义":   audit.ReDefinition.MatchString(body),
		"数字事实": len(audit.ReNumber.FindAllString(body, -1)) >= 3,
		"对比":   audit.ReCompare.MatchString(body) || reMDTable.MatchString(body),
		"操作步骤": audit.ReHowto.MatchString(body),
		"FAQ":  audit.ReFAQ.MatchString(body),
	}
	hits := 0
	for _, k := range audit.BlockOrder {
		if blocks[k] {
			hits++
		}
	}
	grade := "D"
	if wc >= 1000 && h2 >= 6 && hits >= 5 {
		grade = "A"
	} else if wc >= 800 && hits >= 4 {
		grade = "B"
	} else if wc >= 400 && hits >= 2 {
		grade = "C"
	}
	checks := make([]map[string]any, 0, 7)
	checks = append(checks,
		map[string]any{"t": fmt.Sprintf("正文 %d 词（门槛 1000）", wc), "ok": wc >= 1000, "lift": ""},
		map[string]any{"t": fmt.Sprintf("H2 小节 %d 个（目标 ≥6）", h2), "ok": h2 >= 6, "lift": ""},
	)
	for _, k := range audit.BlockOrder {
		checks = append(checks, map[string]any{
			"t":    fmt.Sprintf("「%s」块", k),
			"ok":   blocks[k],
			"lift": BlockLift[k],
		})
	}
	return map[string]any{
		"grade":  grade,
		"wc":     wc,
		"h2":     h2,
		"blocks": blocks,
		"checks": checks,
	}
}
