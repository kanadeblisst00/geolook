package benchmark

import (
	"sort"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/geolib"
)

type CrossPlatformEntry struct {
	Domain    string
	Category  string
	Ecosystem string
	Citations int
}

var CrossPlatform = map[string]CrossPlatformEntry{
	"qq.com":      {Domain: "qq.com", Category: "内容平台", Ecosystem: "腾讯", Citations: 11017},
	"toutiao.com": {Domain: "toutiao.com", Category: "内容平台", Ecosystem: "字节", Citations: 9911},
	"sohu.com":    {Domain: "sohu.com", Category: "综合新闻媒体", Ecosystem: "搜狐", Citations: 8000},
	"maigoo.com":  {Domain: "maigoo.com", Category: "商业推荐与榜单", Ecosystem: "买购网", Citations: 6741},
	"smzdm.com":   {Domain: "smzdm.com", Category: "兴趣与生活社区", Ecosystem: "什么值得买", Citations: 6547},
	"163.com":     {Domain: "163.com", Category: "综合新闻媒体", Ecosystem: "网易", Citations: 4777},
	"chinapp.com": {Domain: "chinapp.com", Category: "商业推荐与榜单", Ecosystem: "品牌网", Citations: 3955},
	"cnpp.cn":     {Domain: "cnpp.cn", Category: "商业推荐与榜单", Ecosystem: "—", Citations: 3429},
	"ctrip.com":   {Domain: "ctrip.com", Category: "本地服务", Ecosystem: "携程", Citations: 3273},
	"sina.cn":     {Domain: "sina.cn", Category: "综合新闻媒体", Ecosystem: "新浪", Citations: 3112},
	"sina.com.cn": {Domain: "sina.com.cn", Category: "综合新闻媒体", Ecosystem: "新浪", Citations: 1951},
	"dianping.com": {Domain: "dianping.com", Category: "本地服务", Ecosystem: "美团", Citations: 1895},
	"cnblogs.com": {Domain: "cnblogs.com", Category: "专业技术社区", Ecosystem: "博客园", Citations: 1388},
	"zol.com.cn":  {Domain: "zol.com.cn", Category: "科技专业内容", Ecosystem: "中关村在线", Citations: 987},
	"36kr.com":    {Domain: "36kr.com", Category: "商业媒体", Ecosystem: "—", Citations: 969},
}

var EcosystemOrder = []string{"baidu.com", "sm.cn", "iesdouyin.com", "toutiao.com", "qq.com"}

var Ecosystem = map[string][]string{
	"baidu.com":     {"百度AI 37.7%", "文心 29.0%"},
	"sm.cn":         {"千问 19.2%（夸克/神马）"},
	"iesdouyin.com": {"豆包App 28.1%", "豆包web 12.0%", "抖音AI 100%"},
	"toutiao.com":   {"豆包系次要入口"},
	"qq.com":        {"元宝 20.5%"},
}

var TopPosition = map[string]float64{
	"sm.cn": 5.31, "cnpp.cn": 6.10, "xnnews.com.cn": 6.25, "askci.com": 6.27,
	"maigoo.com": 6.36, "phb123.com": 7.12, "iimedia.cn": 7.27, "uc.cn": 7.32,
	"cnpp100.com": 7.35, "csdn.net": 7.53,
}

type CategoryShareRow struct {
	Label string
	Share float64
	Count int
}

var CategoryShare = []CategoryShareRow{
	{Label: "内容平台（qq/toutiao/baidu/iesdouyin）", Share: 0.164, Count: 4},
	{Label: "综合新闻媒体", Share: 0.136, Count: 68},
	{Label: "商业推荐与榜单站", Share: 0.091, Count: 28},
	{Label: "本地服务与用户内容", Share: 0.052, Count: 23},
	{Label: "兴趣与生活社区", Share: 0.038, Count: 8},
	{Label: "地方新闻媒体", Share: 0.035, Count: 55},
	{Label: "政府机构", Share: 0.020, Count: 46},
	{Label: "品牌官网 / 企业站", Share: 0.0137, Count: 52},
}

func norm(domain string) string {
	return strings.TrimPrefix(strings.ToLower(domain), "www.")
}

func Compare(citedDomains map[string]int) map[string]any {
	got := make(map[string]int, len(citedDomains))
	for d, n := range citedDomains {
		got[norm(d)] += n
	}
	hit := func(base string) int {
		sum := 0
		for d, n := range got {
			if d == base || strings.HasSuffix(d, "."+base) {
				sum += n
			}
		}
		return sum
	}

	entries := make([]CrossPlatformEntry, 0, len(CrossPlatform))
	for _, e := range CrossPlatform {
		entries = append(entries, e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].Citations > entries[j].Citations
	})

	covered := make([]map[string]any, 0)
	missing := make([]map[string]any, 0)
	for _, e := range entries {
		n := hit(e.Domain)
		row := map[string]any{
			"domain":             e.Domain,
			"category":           e.Category,
			"ecosystem":          e.Ecosystem,
			"national_citations": e.Citations,
			"your_citations":     n,
		}
		if n > 0 {
			covered = append(covered, row)
		} else {
			missing = append(missing, row)
		}
	}

	ecoGaps := make([]map[string]any, 0)
	for _, dom := range EcosystemOrder {
		if hit(dom) == 0 {
			ecoGaps = append(ecoGaps, map[string]any{
				"domain": dom,
				"why":    strings.Join(Ecosystem[dom], "、"),
			})
		}
	}

	strong := make([]map[string]any, 0)
	for dom, pos := range TopPosition {
		if c := hit(dom); c > 0 {
			strong = append(strong, map[string]any{
				"domain":         dom,
				"position":       pos,
				"your_citations": c,
			})
		}
	}
	sort.SliceStable(strong, func(i, j int) bool {
		return strong[i]["position"].(float64) < strong[j]["position"].(float64)
	})

	catShare := make([][]any, 0, len(CategoryShare))
	for _, c := range CategoryShare {
		catShare = append(catShare, []any{c.Label, c.Share, c.Count})
	}

	return map[string]any{
		"cross_platform_covered": covered,
		"cross_platform_missing": missing,
		"coverage_rate":          geolib.Round(float64(len(covered))/float64(len(CrossPlatform)), 3),
		"ecosystem_gaps":         ecoGaps,
		"high_position_hits":     strong,
		"category_share":         catShare,
	}
}
