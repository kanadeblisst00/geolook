package geolib

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kanadeblisst00/geolook/internal/store"
)

var (
	Root = findRoot()
	Work = filepath.Join(Root, "work")

	Stdout io.Writer = os.Stdout
	Stderr io.Writer = os.Stderr

	ExitFunc = func(code int, _ string) {
		os.Exit(code)
	}
	SleepFunc = time.Sleep
)

type ExitError struct {
	Code int
	Msg  string
}

func (e ExitError) Error() string { return e.Msg }

func findRoot() string {
	if env := strings.TrimSpace(os.Getenv("GEOLOOK_ROOT")); env != "" {
		return env
	}
	candidates := make([]string, 0, 4)
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Dir(exe))
	}
	for _, start := range candidates {
		cur := start
		for i := 0; i < 6; i++ {
			if fileExists(filepath.Join(cur, "references", "method.md")) ||
				fileExists(filepath.Join(cur, "go.mod")) {
				return cur
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return cwd
	}
	return "."
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// LoadBootstrapEnv reads bootstrap variables (DATABASE_URL, GEOLOOK_*) from <Root>/.env
// without overriding already-set environment variables or loading API keys.
func LoadBootstrapEnv(path string) {
	p := path
	if p == "" {
		p = filepath.Join(Root, ".env")
	}
	for k, v := range store.ParseEnvFile(p) {
		if !store.BootstrapEnvKeys[k] && !strings.HasPrefix(k, "GEOLOOK_") {
			continue
		}
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
}

const (
	UA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/124.0 Safari/537.36 geo-skill/1.0"
	UA_BROWSER = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	MaxBytes = 4_000_000
)

func NowISO() string {
	return time.Now().Format("2006-01-02T15:04:05-07:00")
}

func Today() string {
	return time.Now().Format("2006-01-02")
}

var (
	reSchemePrefix = regexp.MustCompile(`^https?://`)
	reSlugNonWord  = regexp.MustCompile(`[^a-z0-9\x{4e00}-\x{9fff}]+`)
	SlugOK         = regexp.MustCompile(`^[a-z0-9\x{4e00}-\x{9fff}][a-z0-9\x{4e00}-\x{9fff}-]{0,47}$`)
)

func Slugify(text string) string {
	s := strings.ToLower(strings.TrimSpace(text))
	s = reSchemePrefix.ReplaceAllString(s, "")
	s = reSlugNonWord.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	runes := []rune(s)
	if len(runes) > 48 {
		s = string(runes[:48])
	}
	if s == "" {
		return "project"
	}
	return s
}

func Die(msg string, codes ...int) {
	code := 1
	if len(codes) > 0 {
		code = codes[0]
	}
	fmt.Fprintf(Stderr, "[geo] 错误：%s\n", msg)
	ExitFunc(code, msg)
}

func Info(msg string) {
	fmt.Fprintf(Stderr, "[geo] %s\n", msg)
}

func ProjectDir(slug string) string {
	if !SlugOK.MatchString(slug) {
		Die(fmt.Sprintf("非法项目标识：%q", slug))
	}
	return filepath.Join(Work, slug)
}

func ProjectLock(slug string, fn func() error) error {
	if !SlugOK.MatchString(slug) {
		Die(fmt.Sprintf("非法项目标识：%q", slug))
	}
	return store.MustDefault().WithProjectLock(context.Background(), slug, func(_ context.Context) error {
		return fn()
	})
}

func LoadConfig(slug string) map[string]any {
	if !SlugOK.MatchString(slug) {
		Die(fmt.Sprintf("非法项目标识：%q", slug))
	}
	cfg, err := store.MustDefault().Projects().GetConfig(context.Background(), slug)
	if err != nil {
		Die(fmt.Sprintf("读取项目配置失败 %s: %v", slug, err))
		return nil
	}
	if cfg == nil {
		Die(fmt.Sprintf("找不到项目 %s，先运行：geolook init --url <网址>", slug))
		return nil
	}
	return cfg
}

func HasSite(cfg map[string]any) bool {
	if cfg == nil {
		return false
	}
	brand, _ := cfg["brand"].(map[string]any)
	if brand == nil {
		return false
	}
	site, _ := brand["site"].(string)
	return strings.TrimSpace(site) != ""
}

func MarshalJSONIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

func MarshalJSONCompact(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

func SaveConfig(slug string, cfg map[string]any) error {
	if !SlugOK.MatchString(slug) {
		Die(fmt.Sprintf("非法项目标识：%q", slug))
	}
	return store.MustDefault().Projects().SaveConfig(context.Background(), slug, cfg)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tf, err := os.CreateTemp(dir, ".geolook-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tf.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tf.Write(data); err != nil {
		_ = tf.Close()
		return err
	}
	if err := tf.Chmod(perm); err != nil {
		_ = tf.Close()
		return err
	}
	if err := tf.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func WriteJSON(path string, data any) error {
	b, err := MarshalJSONIndent(data)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b, 0o644)
}

func ReadJSON(path string, def any) any {
	data, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		Info(fmt.Sprintf("警告：%s 已损坏，使用默认值", path))
		return def
	}
	return out
}

func ReadJSONInto(path string, target any) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if err := json.Unmarshal(data, target); err != nil {
		Info(fmt.Sprintf("警告：%s 已损坏，使用默认值", path))
		return false
	}
	return true
}

func WriteJSONL[T any](path string, rows []T) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tf, err := os.CreateTemp(dir, ".geolook-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tf.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	w := bufio.NewWriter(tf)
	for _, r := range rows {
		b, err := MarshalJSONCompact(r)
		if err != nil {
			_ = tf.Close()
			return err
		}
		if _, err := w.Write(b); err != nil {
			_ = tf.Close()
			return err
		}
		if err := w.WriteByte('\n'); err != nil {
			_ = tf.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		_ = tf.Close()
		return err
	}
	if err := tf.Chmod(0o644); err != nil {
		_ = tf.Close()
		return err
	}
	if err := tf.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func ReadJSONL(path string) []map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err == nil {
			out = append(out, row)
		}
	}
	return out
}

// ---------------------------------------------------------------- HTTP

var (
	SkipExt = regexp.MustCompile(`(?i)\.(zip|gz|tgz|bz2|7z|rar|dmg|pkg|exe|msi|apk|ipa|deb|rpm|bin|iso|mp4|mov|avi|mkv|mp3|wav|flac|png|jpe?g|gif|webp|svg|ico|bmp|tiff|woff2?|ttf|eot|css|js|csv|xlsx?|docx?|pptx?|pdf)(\?|$)`)
	SkipPath = regexp.MustCompile(`(?i)/(downloads?|dl|releases?|assets|static|cdn)/`)
	reCharset = regexp.MustCompile(`(?i)charset=["']?([\w\-]+)`)
)

type FetchResult struct {
	URL        string  `json:"url"`
	FinalURL   string  `json:"final_url"`
	Status     int     `json:"status"`
	HTML       string  `json:"html"`
	ContentType string `json:"content_type"`
	XRobotsTag string  `json:"x_robots_tag"`
	Elapsed    float64 `json:"elapsed"`
	Error      *string `json:"error"`
	UAFallback bool    `json:"ua_fallback,omitempty"`
}

var (
	HTTPClient = &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{},
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
	HTTPDoFunc func(req *http.Request) (*http.Response, error)
)

func doHTTP(req *http.Request, timeoutSec int) (*http.Response, error) {
	if HTTPDoFunc != nil {
		return HTTPDoFunc(req)
	}
	c := &http.Client{
		Timeout:   time.Duration(timeoutSec) * time.Second,
		Transport: HTTPClient.Transport,
	}
	return c.Do(req)
}

func IsFetchable(rawURL string) bool {
	if SkipExt.MatchString(rawURL) || SkipPath.MatchString(rawURL) {
		return false
	}
	trimmed := strings.TrimRight(rawURL, "/")
	tail := trimmed
	if idx := strings.LastIndexByte(trimmed, '/'); idx >= 0 {
		tail = trimmed[idx+1:]
	}
	tail = strings.ToLower(tail)
	return tail != "download" && tail != "dl"
}

func errPtr(s string) *string {
	return &s
}

func Fetch(rawURL string, timeout int, retries int, ua string) FetchResult {
	if timeout <= 0 {
		timeout = 12
	}
	if !IsFetchable(rawURL) {
		return FetchResult{
			URL:      rawURL,
			FinalURL: rawURL,
			Status:   0,
			HTML:     "",
			Error:    errPtr("跳过：不是网页（下载/媒体/静态资源）"),
		}
	}
	last := ""
	var uaPlan []string
	if ua == "" {
		uaPlan = []string{UA, UA_BROWSER}
	} else {
		uaPlan = []string{ua}
	}
	for uaIdx, curUA := range uaPlan {
		for attempt := 0; attempt <= retries; attempt++ {
			t0 := time.Now()
			req, err := http.NewRequest(http.MethodGet, rawURL, nil)
			if err != nil {
				last = fmt.Sprintf("RequestError: %v", err)
				if attempt < retries {
					SleepFunc(1500 * time.Millisecond)
				}
				continue
			}
			req.Header.Set("User-Agent", curUA)
			req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
			if uaIdx > 0 {
				req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
			}
			resp, err := doHTTP(req, timeout)
			if err != nil {
				last = classifyHTTPError(err)
				if attempt < retries {
					SleepFunc(1500 * time.Millisecond)
				}
				continue
			}
			if (resp.StatusCode >= 500 || resp.StatusCode == 429) && attempt < retries {
				resp.Body.Close()
				SleepFunc(1500 * time.Millisecond)
				continue
			}
			if (resp.StatusCode == 403 || resp.StatusCode == 406) && uaIdx+1 < len(uaPlan) {
				resp.Body.Close()
				last = fmt.Sprintf("HTTP %d（默认 UA 被拦）", resp.StatusCode)
				break
			}
			finalURL := rawURL
			if resp.Request != nil && resp.Request.URL != nil {
				finalURL = resp.Request.URL.String()
			}
			ctype := resp.Header.Get("Content-Type")
			xrobots := resp.Header.Get("X-Robots-Tag")
			if ctype != "" {
				low := strings.ToLower(ctype)
				if !strings.Contains(low, "html") && !strings.Contains(low, "text/plain") && !strings.Contains(low, "xml") {
					resp.Body.Close()
					head := strings.SplitN(ctype, ";", 2)[0]
					return FetchResult{
						URL:         rawURL,
						FinalURL:    finalURL,
						Status:      resp.StatusCode,
						ContentType: ctype,
						XRobotsTag:  xrobots,
						Elapsed:     Round(time.Since(t0).Seconds(), 2),
						Error:       errPtr(fmt.Sprintf("跳过非网页内容（%s）", head)),
					}
				}
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, MaxBytes))
			resp.Body.Close()
			text := decodeBody(raw, ctype)
			return FetchResult{
				URL:         rawURL,
				FinalURL:    finalURL,
				Status:      resp.StatusCode,
				HTML:        text,
				ContentType: ctype,
				XRobotsTag:  xrobots,
				Elapsed:     Round(time.Since(t0).Seconds(), 2),
				Error:       nil,
				UAFallback:  uaIdx > 0,
			}
		}
	}
	return FetchResult{
		URL:      rawURL,
		FinalURL: rawURL,
		Status:   0,
		Error:    errPtr(last),
	}
}

func classifyHTTPError(err error) string {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "x509") || strings.Contains(low, "tls") || strings.Contains(low, "certificate"):
		return "SSLError: " + msg
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return "ReadTimeout: " + msg
	default:
		return "ConnectionError: " + msg
	}
}

