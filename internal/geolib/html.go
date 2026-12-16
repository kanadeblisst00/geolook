package geolib

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var (
	dropTags = map[string]bool{
		"script": true, "style": true, "noscript": true, "svg": true,
		"iframe": true, "form": true, "template": true,
		"nav": true, "footer": true, "aside": true,
	}
	reBoiler = regexp.MustCompile(`(?i)(nav|header|footer|sidebar|menu|breadcrumb|cookie|banner|advert)`)
	reMultiNL = regexp.MustCompile(`\n{3,}`)

	CJK       = regexp.MustCompile(`[\x{4e00}-\x{9fff}]`)
	KANA      = regexp.MustCompile(`[\x{3040}-\x{30ff}]`)
	reLatinW  = regexp.MustCompile(`[A-Za-z][A-Za-z'\-]*`)
)

func ParseHTML(raw string) *html.Node {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return &html.Node{Type: html.DocumentNode}
	}
	return doc
}

func FindAllTags(n *html.Node, tag string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode && cur.Data == tag {
			out = append(out, cur)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func FindFirstTag(n *html.Node, tag string) *html.Node {
	if n == nil {
		return nil
	}
	if n.Type == html.ElementNode && n.Data == tag {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := FindFirstTag(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func Attr(n *html.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func HasAttr(n *html.Node, key string) bool {
	if n == nil {
		return false
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return true
		}
	}
	return false
}

// GetText extracts text nodes like BeautifulSoup's get_text(sep, strip=True).
func GetText(n *html.Node, sep string, strip bool) string {
	if n == nil {
		return ""
	}
	var parts []string
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			t := cur.Data
			if strip {
				t = strings.TrimSpace(t)
				if t != "" {
					parts = append(parts, t)
				}
			} else if t != "" {
				parts = append(parts, t)
			}
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(parts, sep)
}

func MainText(doc *html.Node) string {
	if doc == nil {
		return ""
	}
	articles := FindAllTags(doc, "article")
	var body *html.Node
	if len(articles) == 1 {
		body = articles[0]
	}
	if body == nil {
		body = FindFirstTag(doc, "main")
	}
	if body == nil {
		body = FindFirstTag(doc, "body")
	}
	if body == nil {
		body = doc
	}

	var parts []string
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode {
			if cur != body {
				if dropTags[cur.Data] {
					return
				}
				if cls := Attr(cur, "class"); cls != "" && reBoiler.MatchString(cls) {
					return
				}
				if id := Attr(cur, "id"); id != "" && reBoiler.MatchString(id) {
					return
				}
			}
		} else if cur.Type == html.TextNode {
			t := strings.TrimSpace(cur.Data)
			if t != "" {
				parts = append(parts, t)
			}
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(body)
	text := strings.Join(parts, "\n")
	return reMultiNL.ReplaceAllString(text, "\n\n")
}

func isASCIILetter(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func countTextStats(text string) (cjk, kana, latinWords int) {
	inLatin := false
	for _, r := range text {
		if r >= 0x4E00 && r <= 0x9FFF {
			cjk++
			inLatin = false
			continue
		}
		if r >= 0x3040 && r <= 0x30FF {
			kana++
			inLatin = false
			continue
		}
		if isASCIILetter(r) {
			if !inLatin {
				latinWords++
				inLatin = true
			}
			continue
		}
		if inLatin && (r == '\'' || r == '-') {
			continue
		}
		inLatin = false
	}
	return cjk, kana, latinWords
}

func CJKRatio(text string) float64 {
	cjk, _, latin := countTextStats(text)
	total := cjk + latin
	if total == 0 {
		return 0.0
	}
	return Round(float64(cjk)/float64(total), 3)
}

func PageLanguage(text, langAttr string) string {
	if utf8.RuneCountInString(text) < 80 {
		la := strings.ToLower(langAttr)
		switch {
		case strings.HasPrefix(la, "zh"):
			return "zh"
		case strings.HasPrefix(la, "en"):
			return "en"
		case strings.HasPrefix(la, "ja"):
			return "ja"
		default:
			return "unknown"
		}
	}
	cjk, kana, latin := countTextStats(text)
	if kana >= 5 && float64(kana)/float64(kana+cjk) > 0.2 {
		return "ja"
	}
	total := cjk + latin
	r := 0.0
	if total > 0 {
		r = Round(float64(cjk)/float64(total), 3)
	}
	if r >= 0.5 {
		return "zh"
	}
	if r <= 0.1 {
		return "en"
	}
	return "mixed"
}

func WordCount(text string) int {
	cjk, kana, latin := countTextStats(text)
	return int(float64(cjk+kana)/1.6 + float64(latin))
}

func JSONLD(doc *html.Node) []any {
	out := make([]any, 0)
	for _, tag := range FindAllTags(doc, "script") {
		tp := Attr(tag, "type")
		if tp == "" || !strings.Contains(tp, "ld+json") {
			continue
		}
		raw := strings.TrimSpace(GetText(tag, "", false))
		if raw == "" {
			raw = "{}"
		}
		var data any
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			continue
		}
		if arr, ok := data.([]any); ok {
			out = append(out, arr...)
		} else {
			out = append(out, data)
		}
	}
	return out
}

func JSONLDTypes(blocks []any) []string {
	seen := make(map[string]bool)
	addType := func(v any) {
		switch tv := v.(type) {
		case []any:
			for _, x := range tv {
				if x != nil {
					seen[toString(x)] = true
				}
			}
		case []string:
			for _, x := range tv {
				seen[x] = true
			}
		case string:
			if tv != "" {
				seen[tv] = true
			}
		}
	}
	for _, b := range blocks {
		m, ok := b.(map[string]any)
		if !ok {
			continue
		}
		if t, exists := m["@type"]; exists && t != nil {
			addType(t)
		}
		if graph, ok := m["@graph"].([]any); ok {
			for _, item := range graph {
				if sub, ok := item.(map[string]any); ok {
					if st, exists := sub["@type"]; exists && st != nil {
						addType(st)
					}
				}
			}
		}
	}
	types := make([]string, 0, len(seen))
	for t := range seen {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
