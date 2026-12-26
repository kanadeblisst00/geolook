package publish

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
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
	"time"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

type CfgField struct {
	Key  string
	Hint string
}

type Guide struct {
	URL   string   `json:"url"`
	Steps []string `json:"steps"`
}

type Publisher struct {
	Code   string
	Name   string
	Market string
	Env    []string
	Cfg    []CfgField
	Note   string
	Guide  Guide
}

var PublisherOrder = []string{"github", "wordpress", "webhook", "wechat_draft", "x", "reddit"}

var Publishers = map[string]Publisher{
	"github": {
		Code: "github", Name: "GitHub 仓库", Market: "general", Env: []string{"GITHUB_TOKEN"},
		Cfg:  []CfgField{{"repo", "owner/repo"}, {"branch", "main"}, {"dir", "docs/geo"}},
		Note: "Contents API 提交 markdown 到你的仓库（配 Pages/静态站即上线）",
		Guide: Guide{
			URL: "https://github.com/settings/tokens",
			Steps: []string{
				"github.com/settings/tokens 生成 Token（Fine-grained 或 classic 勾 repo 权限），只授权目标仓库",
				"GITHUB_TOKEN 填生成的 token；repo 填 owner/repo，dir 是仓库内目录",
				"仓库开 GitHub Pages（Settings→Pages）后，文章提交即上线，URL 记入发布记录",
			},
		},
	},
	"wordpress": {
		Code: "wordpress", Name: "WordPress", Market: "general", Env: []string{"WP_USER", "WP_APP_PASSWORD"},
		Cfg:  []CfgField{{"site_url", "https://blog.example.com"}},
		Note: "REST API 新建草稿文章，登录后台确认后再发布",
		Guide: Guide{
			URL: "https://wordpress.org/documentation/article/application-passwords/",
			Steps: []string{
				"WP 后台 → 用户 → 个人资料 → 底部「应用程序密码」生成一个（需 WP 5.6+）",
				"WP_USER 填登录用户名，WP_APP_PASSWORD 填生成的密码（含空格原样填）",
				"site_url 填站点根地址；发布后是草稿，登录后台确认再对外",
			},
		},
	},
	"webhook": {
		Code: "webhook", Name: "自定义 Webhook", Market: "general", Env: []string{"PUBLISH_WEBHOOK_URL"},
		Cfg:  []CfgField{},
		Note: "POST JSON {title, markdown, html, slug, path} 到你自己的接收端——没有官方 API 的平台用它桥接",
		Guide: Guide{
			URL: "",
			Steps: []string{
				"起一个能收 POST JSON 的 HTTP 端点（自己的服务、n8n、云函数都行）",
				"PUBLISH_WEBHOOK_URL 填端点地址；收到 {title, markdown, html, path}",
				`端点返回 {"url": "..."} 时会记为发布落点链接`,
			},
		},
	},
	"wechat_draft": {
		Code: "wechat_draft", Name: "公众号草稿箱", Market: "cn", Env: []string{"WECHAT_APPID", "WECHAT_APPSECRET"},
		Cfg:  []CfgField{{"thumb_media_id", "永久素材封面 media_id（草稿必需）"}},
		Note: "新建草稿，需在公众号后台预览并群发；服务器 IP 要在白名单",
		Guide: Guide{
			URL: "https://mp.weixin.qq.com",
			Steps: []string{
				"公众号后台 → 设置与开发 → 基本配置：拿 AppID / AppSecret",
				"同页「IP 白名单」加上本机出口 IP（不加会报 40164）",
				"素材库上传一张封面图，拿永久素材 media_id 填 thumb_media_id（草稿必需）",
				"发布后到后台「草稿箱」预览、群发",
			},
		},
	},
	"x": {
		Code: "x", Name: "X（推文引流）", Market: "global", Env: []string{"X_API_KEY", "X_API_SECRET", "X_ACCESS_TOKEN", "X_ACCESS_SECRET"},
		Cfg:  []CfgField{{"link_url", "文章公开链接（留空则自动用该文件最近一次 GitHub/WordPress 发布的 URL）"}},
		Note: "API v2 发一条「标题 + 摘要 + 链接」的推文引流，不是发全文；developer.x.com 建应用取四个凭证",
		Guide: Guide{
			URL: "https://developer.x.com/en/portal/dashboard",
			Steps: []string{
				"developer.x.com 申请开发者账号（Free 档即可发推），创建一个 App",
				"App 的 User authentication settings 里开启 Read and Write 权限",
				"Keys and tokens 页生成四个值：API Key/Secret（Consumer）+ Access Token/Secret",
				"注意：权限改成 Read/Write 之后要重新生成 Access Token，否则仍是只读",
				"link_url 留空时自动用该文件最近一次 GitHub/WordPress 发布的 URL 作回链",
			},
		},
	},
	"reddit": {
		Code: "reddit", Name: "Reddit（全文自帖）", Market: "global", Env: []string{"REDDIT_CLIENT_ID", "REDDIT_CLIENT_SECRET", "REDDIT_USERNAME", "REDDIT_PASSWORD"},
		Cfg:  []CfgField{{"subreddit", "发到哪个 subreddit（不带 r/）"}},
		Note: "script 应用密码授权，markdown 全文作为 self-post；注意目标社区的自我推广规则",
		Guide: Guide{
			URL: "https://www.reddit.com/prefs/apps",
			Steps: []string{
				"reddit.com/prefs/apps → create app → 类型选「script」",
				"REDDIT_CLIENT_ID 是应用名下方那串字符，SECRET 在旁边",
				"用户名密码就是登录凭证；账号开了两步验证会失败，建议用专用账号",
				"subreddit 先用自己的主页社区（u_你的用户名）试发，再进目标社区——先读对方的自我推广规则",
			},
		},
	},
}