func decodeBody(raw []byte, ctype string) string {
	// Check UTF-8 validity; fallback replacement already handled by strings.ToValidUTF8 if needed.
	_ = ctype
	if utf8.Valid(raw) {
		return string(raw)
	}
	return strings.ToValidUTF8(string(raw), "\ufffd")
}

func FetchText(rawURL string, timeouts ...int) string {
	timeout := 8
	if len(timeouts) > 0 && timeouts[0] > 0 {
		timeout = timeouts[0]
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", UA)
	resp, err := doHTTP(req, timeout)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes))
	if err != nil {
		return ""
	}
	return decodeBody(raw, resp.Header.Get("Content-Type"))
}

// ---------------------------------------------------------------- robots.txt

type RobotsRule struct {
	Allow bool
	Path  string
}

type RobotsGroup struct {
	Agents []string
	Rules  []RobotsRule
}

func RobotsParse(txt string) []RobotsGroup {
	groups := make([]RobotsGroup, 0)
	curIdx := -1
	lastWasAgent := false
	for _, raw := range strings.Split(strings.ReplaceAll(txt, "\r\n", "\n"), "\n") {
		if idx := strings.IndexByte(raw, '#'); idx >= 0 {
			raw = raw[:idx]
		}
		line := strings.TrimSpace(raw)
		if line == "" || !strings.Contains(line, ":") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		field := strings.ToLower(strings.TrimSpace(line[:colon]))
		value := strings.TrimSpace(line[colon+1:])
		switch field {
		case "user-agent":
			if curIdx == -1 || !lastWasAgent {
				groups = append(groups, RobotsGroup{
					Agents: make([]string, 0),
					Rules:  make([]RobotsRule, 0),
				})
				curIdx = len(groups) - 1
			}
			groups[curIdx].Agents = append(groups[curIdx].Agents, strings.ToLower(value))
			lastWasAgent = true
		case "allow", "disallow":
			lastWasAgent = false
			if curIdx != -1 && value != "" {
				groups[curIdx].Rules = append(groups[curIdx].Rules, RobotsRule{
					Allow: field == "allow",
					Path:  value,
				})
			}
		default:
			lastWasAgent = false
		}
	}
	return groups
}

