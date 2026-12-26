package project

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestInitProjectSiteAndNoSite(t *testing.T) {
	storetest.UseTestStore(t, &geolib.Work)

	resNoSite := InitProject(InitOptions{
		NoSite: true,
		Name:   "离线产品",
		Slug:   "nosite-demo",
		Market: "cn",
	})
	if geolib.Str(resNoSite, "slug") != "nosite-demo" {
		t.Fatalf("unexpected no-site result: %#v", resNoSite)
	}
	materials, err := os.ReadFile(filepath.Join(geolib.ProjectDir("nosite-demo"), "content", "materials.md"))
	if err != nil || !strings.Contains(string(materials), "离线产品") {
		t.Fatalf("materials.md missing or invalid: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><title>站内品牌 | 官网</title></head><body>ok</body></html>"))
	}))
	defer srv.Close()

	resSite := InitProject(InitOptions{
		URL:    srv.URL,
		Slug:   "site-demo",
		Market: "both",
	})
	if geolib.Str(resSite, "slug") != "site-demo" {
		t.Fatalf("unexpected site result: %#v", resSite)
	}
	cfg := geolib.LoadConfig("site-demo")
	if geolib.Str(geolib.MapVal(cfg, "brand"), "name") != "站内品牌" {
		t.Fatalf("expected extracted title brand name, got %#v", cfg["brand"])
	}
}
