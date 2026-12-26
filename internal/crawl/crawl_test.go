package crawl

import (
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
)

func TestCrawlHealth(t *testing.T) {
	origExit := geolib.ExitFunc
	defer func() { geolib.ExitFunc = origExit }()
	geolib.ExitFunc = func(code int, msg string) { panic(geolib.ExitError{Code: code, Msg: msg}) }

	makePages := func(statuses ...int) []map[string]any {
		out := make([]map[string]any, 0, len(statuses))
		for _, s := range statuses {
			out = append(out, map[string]any{"status": s})
		}
		return out
	}

	expectDie := func(fn func()) {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected ExitError panic")
			}
		}()
		fn()
	}

	expectDie(func() { CheckCrawlHealth(makePages(0, 0, 0)) })
	expectDie(func() { CheckCrawlHealth(makePages(200, 0, 0, 0, 0, 0, 0, 0, 0, 0)) })
	CheckCrawlHealth(makePages(200, 200, 200, 200, 200))
	CheckCrawlHealth(makePages(200, 0, 0, 0, 0))

	hint403 := CrawlFailureHint(makePages(403, 403, 403, 403, 403))
	if !strings.Contains(hint403, "HTTP 403×5") || !strings.Contains(hint403, "WAF") {
		t.Fatalf("unexpected 403 hint: %s", hint403)
	}

	hintSSL := CrawlFailureHint([]map[string]any{
		{"status": 0, "error": "SSLError: certificate verify failed"},
		{"status": 0, "error": "SSLError: certificate verify failed"},
		{"status": 0, "error": "SSLError: certificate verify failed"},
	})
	if !strings.Contains(hintSSL, "证书") || !strings.Contains(hintSSL, "SSLError") {
		t.Fatalf("unexpected SSL hint: %s", hintSSL)
	}
}
