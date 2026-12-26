package publish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestPublishHelpersAndWebhook(t *testing.T) {
	html := MD2HTML("# Title\n\nHello **world** [link](https://a.com)\n\n- item 1\n")
	if !strings.Contains(html, "<h2>Title</h2>") || !strings.Contains(html, "<strong>world</strong>") {
		t.Fatalf("unexpected MD2HTML: %s", html)
	}
	if XLen("中文ab") != 6 {
		t.Fatalf("expected XLen 6, got %d", XLen("中文ab"))
	}
	if got := XTrim("中文测试abcd", 6); XLen(got) > 6 {
		t.Fatalf("XTrim exceeded budget: %q (%d)", got, XLen(got))
	}
	oa := OAuth1HeaderWithParams("POST", "https://api.x.com/2/tweets", "ck", "cs", "tk", "ts", "1700000000", "nonce123")
	if !strings.HasPrefix(oa, "OAuth ") || !strings.Contains(oa, `oauth_nonce="nonce123"`) {
		t.Fatalf("unexpected OAuth1 header: %s", oa)
	}

	st := storetest.UseTestStore(t, &geolib.Work)

	pdir := geolib.ProjectDir("pub")
	_ = os.MkdirAll(filepath.Join(pdir, "content"), 0o755)
	_ = st.Projects().SaveConfig(context.Background(), "pub", map[string]any{"slug": "pub", "brand": map[string]any{"name": "Pub"}})
	_ = os.WriteFile(filepath.Join(pdir, "content", "post.md"), []byte("# 测试发布\n\n正文内容\n"), 0o644)

	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"url":"https://example.com/posts/1"}`))
	}))
	defer srv.Close()

	origURL, hadURL := os.LookupEnv("PUBLISH_WEBHOOK_URL")
	_ = os.Setenv("PUBLISH_WEBHOOK_URL", srv.URL)
	defer func() {
		if hadURL {
			_ = os.Setenv("PUBLISH_WEBHOOK_URL", origURL)
		} else {
			_ = os.Unsetenv("PUBLISH_WEBHOOK_URL")
		}
	}()

	if miss := MissingEnv("webhook"); len(miss) != 0 {
		t.Fatalf("expected no missing env, got %v", miss)
	}
	res := Publish("pub", "webhook", "content/post.md", "")
	if !geolib.BoolVal(res, "ok") || geolib.Str(res, "url") != "https://example.com/posts/1" {
		t.Fatalf("unexpected Publish result: %#v", res)
	}
	if geolib.Str(gotPayload, "title") != "测试发布" || geolib.Str(gotPayload, "slug") != "pub" {
		t.Fatalf("unexpected webhook payload: %#v", gotPayload)
	}
	if recs := Records("pub"); len(recs) != 1 {
		t.Fatalf("expected 1 publish record, got %d", len(recs))
	}

	safeHTML := MD2HTML("Run `echo 1` and [xss](javascript:alert(1))")
	if !strings.Contains(safeHTML, "<code>echo 1</code>") || !strings.Contains(safeHTML, `href="#"`) {
		t.Fatalf("MD2HTML sanitization/inline code failed: %s", safeHTML)
	}
	wpRes := pubWordpress(map[string]any{"site_url": "://bad-url"}, "body", "title", "x.md")
	if geolib.BoolVal(wpRes, "ok") || geolib.Str(wpRes, "error") == "" {
		t.Fatalf("expected error on invalid site_url, got %#v", wpRes)
	}
}
