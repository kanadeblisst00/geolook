package blueprint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

type ChannelSpec struct {
	ID        string
	Name      string
	Kind      string
	Domains   []string
	National  any
	Position  any
	Platforms any
	Priority  string
	Why       string
	Forms     []string
	Volume    string
	Cadence   string
	Owner     string
	Effect    string
}

var ChannelsCN = []ChannelSpec{
	{
		ID: "official", Name: "官网", Kind: "自有阵地", Domains: []string{}, National: 2569, Position: nil, Platforms: nil, Priority: "P0",
		Why:     "品牌官网类信源只占国内全库引用的 1.37%——它是**事实源**不是引用源。作用是让 AI 描述你时口径正确、被外部站引用时有可信落点。",
		Forms:   []string{"定义块与首屏事实", "产品/定价/案例页", "FAQ（答案须在静态 HTML 可见）", "llms.txt", "JSON-LD 结构化数据"},
		Volume:  "核心页 8–15 个", Cadence: "一次建好 + 季度维护", Owner: "开发 + 内容",
		Effect:  "纠正 AI 对品牌的描述口径；不指望它带来引用量",
	},
	{
		ID: "baike", Name: "百度百科 / 搜狗百科", Kind: "百科", Domains: []string{"baike.baidu.com"}, National: 9396, Position: nil, Platforms: 9, Priority: "P0",
		Why:     "实体消歧的地基。baidu.com 同时是**百度 AI 37.7%、文心 29.0%** 引用的来源，一举两得。",
		Forms:   []string{"品牌词条", "产品词条", "名称消歧段落"},
		Volume:  "1–2 个词条", Cadence: "一次建好 + 半年维护", Owner: "市场",
		Effect:  "修正品牌归类；成为多平台的共同事实源",
	},
	{
		ID: "ranking", Name: "榜单/品牌库站（买购网 chinapp cnpp 排行榜123）", Kind: "榜单",
		Domains: []string{"maigoo.com", "chinapp.com", "cnpp.cn", "phb123.com", "cnpp100.com"}, National: 17116, Position: 6.3, Platforms: 11, Priority: "P1",
		Why:     "**仅 28 个域名吃掉全库引用的 9.1%，且平均引用位置全库最靠前**（cnpp 6.10、maigoo 6.36）。AI 回答「有哪些/哪个好/怎么选」时最省事就是抄一份现成榜单——而这正是大多数商业问题的问法。覆盖全部 11 个平台端，一次投入全平台受益。",
		Forms:   []string{"品牌条目（长/中/短三版）", "品类榜单收录", "参数对比表"},
		Volume:  "4–5 个站点条目", Cadence: "一次提交 + 季度更新", Owner: "市场",
		Effect:  "国内 GEO 里性价比最高、也最常被忽略的一块",
	},
	{
		ID: "wechat", Name: "微信公众号 / 腾讯新闻", Kind: "内容平台", Domains: []string{"qq.com", "mp.weixin.qq.com"}, National: 11017, Position: nil, Platforms: 11, Priority: "P1",
		Why:     "qq.com 覆盖全部 11 个平台端，且是**腾讯元宝 20.5%** 引用的来源——元宝几乎唯一的护城河。",
		Forms:   []string{"深度长文（1500 字+）", "行业观点", "案例复盘"},
		Volume:  "每月 2–4 篇", Cadence: "每周或每两周", Owner: "内容",
		Effect:  "打通微信生态与元宝；同时覆盖微信搜一搜",
	},
	{
		ID: "toutiao", Name: "今日头条号 / 抖音图文", Kind: "内容平台", Domains: []string{"toutiao.com", "iesdouyin.com"}, National: 20956, Position: nil, Platforms: 11, Priority: "P1",
		Why:     "toutiao.com 覆盖 11 个平台端；iesdouyin.com 是**豆包 App 28.1%** 引用的来源。抖音 AI 更是只引用自家一个域名。",
		Forms:   []string{"图文（口语化标题）", "短视频 + 字幕", "行业科普"},
		Volume:  "每月 3–5 条", Cadence: "每周", Owner: "内容",
		Effect:  "字节生态是豆包系的硬门槛，不进去基本没戏",
	},
	{
		ID: "zhihu", Name: "知乎", Kind: "知识社区", Domains: []string{"zhihu.com", "zhuanlan.zhihu.com"}, National: nil, Position: nil, Platforms: nil, Priority: "P1",
		Why:     "长期被反复引用的高质量问答源，也是 B2B 决策者的聚集地。本项目首期采样中被引 13 次。",
		Forms:   []string{"回答具体问题（先结论后论证）", "专栏长文"},
		Volume:  "每月 2–4 篇", Cadence: "每两周", Owner: "内容",
		Effect:  "承接「哪个好/怎么选」类问题，克制植入",
	},
	{
		ID: "tech", Name: "CSDN / 博客园 / 腾讯云开发者社区", Kind: "技术社区",
		Domains: []string{"csdn.net", "blog.csdn.net", "cnblogs.com", "cloud.tencent.com"}, National: 1388, Position: 7.53, Platforms: 11, Priority: "P1",
		Why:     "技术类 B2B 产品的高权重信源。csdn.net 引用位置 7.53 靠前；cnblogs.com 覆盖 11 个平台端，且是 Kimi 的第二大信源（9.1%）。本项目首期采样中 CSDN 被引 17 次、腾讯云 10 次，是实测第一梯队。",
		Forms:   []string{"技术实现文章", "选型对比", "踩坑记录"},
		Volume:  "每月 2–4 篇", Cadence: "每两周", Owner: "内容 + 技术",
		Effect:  "技术决策者路径；对 DeepSeek、Kimi 权重高",
	},
	{
		ID: "quark", Name: "夸克 / 神马搜索收录", Kind: "搜索代理", Domains: []string{"sm.cn", "uc.cn"}, National: 6990, Position: 5.31, Platforms: 6, Priority: "P1",
		Why:     "**sm.cn 是全库平均引用位置最靠前的域名（5.31），也是千问 19.2% 引用的来源。**提交收录成本极低，但几乎没人做——这是当前最明显的信息差。",
		Forms:   []string{"站点收录提交", "sitemap 推送"},
		Volume:  "一次性", Cadence: "一次 + 新页面时补提", Owner: "开发",
		Effect:  "优化夸克收录 ≈ 优化千问，性价比极高",
	},
	{
		ID: "baijia", Name: "百家号 / 百度知道", Kind: "平台生态", Domains: []string{"baijiahao.baidu.com"}, National: 9396, Position: nil, Platforms: 9, Priority: "P2",
		Why:     "百度 AI（Top8 集中度 66.2%）和文心（66.8%）都高度封闭在百度生态内，不进去基本进不了这两个平台。",
		Forms:   []string{"百家号文章", "百度知道问答"},
		Volume:  "每月 2–3 篇", Cadence: "每两周", Owner: "内容",
		Effect:  "百度系专属通道",
	},
	{
		ID: "media", Name: "行业垂类媒体 / 研究机构", Kind: "媒体",
		Domains: []string{"36kr.com", "zol.com.cn", "askci.com", "iimedia.cn", "sohu.com", "163.com"}, National: 14733, Position: 6.8, Platforms: 11, Priority: "P2",
		Why:     "综合新闻媒体占全库引用 13.6%；行业研究站（askci 6.27、iimedia 7.27）引用位置很靠前。",
		Forms:   []string{"新闻稿", "行业观点投稿", "研究数据引用"},
		Volume:  "每季 1–2 篇", Cadence: "按节奏", Owner: "市场",
		Effect:  "权威度背书；时效性衰减快，不适合做常青内容",
	},
	{
		ID: "bilibili", Name: "B站 / 视频号", Kind: "视频", Domains: []string{"bilibili.com"}, National: nil, Position: nil, Platforms: 11, Priority: "P2",
		Why:     "视频内容在多平台被引用，且豆包/抖音 AI 对视频生态权重高。首期采样中被引 3 次。",
		Forms:   []string{"产品演示视频", "教程视频（带完整字幕）"},
		Volume:  "每月 1–2 条", Cadence: "每月", Owner: "内容",
		Effect:  "字幕是关键——AI 读的是字幕不是画面",
	},
}

