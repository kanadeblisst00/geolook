package geolib

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestWriteJSONAtomic(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "x.json")
	if err := WriteJSON(p, map[string]any{"a": 1}); err != nil {
		t.Fatal(err)
	}
	got := ReadJSON(p, nil).(map[string]any)
	if int(got["a"].(float64)) != 1 {
		t.Fatalf("got %#v", got)
	}
	tmps, _ := filepath.Glob(filepath.Join(d, "*.tmp"))
	if len(tmps) != 0 {
		t.Fatalf("unexpected tmp files: %v", tmps)
	}
}

func TestReadJSONCorruptAndMissing(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "x.json")
	_ = os.WriteFile(p, []byte("{broken"), 0o644)
	got := ReadJSON(p, map[string]any{}).(map[string]any)
	if len(got) != 0 {
		t.Fatalf("expected empty map, got %#v", got)
	}
	missing := filepath.Join(d, "nope.json")
	if ReadJSON(missing, nil) != nil {
		t.Fatalf("expected nil for missing")
	}
}

func TestProjectDirTraversal(t *testing.T) {
	origExit := ExitFunc
	defer func() { ExitFunc = origExit }()
	ExitFunc = func(code int, msg string) { panic(ExitError{Code: code, Msg: msg}) }

	for _, bad := range []string{"../x", "/etc", "a/b", ".."} {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic for %q", bad)
				}
			}()
			ProjectDir(bad)
		}()
	}
	if got := ProjectDir("aigclink"); got != filepath.Join(Work, "aigclink") {
		t.Fatalf("got %s", got)
	}
}

func TestMainTextArticles(t *testing.T) {
	doc := ParseHTML("<main><nav>menu</nav><article>the post body</article></main>")
	if got := MainText(doc); got != "the post body" {
		t.Fatalf("got %q", got)
	}
	doc2 := ParseHTML("<main><article>intro section</article><article>steps: 1 2 3</article><article>faq answers</article></main>")
	txt := MainText(doc2)
	for _, piece := range []string{"intro section", "steps: 1 2 3", "faq answers"} {
		if !strings.Contains(txt, piece) {
			t.Fatalf("missing %q in %q", piece, txt)
		}
	}
}

func TestJSONLRoundtripUnicodeLineSeparators(t *testing.T) {
	rows := []map[string]any{
		{"url": "https://a.example/1", "text": "line one\u2028line two"},
		{"url": "https://a.example/2", "text": "para\u2029break"},
		{"url": "https://a.example/3", "text": "next\u0085line"},
		{"url": "https://a.example/4", "text": "vert\u000btab and form\u000cfeed"},
		{"url": "https://a.example/5", "text": "plain"},
	}
	p := filepath.Join(t.TempDir(), "pages.jsonl")
	if err := WriteJSONL(p, rows); err != nil {
		t.Fatal(err)
	}
	got := ReadJSONL(p)
	if len(got) != 5 {
		t.Fatalf("expected 5 rows, got %d", len(got))
	}
	for i := range rows {
		if got[i]["text"] != rows[i]["text"] {
			t.Fatalf("row %d mismatch: %q vs %q", i, got[i]["text"], rows[i]["text"])
		}
	}
}

func TestProjectLock(t *testing.T) {
	storetest.UseTestStore(t, &Work)
	var active, maxSeen, count int32
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := ProjectLock("locktest", func() error {
				cur := atomic.AddInt32(&active, 1)
				if cur > atomic.LoadInt32(&maxSeen) {
					atomic.StoreInt32(&maxSeen, cur)
				}
				atomic.AddInt32(&count, 1)
				time.Sleep(5 * time.Millisecond)
				atomic.AddInt32(&active, -1)
				return nil
			}); err != nil {
				t.Errorf("ProjectLock error: %v", err)
			}
		}()
	}
	wg.Wait()
	if maxSeen != 1 || count != 6 {
		t.Fatalf("expected exclusive lock maxSeen=1 count=6, got maxSeen=%d count=%d", maxSeen, count)
	}
}