func MissingEnv(code string) []string {
	p, ok := Publishers[code]
	if !ok {
		return nil
	}
	miss := make([]string, 0)
	for _, e := range p.Env {
		if os.Getenv(e) == "" {
			miss = append(miss, e)
		}
	}
	return miss
}

func pubCfg(slug, code string) map[string]any {
	cfg := geolib.LoadConfig(slug)
	pub := geolib.MapVal(cfg, "publishing")
	c := geolib.MapVal(pub, code)
	if c == nil {
		return map[string]any{}
	}
	return c
}

var (
	reComment    = regexp.MustCompile(`(?s)<!--.*?-->`)
	reBold       = regexp.MustCompile(`\*\*(.+?)\*\*`)
	reInlineCode = regexp.MustCompile("`([^`]+)`")
	reLink       = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	reHead     = regexp.MustCompile(`(#{1,6})\s+(.*)`)
	reListBullet = regexp.MustCompile(`^\s*[-*]\s+(.*)`)
	reListNum    = regexp.MustCompile(`^\s*\d+[.、]\s+(.*)`)
	reMultiWS    = regexp.MustCompile(`\s+`)
	reH1Line     = regexp.MustCompile(`(?m)^#\s+(.+)$`)
)

func safeLinkURL(raw string) string {
	u := strings.TrimSpace(raw)
	low := strings.ToLower(u)
	if strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:") || strings.HasPrefix(low, "data:") {
		return "#"
	}
	return strings.ReplaceAll(u, `"`, "&quot;")
}

func MD2HTML(md string) string {
	md = reComment.ReplaceAllString(md, "")
	var out []string
	inCode := false
	inList := false

	inline := func(s string) string {
		s = strings.ReplaceAll(s, "&", "&amp;")
		s = strings.ReplaceAll(s, "<", "&lt;")
		s = strings.ReplaceAll(s, ">", "&gt;")
		s = reInlineCode.ReplaceAllString(s, "<code>$1</code>")
		s = reBold.ReplaceAllString(s, "<strong>$1</strong>")
		s = reLink.ReplaceAllStringFunc(s, func(m string) string {
			sub := reLink.FindStringSubmatch(m)
			if len(sub) < 3 {
				return m
			}
			return fmt.Sprintf(`<a href="%s">%s</a>`, safeLinkURL(sub[2]), sub[1])
		})
		return s
	}

	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			if inCode {
				out = append(out, "</code></pre>")
			} else {
				out = append(out, "<pre><code>")
			}
			inCode = !inCode
			continue
		}
		if inCode {
			s := strings.ReplaceAll(line, "&", "&amp;")
			s = strings.ReplaceAll(s, "<", "&lt;")
			out = append(out, s)
			continue
		}
		m := reHead.FindStringSubmatch(line)
		var li []string
		if m == nil {
			li = reListBullet.FindStringSubmatch(line)
			if li == nil {
				li = reListNum.FindStringSubmatch(line)
			}
		}
		if inList && li == nil {
			out = append(out, "</ul>")
			inList = false
		}
		if m != nil && strings.HasPrefix(line, m[1]) {
			n := len(m[1]) + 1
			if n > 6 {
				n = 6
			}
			out = append(out, fmt.Sprintf("<h%d>%s</h%d>", n, inline(m[2]), n))
		} else if li != nil {
			if !inList {
				out = append(out, "<ul>")
				inList = true
			}
			out = append(out, "<li>"+inline(li[1])+"</li>")
		} else if strings.TrimSpace(line) != "" {
			out = append(out, "<p>"+inline(strings.TrimSpace(line))+"</p>")
		}
	}
	if inList {
		out = append(out, "</ul>")
	}
	if inCode {
		out = append(out, "</code></pre>")
	}
	return strings.Join(out, "\n")
}