var robotsRxCache sync.Map

func robotsRuleRx(pattern string) *regexp.Regexp {
	if cached, ok := robotsRxCache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	rx := regexp.QuoteMeta(pattern)
	rx = strings.ReplaceAll(rx, `\*`, `.*`)
	if strings.HasSuffix(rx, `\$`) {
		rx = rx[:len(rx)-2] + `$`
	}
	re, err := regexp.Compile("^" + rx)
	if err != nil {
		re = regexp.MustCompile("^$")
	}
	robotsRxCache.Store(pattern, re)
	return re
}

func robotsRuleMatch(pattern, path string) bool {
	if !strings.ContainsAny(pattern, "*$") {
		return strings.HasPrefix(path, pattern)
	}
	return robotsRuleRx(pattern).MatchString(path)
}

func RobotsDecision(groups []RobotsGroup, ua string, path string) (bool, string) {
	uaL := strings.ToLower(ua)
	var specific *RobotsGroup
	specLen := -1
	var wildcard *RobotsGroup
	for i := range groups {
		g := &groups[i]
		for _, a := range g.Agents {
			if a == "*" {
				if wildcard == nil {
					wildcard = g
				}
			} else if a != "" && (strings.Contains(uaL, a) || strings.Contains(a, uaL)) && len(a) > specLen {
				specific = g
				specLen = len(a)
			}
		}
	}
	g := specific
	if g == nil {
		g = wildcard
	}
	if g == nil {
		return true, ""
	}
	if path == "" {
		path = "/"
	}
	matchLen := -1
	allowed := true
	rule := ""
	for _, r := range g.Rules {
		if robotsRuleMatch(r.Path, path) {
			plen := utf8.RuneCountInString(r.Path)
			if plen > matchLen || (plen == matchLen && r.Allow && !allowed) {
				matchLen = plen
				allowed = r.Allow
				if r.Allow {
					rule = "Allow: " + r.Path
				} else {
					rule = "Disallow: " + r.Path
				}
			}
		}
	}
	return allowed, rule
}