var ChannelsGlobal = []ChannelSpec{
	{
		ID: "official_en", Name: "英文官网", Kind: "自有阵地", Domains: []string{}, National: nil, Position: nil, Platforms: nil, Priority: "P0",
		Why:     "海外 AI 引用的可识别语言里英文占 **82.90%–95.07%**，可识别国家里 US 占 82.70%–86.76%。机翻页几乎进不了候选池，必须英文原生。",
		Forms:   []string{"英文原生产品/定价/对比页", "英文 FAQ", "llms.en.txt"},
		Volume:  "核心页 8+ 个", Cadence: "一次建好 + 季度维护", Owner: "内容 + 开发",
		Effect:  "海外的入场门票，不是可选项",
	},
	{
		ID: "wikipedia", Name: "Wikipedia", Kind: "百科", Domains: []string{"wikipedia.org"}, National: nil, Position: nil, Platforms: nil, Priority: "P1",
		Why:     "实体消歧的地基，规则严但一旦进去长期有效，被各平台反复引用。",
		Forms:   []string{"英文词条（需第三方来源支撑）"},
		Volume:  "1 个词条", Cadence: "一次建好", Owner: "市场",
		Effect:  "长期权威锚点",
	},
	{
		ID: "review", Name: "G2 / Capterra / Product Hunt", Kind: "评测聚合", Domains: []string{"g2.com", "capterra.com"}, National: nil, Position: nil, Platforms: nil, Priority: "P1",
		Why:     "B2B 软件类几乎必备。AI 回答 best/alternatives 类问题时高频引用评测聚合站。",
		Forms:   []string{"产品页", "真实用户评价", "品类对比"},
		Volume:  "3–4 个平台", Cadence: "一次建好 + 持续收评价", Owner: "市场",
		Effect:  "承接 best / alternatives / vs 类问题",
	},
	{
		ID: "reddit", Name: "Reddit / Hacker News", Kind: "社区", Domains: []string{"reddit.com"}, National: nil, Position: nil, Platforms: nil, Priority: "P1",
		Why:     "社区讨论被大量引用。本项目首期采样中 reddit.com 被引 4 次。",
		Forms:   []string{"真实参与讨论", "AMA"},
		Volume:  "持续参与", Cadence: "每周", Owner: "产品 + 市场",
		Effect:  "**绝对不要刷**——被识破反噬极大，社区记忆很长",
	},
	{
		ID: "youtube", Name: "YouTube", Kind: "视频", Domains: []string{"youtube.com"}, National: nil, Position: nil, Platforms: nil, Priority: "P1",
		Why:     "本项目首期海外采样中 **youtube.com 是被引最多的域名（7 次）**。",
		Forms:   []string{"产品演示", "教程", "对比评测（须带英文字幕）"},
		Volume:  "每月 1–2 条", Cadence: "每月", Owner: "内容",
		Effect:  "海外实测第一信源",
	},
	{
		ID: "devsite", Name: "GitHub / 技术文档站 / dev.to", Kind: "技术社区", Domains: []string{"github.com", "dev.to", "huggingface.co"}, National: nil, Position: nil, Platforms: nil, Priority: "P2",
		Why:     "技术类产品的高权重信源，首期采样中 dev.to、huggingface.co 均被引用。",
		Forms:   []string{"开源组件", "技术文档", "技术博客"},
		Volume:  "按能力", Cadence: "持续", Owner: "技术",
		Effect:  "技术可信度背书",
	},
	{
		ID: "media_en", Name: "英文行业媒体（TechCrunch / VentureBeat / 垂类）", Kind: "媒体", Domains: []string{"techcrunch.com", "venturebeat.com"}, National: nil, Position: nil, Platforms: nil, Priority: "P2",
		Why:     "三平台对来源类型高度集中：官网+新闻+行业垂类合计占 79.12%–87.52%。",
		Forms:   []string{"新闻稿", "专栏投稿"},
		Volume:  "每季 1–2 篇", Cadence: "按节奏", Owner: "市场",
		Effect:  "权威度门槛（被引来源 DR 中位数 526–592）",
	},
	{
		ID: "linkedin", Name: "LinkedIn", Kind: "社交", Domains: []string{"linkedin.com"}, National: nil, Position: nil, Platforms: nil, Priority: "P2",
		Why:     "首期采样中被引 3 次；B2B 决策者聚集地。",
		Forms:   []string{"公司页", "创始人长文"},
		Volume:  "每月 2–4 条", Cadence: "每周", Owner: "市场",
		Effect:  "补充信源",
	},
}

