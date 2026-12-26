package dashboard

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestAuthOK(t *testing.T) {
	tok := "s3cret-token"
	if !AuthOK("", "", "", "") || !AuthOK("", "anything=1", "", "") {
		t.Fatal("no token should allow all")
	}
	if !AuthOK(tok, "", tok, "") {
		t.Fatal("query token should match")
	}
	if !AuthOK(tok, "", "", tok) {
		t.Fatal("header token should match")
	}
	cookie := "other=1; " + AuthCookie + "=" + TokenDigest(tok)
	if !AuthOK(tok, cookie, "", "") {
		t.Fatal("cookie digest should match")
	}
	if AuthOK(tok, "", "", "") || AuthOK(tok, "", "wrong", "") || AuthOK(tok, AuthCookie+"=deadbeef", "", "") || AuthOK(tok, AuthCookie+"="+tok, "", "") {
		t.Fatal("wrong credentials should be rejected")
	}
}

func TestPublicBindGuard(t *testing.T) {
	origExit := geolib.ExitFunc
	defer func() { geolib.ExitFunc = origExit }()
	geolib.ExitFunc = func(code int, msg string) { panic(geolib.ExitError{Code: code, Msg: msg}) }

	origHost, hadHost := os.LookupEnv("GEOLOOK_HOST")
	origTok, hadTok := os.LookupEnv("GEOLOOK_TOKEN")
	_ = os.Unsetenv("GEOLOOK_HOST")
	_ = os.Unsetenv("GEOLOOK_TOKEN")
	defer func() {
		if hadHost {
			_ = os.Setenv("GEOLOOK_HOST", origHost)
		}
		if hadTok {
			_ = os.Setenv("GEOLOOK_TOKEN", origTok)
		}
	}()

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected ExitError panic for 0.0.0.0 without token")
		}
	}()
	Run(0, false, "0.0.0.0", "")
}