func SameSite(a, b string) bool {
	pa, errA := url.Parse(a)
	pb, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	ha := strings.TrimPrefix(strings.ToLower(pa.Host), "www.")
	hb := strings.TrimPrefix(strings.ToLower(pb.Host), "www.")
	return ha == hb || strings.HasSuffix(ha, "."+hb) || strings.HasSuffix(hb, "."+ha)
}

var TrackingParams = map[string]bool{
	"fbclid": true, "gclid": true, "dclid": true, "msclkid": true,
	"igshid": true, "mc_cid": true, "mc_eid": true, "ref": true,
	"spm": true, "scm": true,
}

func NormalizeURL(base, href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	low := strings.ToLower(href)
	if strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") ||
		strings.HasPrefix(low, "javascript:") || strings.HasPrefix(href, "#") {
		return ""
	}
	bu, err := url.Parse(base)
	if err != nil {
		return ""
	}
	hu, err := url.Parse(href)
	if err != nil {
		return ""
	}
	resolved := bu.ResolveReference(hu)
	resolved.Fragment = ""
	if resolved.RawQuery != "" {
		var kept []string
		for _, pair := range strings.Split(resolved.RawQuery, "&") {
			if pair == "" {
				continue
			}
			kRaw := pair
			vRaw := ""
			hasEq := false
			if idx := strings.IndexByte(pair, '='); idx >= 0 {
				kRaw = pair[:idx]
				vRaw = pair[idx+1:]
				hasEq = true
			}
			k, err := url.QueryUnescape(kRaw)
			if err != nil {
				k = kRaw
			}
			kl := strings.ToLower(k)
			if strings.HasPrefix(kl, "utm_") || TrackingParams[kl] {
				continue
			}
			v, err := url.QueryUnescape(vRaw)
			if err != nil {
				v = vRaw
			}
			if hasEq {
				kept = append(kept, url.QueryEscape(k)+"="+url.QueryEscape(v))
			} else {
				kept = append(kept, url.QueryEscape(k)+"=")
			}
		}
		resolved.RawQuery = strings.Join(kept, "&")
	}
	return resolved.String()
}

func Round(val float64, decimals int) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return val
	}
	if decimals <= 0 {
		return math.RoundToEven(val)
	}
	s := strconv.FormatFloat(val, 'f', decimals, 64)
	r, err := strconv.ParseFloat(s, 64)
	if err != nil {
		pow := math.Pow10(decimals)
		return math.RoundToEven(val*pow) / pow
	}
	return r
}

// Map helpers for working with dynamic JSON objects cleanly.
func Str(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok && v != nil {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprintf("%v", v)
	}
	return ""
}

func IntVal(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func FloatVal(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}

func BoolVal(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func SliceStr(v any) []string {
	if v == nil {
		return []string{}
	}
	switch arr := v.(type) {
	case []string:
		return append([]string(nil), arr...)
	case []any:
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if item == nil {
				continue
			}
			out = append(out, fmt.Sprintf("%v", item))
		}
		return out
	}
	return []string{}
}

func MapVal(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	return v
}