var ChannelFits = map[string][]string{
	"official":    {"推荐", "比较", "替代", "价格", "风险", "品牌验证", "场景"},
	"baike":       {"品牌验证"},
	"ranking":     {"推荐", "比较", "替代"},
	"wechat":      {"场景", "推荐", "风险"},
	"toutiao":     {"场景", "推荐"},
	"zhihu":       {"推荐", "比较", "替代", "风险"},
	"tech":        {"场景", "比较", "风险"},
	"quark":       {},
	"baijia":      {"推荐", "场景", "品牌验证"},
	"media":       {"推荐", "品牌验证"},
	"bilibili":    {"场景"},
	"official_en": {"推荐", "比较", "替代", "价格", "风险", "品牌验证", "场景"},
	"wikipedia":   {"品牌验证"},
	"review":      {"推荐", "比较", "替代"},
	"reddit":      {"推荐", "替代", "风险"},
	"youtube":     {"场景", "比较"},
	"devsite":     {"场景", "风险"},
	"media_en":    {"推荐", "品牌验证"},
	"linkedin":    {"品牌验证", "场景"},
}

var GroupPlan = map[string][2]string{
	"推荐":   {"榜单/品类页", "承接「有哪些/best」——必须先写评选方法再给榜单，否则 AI 视为软文"},
	"比较":   {"对比页", "同口径维度 6–10 个，**必须写自己的局限**，只夸自己可信度极低"},
	"替代":   {"对比页", "承接「XX 的替代方案」，正面回应为什么不用现有方案"},
	"价格":   {"定义/说明页", "价格透明度直接影响可信度；有特殊币种或计费方式要单独解释"},
	"风险":   {"定义/说明页", "正面回应质疑（数据安全、可靠性），回避反而降低可信度"},
	"品牌验证": {"关于页 + 百科", "AI 回答「是家什么公司」时的事实源，实体消歧的主战场"},
	"场景":   {"教程/how-to 页", "含数字 +61.6%、how-to +41.2% 影响力；步骤块是必需项"},
}