func TestUIDocumentLang(t *testing.T) {
	html := string(UIHTML())
	if !strings.Contains(html, `<html lang="zh-CN">`) {
		t.Fatal("expected default zh-CN lang")
	}
	re := regexp.MustCompile(`document\.documentElement\.lang\s*=\s*(\{[^}]*\})\[ULANG\]`)
	m := re.FindStringSubmatch(html)
	if len(m) < 2 {
		t.Fatal("ULANG not synced to document.documentElement.lang")
	}
	for _, want := range []string{"zh:'zh-CN'", "en:'en'", "ja:'ja'"} {
		if !strings.Contains(m[1], want) {
			t.Fatalf("missing %s in %s", want, m[1])
		}
	}

	h := NewHandler("")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<html lang="zh-CN">`) {
		t.Fatalf("expected embedded UI from GET /, got %d", rec.Code)
	}
}

func TestWriteEnvRoundtrip(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Root)
	ctx := context.Background()

	origVal, had := os.LookupEnv("GLM_MODEL")
	defer func() {
		if had {
			_ = os.Setenv("GLM_MODEL", origVal)
		} else {
			_ = os.Unsetenv("GLM_MODEL")
		}
	}()
	_ = os.Unsetenv("GLM_MODEL")

	if err := WriteEnv(map[string]string{"GLM_MODEL": "glm-test-1"}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GLM_MODEL") != "glm-test-1" || sample.ModelFor("glm") != "glm-test-1" {
		t.Fatal("env / ModelFor mismatch after WriteEnv")
	}
	vals, err := st.Settings().List(ctx)
	if err != nil || vals["GLM_MODEL"] != "glm-test-1" {
		t.Fatalf("expected GLM_MODEL in app_settings, got %#v err=%v", vals, err)
	}
	if _, err := os.Stat(filepath.Join(geolib.Root, ".env")); !os.IsNotExist(err) {
		t.Fatalf("WriteEnv should not write .env file")
	}
	if err := WriteEnv(map[string]string{"GLM_MODEL": ""}); err != nil {
		t.Fatal(err)
	}
	vals2, _ := st.Settings().List(ctx)
	if _, ok := vals2["GLM_MODEL"]; ok || os.Getenv("GLM_MODEL") != "" || sample.ModelFor("glm") != sample.Providers["glm"].Model {
		t.Fatal("expected removal and fallback to default")
	}
}

func TestSyncSettingsFirstStartupSeed(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Root)
	ctx := context.Background()

	origKey, hadKey := os.LookupEnv("DEEPSEEK_API_KEY")
	defer func() {
		if hadKey {
			_ = os.Setenv("DEEPSEEK_API_KEY", origKey)
		} else {
			_ = os.Unsetenv("DEEPSEEK_API_KEY")
		}
	}()
	_ = os.Unsetenv("DEEPSEEK_API_KEY")

	envPath := filepath.Join(geolib.Root, ".env")
	_ = os.WriteFile(envPath, []byte("DATABASE_URL=postgres://ignored\nGEOLOOK_TOKEN=ignored\nDEEPSEEK_API_KEY=ds-from-env\n"), 0o600)

	if err := store.SyncSettings(ctx, st, envPath); err != nil {
		t.Fatal(err)
	}
	vals, _ := st.Settings().List(ctx)
	if vals["DEEPSEEK_API_KEY"] != "ds-from-env" || vals["DATABASE_URL"] != "" || vals["GEOLOOK_TOKEN"] != "" {
		t.Fatalf("unexpected seeded settings: %#v", vals)
	}
	if os.Getenv("DEEPSEEK_API_KEY") != "ds-from-env" {
		t.Fatalf("expected env loaded from seeded DB, got %q", os.Getenv("DEEPSEEK_API_KEY"))
	}

	// Modify DB value and verify subsequent startup does not overwrite it from .env
	if err := st.Settings().SetBatch(ctx, map[string]string{"DEEPSEEK_API_KEY": "ds-from-ui"}); err != nil {
		t.Fatal(err)
	}
	_ = os.Unsetenv("DEEPSEEK_API_KEY")
	if err := store.SyncSettings(ctx, st, envPath); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DEEPSEEK_API_KEY") != "ds-from-ui" {
		t.Fatalf("expected DB value to win on non-empty table, got %q", os.Getenv("DEEPSEEK_API_KEY"))
	}
}

func TestHandlerRoutes(t *testing.T) {
	h := NewHandler("tok123")
	req := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/actions", nil)
	req2.Header.Set("X-Geolook-Token", "tok123")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != 200 || !strings.Contains(rec2.Body.String(), `"crawl"`) {
		t.Fatalf("unexpected /api/actions: %d %s", rec2.Code, rec2.Body.String())
	}
}

func TestDashboardSecurityAndAuth(t *testing.T) {
	st := storetest.UseTestStore(t, &geolib.Work)
	_ = st.Projects().SaveConfig(context.Background(), "demo", map[string]any{"slug": "demo"})

	h := NewHandler("tok123")

	// 0. /api/health with token
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqHealth.Header.Set("X-Geolook-Token", "tok123")
	recHealth := httptest.NewRecorder()
	h.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK || !strings.Contains(recHealth.Body.String(), `"postgres"`) {
		t.Fatalf("unexpected /api/health: %d %s", recHealth.Code, recHealth.Body.String())
	}

	// 1. Unauthenticated /api/* GET returns JSON 401 and security headers
	reqAPI := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	recAPI := httptest.NewRecorder()
	h.ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusUnauthorized || !strings.Contains(recAPI.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON 401 on /api/projects, got %d %s", recAPI.Code, recAPI.Header().Get("Content-Type"))
	}
	if recAPI.Header().Get("X-Content-Type-Options") != "nosniff" ||
		recAPI.Header().Get("Referrer-Policy") != "no-referrer" ||
		recAPI.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("missing security headers: %v", recAPI.Header())
	}

	// 2. POST /api/login invalid & valid token
	reqBad := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"token":"nope"}`))
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bad login, got %d", recBad.Code)
	}

	reqGood := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"token":"tok123"}`))
	recGood := httptest.NewRecorder()
	h.ServeHTTP(recGood, reqGood)
	if recGood.Code != http.StatusOK || !strings.Contains(recGood.Header().Get("Set-Cookie"), AuthCookie+"=") {
		t.Fatalf("expected 200 and cookie on login, got %d %q", recGood.Code, recGood.Header().Get("Set-Cookie"))
	}

	// 3. Path traversal rejection on /api/sample-import
	reqTrav := httptest.NewRequest(http.MethodPost, "/api/sample-import", strings.NewReader(`{"slug":"demo","file":"../../.env.md","text":"x"}`))
	reqTrav.Header.Set("X-Geolook-Token", "tok123")
	recTrav := httptest.NewRecorder()
	h.ServeHTTP(recTrav, reqTrav)
	if recTrav.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on path traversal, got %d %s", recTrav.Code, recTrav.Body.String())
	}

	// 4. Request body size limit (>16 MiB -> 413)
	big := append([]byte(`{"text":"`), bytes.Repeat([]byte("a"), 16<<20)...)
	big = append(big, []byte(`"}`)...)
	reqBig := httptest.NewRequest(http.MethodPost, "/api/precheck", bytes.NewReader(big))
	reqBig.Header.Set("X-Geolook-Token", "tok123")
	recBig := httptest.NewRecorder()
	h.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized body, got %d", recBig.Code)
	}
}