var HTTPDoFunc func(req *http.Request) (*http.Response, error)

func doReq(req *http.Request) (int, []byte, error) {
	if HTTPDoFunc != nil {
		resp, err := HTTPDoFunc(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return resp.StatusCode, b, err
	}
	c := &http.Client{
		Timeout:   30 * time.Second,
		Transport: geolib.HTTPClient.Transport,
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

func escapeGitHubPath(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func pubGithub(cfg map[string]any, text, title, fname string) map[string]any {
	repo := strings.TrimSpace(geolib.Str(cfg, "repo"))
	branch := geolib.Str(cfg, "branch")
	if branch == "" {
		branch = "main"
	}
	if repo == "" || !strings.Contains(repo, "/") {
		return map[string]any{"ok": false, "error": "先在设置里配置 repo（owner/repo）"}
	}
	dir := strings.Trim(geolib.Str(cfg, "dir"), "/")
	path := strings.TrimLeft(dir+"/"+fname, "/")
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/contents/%s", repo, escapeGitHubPath(path))
	tok := os.Getenv("GITHUB_TOKEN")

	body := map[string]any{
		"message": "geo: publish " + title,
		"branch":  branch,
		"content": base64.StdEncoding.EncodeToString([]byte(text)),
	}
	req0, err := http.NewRequest(http.MethodGet, apiURL+"?ref="+url.QueryEscape(branch), nil)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req0.Header.Set("Authorization", "Bearer "+tok)
	req0.Header.Set("Accept", "application/vnd.github+json")
	if st, raw, err := doReq(req0); err == nil && st == 200 {
		var d map[string]any
		if json.Unmarshal(raw, &d) == nil {
			if sha := geolib.Str(d, "sha"); sha != "" {
				body["sha"] = sha
			}
		}
	}
	jb, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPut, apiURL, bytes.NewReader(jb))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	st, raw, err := doReq(req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if st == 200 || st == 201 {
		var d map[string]any
		_ = json.Unmarshal(raw, &d)
		c := geolib.MapVal(d, "content")
		return map[string]any{"ok": true, "url": geolib.Str(c, "html_url")}
	}
	return map[string]any{"ok": false, "error": fmt.Sprintf("HTTP %d: %s", st, truncStr(string(raw), 200))}
}

func pubWordpress(cfg map[string]any, text, title, _ string) map[string]any {
	site := strings.TrimRight(geolib.Str(cfg, "site_url"), "/")
	if site == "" {
		return map[string]any{"ok": false, "error": "先在设置里配置 site_url"}
	}
	jb, _ := json.Marshal(map[string]any{"title": title, "content": MD2HTML(text), "status": "draft"})
	req, err := http.NewRequest(http.MethodPost, site+"/wp-json/wp/v2/posts", bytes.NewReader(jb))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req.SetBasicAuth(os.Getenv("WP_USER"), os.Getenv("WP_APP_PASSWORD"))
	req.Header.Set("Content-Type", "application/json")
	st, raw, err := doReq(req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if st == 201 {
		var d map[string]any
		_ = json.Unmarshal(raw, &d)
		return map[string]any{"ok": true, "url": geolib.Str(d, "link"), "note": "已建为草稿，到 WordPress 后台确认发布"}
	}
	return map[string]any{"ok": false, "error": fmt.Sprintf("HTTP %d: %s", st, truncStr(string(raw), 200))}
}

func pubWechat(cfg map[string]any, text, title, _ string) map[string]any {
	thumb := geolib.Str(cfg, "thumb_media_id")
	if thumb == "" {
		return map[string]any{"ok": false, "error": "缺封面：先在设置里配置 thumb_media_id（永久素材）"}
	}
	q := url.Values{"grant_type": {"client_credential"}, "appid": {os.Getenv("WECHAT_APPID")}, "secret": {os.Getenv("WECHAT_APPSECRET")}}
	req0, err := http.NewRequest(http.MethodGet, "https://api.weixin.qq.com/cgi-bin/token?"+q.Encode(), nil)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	_, raw0, err := doReq(req0)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var tr map[string]any
	_ = json.Unmarshal(raw0, &tr)
	tok := geolib.Str(tr, "access_token")
	if tok == "" {
		return map[string]any{"ok": false, "error": fmt.Sprintf("取 token 失败：%v", tr["errmsg"])}
	}
	art := map[string]any{
		"title":          truncStr(title, 60),
		"content":        MD2HTML(text),
		"thumb_media_id": thumb,
		"digest":         truncStr(reMultiWS.ReplaceAllString(text, " "), 100),
	}
	jb, _ := geolib.MarshalJSONCompact(map[string]any{"articles": []any{art}})
	req, err := http.NewRequest(http.MethodPost, "https://api.weixin.qq.com/cgi-bin/draft/add?access_token="+url.QueryEscape(tok), bytes.NewReader(jb))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	_, raw, err := doReq(req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var r map[string]any
	_ = json.Unmarshal(raw, &r)
	if geolib.Str(r, "media_id") != "" {
		return map[string]any{"ok": true, "url": "", "note": "已进草稿箱，到公众号后台预览群发"}
	}
	return map[string]any{"ok": false, "error": fmt.Sprintf("draft/add 失败：%v", r["errmsg"])}
}

func pubWebhook(cfg map[string]any, text, title, fname string) map[string]any {
	jb, _ := json.Marshal(map[string]any{
		"title": title, "markdown": text, "html": MD2HTML(text), "slug": geolib.Str(cfg, "_slug"), "path": fname,
	})
	req, err := http.NewRequest(http.MethodPost, os.Getenv("PUBLISH_WEBHOOK_URL"), bytes.NewReader(jb))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	st, raw, err := doReq(req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if st >= 200 && st < 300 {
		u := ""
		var d map[string]any
		if json.Unmarshal(raw, &d) == nil {
			u = geolib.Str(d, "url")
		}
		return map[string]any{"ok": true, "url": u}
	}
	return map[string]any{"ok": false, "error": fmt.Sprintf("HTTP %d: %s", st, truncStr(string(raw), 200))}
}

func rfc3986Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func OAuth1HeaderWithParams(method, rawURL, ck, cs, tk, ts, timestamp, nonce string) string {
	p := map[string]string{
		"oauth_consumer_key":     ck,
		"oauth_token":            tk,
		"oauth_signature_method": "HMAC-SHA1",
		"oauth_version":          "1.0",
		"oauth_timestamp":        timestamp,
		"oauth_nonce":            nonce,
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	kv := make([]string, 0, len(keys))
	for _, k := range keys {
		kv = append(kv, rfc3986Escape(k)+"="+rfc3986Escape(p[k]))
	}
	base := strings.ToUpper(method) + "&" + rfc3986Escape(rawURL) + "&" + rfc3986Escape(strings.Join(kv, "&"))
	key := rfc3986Escape(cs) + "&" + rfc3986Escape(ts)
	mac := hmac.New(sha1.New, []byte(key))
	_, _ = mac.Write([]byte(base))
	p["oauth_signature"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))

	keys = append(keys, "oauth_signature")
	sort.Strings(keys)
	hdrParts := make([]string, 0, len(keys))
	for _, k := range keys {
		hdrParts = append(hdrParts, fmt.Sprintf(`%s="%s"`, rfc3986Escape(k), rfc3986Escape(p[k])))
	}
	return "OAuth " + strings.Join(hdrParts, ", ")
}

func OAuth1Header(method, rawURL, ck, cs, tk, ts string) string {
	nb := make([]byte, 16)
	_, _ = rand.Read(nb)
	return OAuth1HeaderWithParams(method, rawURL, ck, cs, tk, ts,
		fmt.Sprintf("%d", time.Now().Unix()), hex.EncodeToString(nb))
}

func latestPublicURL(recs []map[string]any, fname string) string {
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		plat := geolib.Str(r, "platform")
		if geolib.BoolVal(r, "ok") && geolib.Str(r, "url") != "" &&
			strings.HasSuffix(geolib.Str(r, "path"), fname) &&
			(plat == "github" || plat == "wordpress" || plat == "webhook") {
			return geolib.Str(r, "url")
		}
	}
	return ""
}

func XLen(s string) int {
	n := 0
	for _, r := range s {
		if r > 0x2E80 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func XTrim(s string, budget int) string {
	var out []rune
	used := 0
	for _, r := range s {
		w := 1
		if r > 0x2E80 {
			w = 2
		}
		if used+w > budget {
			break
		}
		out = append(out, r)
		used += w
	}
	return string(out)
}

func pubX(cfg map[string]any, text, title, fname string) map[string]any {
	link := strings.TrimSpace(geolib.Str(cfg, "link_url"))
	if link == "" {
		recs, _ := cfg["_records"].([]map[string]any)
		link = latestPublicURL(recs, fname)
	}
	para := ""
	for _, ln := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		if t != "" && !strings.HasPrefix(t, "#") {
			para = t
			break
		}
	}
	budget := 280 - 2
	if link != "" {
		budget -= 25
	}
	tweet := XTrim(title, budget)
	room := budget - XLen(tweet) - 2
	if para != "" && room > 40 {
		tweet += "\n\n" + XTrim(para, room)
	}
	if link != "" {
		tweet += "\n" + link
	}
	hdr := OAuth1Header("POST", "https://api.x.com/2/tweets",
		os.Getenv("X_API_KEY"), os.Getenv("X_API_SECRET"),
		os.Getenv("X_ACCESS_TOKEN"), os.Getenv("X_ACCESS_SECRET"))
	jb, _ := json.Marshal(map[string]any{"text": tweet})
	req, err := http.NewRequest(http.MethodPost, "https://api.x.com/2/tweets", bytes.NewReader(jb))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req.Header.Set("Authorization", hdr)
	req.Header.Set("Content-Type", "application/json")
	st, raw, err := doReq(req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if st == 201 {
		var d map[string]any
		_ = json.Unmarshal(raw, &d)
		tid := geolib.Str(geolib.MapVal(d, "data"), "id")
		u := ""
		if tid != "" {
			u = "https://x.com/i/web/status/" + tid
		}
		note := ""
		if link == "" {
			note = "未带回链（该文件还没有长文渠道的公开 URL）"
		}
		return map[string]any{"ok": true, "url": u, "note": note}
	}
	return map[string]any{"ok": false, "error": fmt.Sprintf("HTTP %d: %s", st, truncStr(string(raw), 200))}
}

func pubReddit(cfg map[string]any, text, title, _ string) map[string]any {
	sub := strings.TrimPrefix(strings.TrimSpace(geolib.Str(cfg, "subreddit")), "r/")
	if sub == "" {
		return map[string]any{"ok": false, "error": "先在设置里配置 subreddit"}
	}
	ua := "geolook-publisher/0.1 by " + os.Getenv("REDDIT_USERNAME")
	form0 := url.Values{
		"grant_type": {"password"},
		"username":   {os.Getenv("REDDIT_USERNAME")},
		"password":   {os.Getenv("REDDIT_PASSWORD")},
	}
	req0, err := http.NewRequest(http.MethodPost, "https://www.reddit.com/api/v1/access_token", strings.NewReader(form0.Encode()))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req0.SetBasicAuth(os.Getenv("REDDIT_CLIENT_ID"), os.Getenv("REDDIT_CLIENT_SECRET"))
	req0.Header.Set("User-Agent", ua)
	req0.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	st0, raw0, err := doReq(req0)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var tokData map[string]any
	_ = json.Unmarshal(raw0, &tokData)
	tok := geolib.Str(tokData, "access_token")
	if st0 != 200 || tok == "" {
		return map[string]any{"ok": false, "error": fmt.Sprintf("取 token 失败 HTTP %d: %s", st0, truncStr(string(raw0), 150))}
	}

	form1 := url.Values{
		"sr": {sub}, "kind": {"self"}, "title": {title}, "text": {text}, "api_type": {"json"},
	}
	req1, err := http.NewRequest(http.MethodPost, "https://oauth.reddit.com/api/submit", strings.NewReader(form1.Encode()))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req1.Header.Set("Authorization", "bearer "+tok)
	req1.Header.Set("User-Agent", ua)
	req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	st1, raw1, err := doReq(req1)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var r1 map[string]any
	_ = json.Unmarshal(raw1, &r1)
	j := geolib.MapVal(r1, "json")
	errs, _ := j["errors"].([]any)
	if st1 == 200 && len(errs) == 0 {
		return map[string]any{"ok": true, "url": geolib.Str(geolib.MapVal(j, "data"), "url")}
	}
	var errMsgs []string
	for _, e := range errs {
		if arr, ok := e.([]any); ok {
			var parts []string
			for _, p := range arr {
				parts = append(parts, fmt.Sprintf("%v", p))
			}
			errMsgs = append(errMsgs, strings.Join(parts, "/"))
		}
	}
	errStr := strings.Join(errMsgs, "; ")
	if errStr == "" {
		errStr = fmt.Sprintf("HTTP %d", st1)
	}
	return map[string]any{"ok": false, "error": truncStr(errStr, 200)}
}

func readSource(slug, rel string) (string, string, error) {
	pdir, err := filepath.Abs(geolib.ProjectDir(slug))
	if err != nil {
		return "", "", err
	}
	target, err := filepath.Abs(filepath.Join(pdir, rel))
	if err != nil {
		return "", "", err
	}
	if realP, err := filepath.EvalSymlinks(pdir); err == nil {
		pdir = realP
	}
	if realT, err := filepath.EvalSymlinks(target); err == nil {
		target = realT
	}
	allowed := false
	for _, sub := range []string{"content", "assets"} {
		base := filepath.Join(pdir, sub)
		if strings.HasPrefix(target, base+string(filepath.Separator)) || target == base {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", "", fmt.Errorf("只允许发布 content/ 或 assets/ 下的文件")
	}
	b, err := os.ReadFile(target)
	if err != nil {
		return "", "", err
	}
	return string(b), filepath.Base(target), nil
}

func titleOf(text, fname string) string {
	if m := reH1Line.FindStringSubmatch(text); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	ext := filepath.Ext(fname)
	return strings.TrimSuffix(fname, ext)
}

func Records(slug string) []map[string]any {
	raw, ok, _ := store.MustDefault().States().GetState(context.Background(), slug, store.StatePublish)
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

func Publish(slug, code, rel, title string) map[string]any {
	p, ok := Publishers[code]
	if !ok {
		return map[string]any{"ok": false, "error": "未知渠道 " + code}
	}
	if miss := MissingEnv(code); len(miss) > 0 {
		return map[string]any{"ok": false, "error": "缺凭证：" + strings.Join(miss, "、")}
	}
	text, fname, err := readSource(slug, rel)
	if err != nil {
		return map[string]any{"ok": false, "error": "文件不可用：" + rel}
	}
	if title == "" {
		title = titleOf(text, fname)
	}
	cfg := make(map[string]any)
	for k, v := range pubCfg(slug, code) {
		cfg[k] = v
	}
	recs := Records(slug)
	cfg["_records"] = recs
	cfg["_slug"] = slug

	var res map[string]any
	switch code {
	case "github":
		res = pubGithub(cfg, text, title, fname)
	case "wordpress":
		res = pubWordpress(cfg, text, title, fname)
	case "wechat_draft":
		res = pubWechat(cfg, text, title, fname)
	case "webhook":
		res = pubWebhook(cfg, text, title, fname)
	case "x":
		res = pubX(cfg, text, title, fname)
	case "reddit":
		res = pubReddit(cfg, text, title, fname)
	}

	entry := map[string]any{
		"at":            geolib.NowISO(),
		"platform":      code,
		"platform_name": p.Name,
		"path":          rel,
		"title":         title,
		"ok":            geolib.BoolVal(res, "ok"),
		"url":           geolib.Str(res, "url"),
		"note":          geolib.Str(res, "note"),
		"error":         geolib.Str(res, "error"),
	}
	_ = geolib.ProjectLock(slug, func() error {
		rows := append(Records(slug), entry)
		if len(rows) > 200 {
			rows = rows[len(rows)-200:]
		}
		return store.MustDefault().States().SetState(context.Background(), slug, store.StatePublish, rows)
	})
	out := make(map[string]any, len(res)+1)
	for k, v := range res {
		out[k] = v
	}
	out["record"] = entry
	return out
}

func truncStr(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}