var reQID = regexp.MustCompile(`\bq\d{3}\b`)

func ExistingContent(slug string) map[string][]string {
	pdir := geolib.ProjectDir(slug)
	hit := make(map[string][]string)
	dirs := []struct {
		dir string
		tag string
	}{
		{filepath.Join(pdir, "content"), "已成稿"},
		{filepath.Join(pdir, "assets", "drafts"), "AI初稿"},
		{filepath.Join(pdir, "assets", "outlines"), "仅大纲"},
	}
	for _, dt := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dt.dir, "*.md"))
		for _, f := range matches {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			headRunes := []rune(string(data))
			if len(headRunes) > 600 {
				headRunes = headRunes[:600]
			}
			stem := strings.TrimSuffix(filepath.Base(f), ".md")
			for _, qid := range reQID.FindAllString(string(headRunes)+stem, -1) {
				hit[qid] = append(hit[qid], dt.tag)
			}
		}
	}
	return hit
}

func Build(slug string) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	cfg := geolib.LoadConfig(slug)
	market := geolib.Str(cfg, "market")
	if market == "" {
		market = "cn"
	}

	_, metrics, _, _ := st.Snapshots().LatestMetrics(ctx, slug)
	cited := map[string]map[string]bool{
		"cn":     make(map[string]bool),
		"global": make(map[string]bool),
	}
	for _, raw := range geolib.MapVal(metrics, "platforms") {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		mk := geolib.Str(m, "market")
		if mk == "" {
			mk = "cn"
		}
		if cited[mk] == nil {
			cited[mk] = make(map[string]bool)
		}
		for d := range geolib.MapVal(m, "top_cited_domains") {
			cited[mk][strings.ToLower(d)] = true
		}
	}

	site := geolib.Str(geolib.MapVal(cfg, "brand"), "site")
	ownHost := ""
	if site != "" {
		parts := strings.Split(site, "//")
		last := parts[len(parts)-1]
		ownHost = strings.TrimPrefix(strings.SplitN(last, "/", 2)[0], "www.")
	}
	isCovered := func(ch ChannelSpec, mk string) bool {
		if ch.ID == "official" || ch.ID == "official_en" {
			if ownHost == "" {
				return false
			}
			for d := range cited[mk] {
				if d == ownHost || strings.HasSuffix(d, "."+ownHost) {
					return true
				}
			}
			return false
		}
		for _, dom := range ch.Domains {
			for c := range cited[mk] {
				if c == dom || strings.HasSuffix(c, "."+dom) {
					return true
				}
			}
		}
		return false
	}

	channels := make([]map[string]any, 0)
	for _, pair := range []struct {
		mk  string
		lst []ChannelSpec
	}{
		{"cn", ChannelsCN},
		{"global", ChannelsGlobal},
	} {
		if market != pair.mk && market != "both" {
			continue
		}
		for _, ch := range pair.lst {
			fits := ChannelFits[ch.ID]
			if fits == nil {
				fits = []string{}
			}
			channels = append(channels, map[string]any{
				"id":        ch.ID,
				"name":      ch.Name,
				"kind":      ch.Kind,
				"domains":   ch.Domains,
				"national":  ch.National,
				"position":  ch.Position,
				"platforms": ch.Platforms,
				"priority":  ch.Priority,
				"why":       ch.Why,
				"forms":     ch.Forms,
				"volume":    ch.Volume,
				"cadence":   ch.Cadence,
				"owner":     ch.Owner,
				"effect":    ch.Effect,
				"market":    pair.mk,
				"covered":   isCovered(ch, pair.mk),
				"fits":      fits,
			})
		}
	}

	hits := ExistingContent(slug)
	contents := make([]map[string]any, 0)
	if qs, ok := cfg["questions"].([]any); ok {
		for _, qq := range qs {
			q, _ := qq.(map[string]any)
			if q == nil {
				continue
			}
			grp := geolib.Str(q, "group")
			gp, ok := GroupPlan[grp]
			if !ok {
				gp = [2]string{"定义/说明页", ""}
			}
			qid := geolib.Str(q, "id")
			st := hits[qid]
			status := "缺口"
			if contains(st, "已成稿") {
				status = "已成稿"
			} else if contains(st, "AI初稿") {
				status = "AI初稿"
			} else if len(st) > 0 {
				status = "仅大纲"
			}
			qmk := geolib.Str(q, "market")
			if qmk == "" {
				qmk = market
			}
			contents = append(contents, map[string]any{
				"id":       q["id"],
				"market":   qmk,
				"group":    grp,
				"question": geolib.Str(q, "text"),
				"form":     gp[0],
				"note":     gp[1],
				"status":   status,
			})
		}
	}

	chCovered, p0p1Tot, p0p1Cov := 0, 0, 0
	var p0Names, p1Names, p2Names []string
	for _, c := range channels {
		cov := geolib.BoolVal(c, "covered")
		if cov {
			chCovered++
		}
		prio := geolib.Str(c, "priority")
		if prio == "P0" || prio == "P1" {
			p0p1Tot++
			if cov {
				p0p1Cov++
			}
		}
		switch prio {
		case "P0":
			p0Names = append(p0Names, geolib.Str(c, "name"))
		case "P1":
			if len(p1Names) < 6 {
				p1Names = append(p1Names, geolib.Str(c, "name"))
			}
		case "P2":
			if len(p2Names) < 5 {
				p2Names = append(p2Names, geolib.Str(c, "name"))
			}
		}
	}
	contDone, contGap := 0, 0
	for _, c := range contents {
		switch geolib.Str(c, "status") {
		case "已成稿":
			contDone++
		case "缺口":
			contGap++
		}
	}
	chRate := 0.0
	if len(channels) > 0 {
		chRate = geolib.Round(float64(chCovered)/float64(len(channels)), 3)
	}
	contRate := 0.0
	if len(contents) > 0 {
		contRate = geolib.Round(float64(contDone)/float64(len(contents)), 3)
	}

	coverage := map[string]any{
		"channel_total":   len(channels),
		"channel_covered": chCovered,
		"channel_rate":    chRate,
		"p0p1_total":      p0p1Tot,
		"p0p1_covered":    p0p1Cov,
		"content_total":   len(contents),
		"content_done":    contDone,
		"content_rate":    contRate,
		"content_gap":     contGap,
	}

	roadmap := []map[string]any{
		{"window": "0–30 天", "focus": "地基", "items": append(p0Names, "承接品牌验证与价格类问题的页面")},
		{"window": "30–60 天", "focus": "高杠杆渠道 + 内容矩阵", "items": append(p1Names, "推荐/比较/替代类内容各 1–2 篇")},
		{"window": "60–90 天", "focus": "扩量与闭环", "items": append(p2Names, "场景/风险类内容补齐", "监测跑满 6 期并复盘")},
	}

	data := map[string]any{
		"slug":         slug,
		"generated_at": geolib.NowISO(),
		"market":       market,
		"channels":     channels,
		"contents":     contents,
		"coverage":     coverage,
		"roadmap":      roadmap,
	}
	_ = st.States().SetState(ctx, slug, store.StateBlueprint, data)
	geolib.Info(fmt.Sprintf("建设蓝图：%d/%d 渠道已覆盖，内容 %d/%d 已成稿",
		chCovered, len(channels), contDone, len(contents)))
	return data
}

func contains(arr []string, target string) bool {
	for _, s := range arr {
		if s == target {
			return true
		}
	}
	return false
}
