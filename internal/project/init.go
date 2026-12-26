package project

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var DefaultPlatforms = map[string][]string{
	"cn":     {"glm", "doubao", "deepseek", "kimi", "minimax", "nano_ai", "baidu"},
	"global": {"gemini", "openai", "claude", "grok", "perplexity", "chatgpt", "google_aio"},
	"both": {
		"glm", "doubao", "deepseek", "kimi", "minimax", "nano_ai", "baidu",
		"gemini", "openai", "claude", "grok", "perplexity", "chatgpt", "google_aio",
	},
}

type InitOptions struct {
	URL       string
	NoSite    bool
	Materials string
	Name      string
	Slug      string
	Market    string
	MaxPages  int
	Force     bool
}

func InitProject(opts InitOptions) map[string]any {
	if opts.Market == "" {
		opts.Market = "cn"
	}
	if opts.MaxPages <= 0 {
		opts.MaxPages = 25
	}
	noSite := opts.NoSite || strings.TrimSpace(opts.URL) == ""
	var rawURL, host, slug string
	if noSite {
		if strings.TrimSpace(opts.Name) == "" {
			geolib.Die("无站点项目必须用 --name 指定品牌/商品名（没有官网可供推断）")
		}
		slug = opts.Slug
		if slug == "" {
			slug = geolib.Slugify(opts.Name)
		}
	} else {
		rawURL = strings.TrimRight(strings.TrimSpace(opts.URL), "/")
		if !strings.HasPrefix(rawURL, "http") {
			rawURL = "https://" + rawURL
		}
		pu, _ := url.Parse(rawURL)
		if pu != nil {
			host = strings.TrimPrefix(pu.Host, "www.")
		}
		slug = opts.Slug
		if slug == "" {
			first := strings.SplitN(host, ".", 2)[0]
			slug = geolib.Slugify(first)
		}
	}

	pdir := geolib.ProjectDir(slug)
	if !opts.Force {
		if cur, err := store.MustDefault().Projects().GetConfig(context.Background(), slug); err == nil && cur != nil {
			qs, _ := cur["questions"].([]any)
			cs, _ := cur["competitors"].([]any)
			geolib.Die(fmt.Sprintf("项目 `%s` 已存在（问题 %d 题、竞品 %d 个）。换一个 --slug，或确认要清空后加 --force",
				slug, len(qs), len(cs)))
		}
	}

	name := opts.Name
	if name == "" && rawURL != "" {
		res := geolib.Fetch(rawURL, 12, 1, "")
		if res.HTML != "" {
			doc := geolib.ParseHTML(res.HTML)
			title := ""
			if tNode := geolib.FindFirstTag(doc, "title"); tNode != nil {
				title = geolib.GetText(tNode, " ", true)
			}
			t := strings.SplitN(title, "|", 2)[0]
			t = strings.SplitN(t, "-", 2)[0]
			t = strings.SplitN(t, "_", 2)[0]
			t = strings.TrimSpace(t)
			if t == "" {
				t = host
			}
			r := []rune(t)
			if len(r) > 40 {
				r = r[:40]
			}
			name = string(r)
		} else {
			name = host
		}
	}

	plats := DefaultPlatforms[opts.Market]
	if plats == nil {
		plats = DefaultPlatforms["cn"]
	}

	cfg := map[string]any{
		"slug":       slug,
		"created_at": geolib.NowISO(),
		"market":     opts.Market,
		"brand": map[string]any{
			"name":          name,
			"aliases":       []string{},
			"site":          rawURL,
			"products":      []string{},
			"industry":      "",
			"target_users":  "",
			"business_goal": "",
		},
		"competitors": []any{},
		"platforms":   plats,
		"pages":       map[string]any{"seed": []string{}, "max": opts.MaxPages},
		"questions":   []any{},
		"materials":   []any{},
		"targets":     map[string]any{"mention_rate": 0.5, "top3_rate": 0.3, "avg_page_score": 75},
		"notes":       "questions / competitors / aliases 由 Claude 按 SKILL.md 步骤 2 填充",
	}
	_ = geolib.SaveConfig(slug, cfg)
	for _, sub := range []string{"evidence/html", "samples", "reports", "content"} {
		_ = os.MkdirAll(filepath.Join(pdir, sub), 0o755)
	}

	matPath := filepath.Join(pdir, "content", "materials.md")
	materials := strings.TrimSpace(opts.Materials)
	if materials != "" {
		text := materials
		if data, err := os.ReadFile(materials); err == nil {
			text = string(data)
		}
		_ = os.WriteFile(matPath, []byte(text), 0o644)
	} else if noSite {
		if _, err := os.Stat(matPath); os.IsNotExist(err) {
			tmpl := fmt.Sprintf(`# %s · 商品/品牌介绍材料

> 无自有官网的项目，这份材料取代官网正文，是推导品牌事实、竞品与问题库的唯一依据。
> 写得越具体，推导越准；不知道的留空，不要编——bootstrap 会把空缺标成「待确认」。

## 它是什么
（一句话定义：面向谁、属于什么品类、解决什么问题）

## 卖点与关键数字
（规格、价格区间、产能、认证、销量等可核实的事实）

## 目标用户与典型场景

## 已知竞品
（真实存在的品牌名，一行一个）

## 售卖/曝光渠道
（天猫/京东/抖音店铺、小程序、线下门店等）
`, name)
			_ = os.WriteFile(matPath, []byte(tmpl), 0o644)
		}
	}

	fmt.Fprintf(geolib.Stdout, "[geo] 项目已创建：%s（品牌：%s）\n", slug, name)
	if noSite {
		fmt.Fprintln(geolib.Stdout, "[geo] 无站点模式：抓取/体检/站内资产不适用，其余流程照常")
		fmt.Fprintf(geolib.Stdout, "[geo] 下一步：填写 %s 后跑 bootstrap\n", matPath)
	} else {
		fmt.Fprintln(geolib.Stdout, "[geo] 下一步：让 Claude 补全 brand/competitors/questions，再跑 crawl")
	}
	return cfg
}