func TestRobotsRFC9309(t *testing.T) {
	txt := `
User-agent: *
Disallow: /

User-agent: GPTBot
User-agent: ClaudeBot
Allow: /blog/
Disallow: /blog/private/
`
	groups := RobotsParse(txt)
	if ok, _ := RobotsDecision(groups, "PerplexityBot", "/"); ok {
		t.Fatal("expected PerplexityBot blocked by *")
	}
	if ok, _ := RobotsDecision(groups, "GPTBot", "/blog/post"); !ok {
		t.Fatal("expected GPTBot allowed for /blog/post")
	}
	if ok, _ := RobotsDecision(groups, "ClaudeBot", "/blog/private/secret"); ok {
		t.Fatal("expected ClaudeBot blocked for /blog/private/secret")
	}
}

func TestNormalizeURL(t *testing.T) {
	if got := NormalizeURL("https://example.com/", "/p?utm_source=x&fbclid=y&id=42&gclid=z"); got != "https://example.com/p?id=42" {
		t.Fatalf("got %q", got)
	}
	if got := NormalizeURL("https://example.com/", "https://example.com/a?ref=nav&spm=1.2.3&lang=zh"); got != "https://example.com/a?lang=zh" {
		t.Fatalf("got %q", got)
	}
	if got := NormalizeURL("https://example.com/", "/about#team"); got != "https://example.com/about" {
		t.Fatalf("got %q", got)
	}
}

func TestFetchRetryAndUAFallback(t *testing.T) {
	origDo := HTTPDoFunc
	origSleep := SleepFunc
	defer func() {
		HTTPDoFunc = origDo
		SleepFunc = origSleep
	}()
	SleepFunc = func(_ time.Duration) {}

	var uas []string
	idx := 0
	statuses := []int{403, 200}
	HTTPDoFunc = func(req *http.Request) (*http.Response, error) {
		uas = append(uas, req.Header.Get("User-Agent"))
		st := statuses[idx]
		idx++
		return &http.Response{
			StatusCode: st,
			Header:     http.Header{"Content-Type": []string{"text/html"}},
			Body:       io.NopCloser(bytes.NewReader([]byte("<html>ok</html>"))),
			Request:    req,
		}, nil
	}
	res := Fetch("http://x.test/", 12, 0, "")
	if res.Status != 200 || !res.UAFallback {
		t.Fatalf("unexpected res: %+v", res)
	}
	if len(uas) != 2 || !strings.Contains(uas[0], "geo-skill") || strings.Contains(uas[1], "geo-skill") {
		t.Fatalf("unexpected uas: %v", uas)
	}
}

func TestMainTextAndTextStats(t *testing.T) {
	doc := ParseHTML(`<body class="has-header"><nav>skip nav</nav><footer>skip foot</footer><p>keep content</p></body>`)
	txt := MainText(doc)
	if !strings.Contains(txt, "keep content") || strings.Contains(txt, "skip nav") || strings.Contains(txt, "skip foot") {
		t.Fatalf("unexpected MainText: %q", txt)
	}

	if wc := WordCount("中文测试 hello world-1"); wc < 4 {
		t.Fatalf("unexpected WordCount: %d", wc)
	}
	if lang := PageLanguage(strings.Repeat("这是一段中文说明文本用于语言检测。", 6), ""); lang != "zh" {
		t.Fatalf("expected zh, got %s", lang)
	}
	if lang := PageLanguage(strings.Repeat("This is a sample English sentence for language detection. ", 3), ""); lang != "en" {
		t.Fatalf("expected en, got %s", lang)
	}
	if lang := PageLanguage(strings.Repeat("これは日本語のテスト文章です。", 8), ""); lang != "ja" {
		t.Fatalf("expected ja, got %s", lang)
	}
}
