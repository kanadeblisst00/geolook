package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestCLIHelpAndFullPipeline(t *testing.T) {
	storetest.UseTestStore(t, &geolib.Work)
	origStdout := geolib.Stdout
	origStderr := geolib.Stderr
	var outBuf, errBuf bytes.Buffer
	geolib.Stdout = &outBuf
	geolib.Stderr = &errBuf
	defer func() {
		geolib.Stdout = origStdout
		geolib.Stderr = origStderr
	}()

	if rc := Run([]string{"--help"}); rc != 0 {
		t.Fatalf("expected rc=0 for --help, got %d", rc)
	}
	if !strings.Contains(outBuf.String(), "usage: geolook [-h] command ...") {
		t.Fatalf("unexpected help output:\n%s", outBuf.String())
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprintf(w, "User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\n", srv.URL)
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprintf(w, `<urlset><url><loc>%s/</loc></url></urlset>`, srv.URL)
		default:
			_, _ = fmt.Fprintf(w, `<!doctype html><html lang="zh"><head><title>CLI品牌 | 首页</title></head><body><main><h1>CLI品牌</h1><h2>什么是CLI品牌</h2><p>CLI品牌是一款自动化平台，提升 50%% 效率。</p></main></body></html>`)
		}
	}))
	defer srv.Close()

	runOK := func(args ...string) {
		t.Helper()
		outBuf.Reset()
		errBuf.Reset()
		if rc := Run(args); rc != 0 {
			t.Fatalf("cli %v failed rc=%d\nstdout:\n%s\nstderr:\n%s", args, rc, outBuf.String(), errBuf.String())
		}
	}

	runOK("init", "--url", srv.URL, "--name", "CLI品牌", "--slug", "clidemo", "--market", "cn")
	runOK("crawl", "--slug", "clidemo", "--max-pages", "5")
	runOK("audit", "--slug", "clidemo")
	runOK("sample-sheet", "--slug", "clidemo")
	sheets, _ := filepath.Glob(filepath.Join(geolib.ProjectDir("clidemo"), "samples", "*.md"))
	if len(sheets) == 0 {
		t.Fatalf("expected manual sheet markdown in samples/")
	}
	runOK("plan", "--slug", "clidemo")
	runOK("blueprint", "--slug", "clidemo")
	runOK("generate", "--slug", "clidemo")
	runOK("lint", "--slug", "clidemo")
	runOK("verify", "--slug", "clidemo", "--no-recrawl")
	runOK("report", "--slug", "clidemo")
	runOK("deliverables", "--slug", "clidemo")
	runOK("deliver", "--slug", "clidemo")
	runOK("task", "--slug", "clidemo", "--id", "T-001", "--status", "done", "--note", "ok")
	runOK("status", "--slug", "clidemo")
	runOK("list")
	if !strings.Contains(outBuf.String(), "clidemo") {
		t.Fatalf("expected clidemo in list output:\n%s", outBuf.String())
	}
}
