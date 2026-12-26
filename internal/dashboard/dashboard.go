package dashboard

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kanadeblisst00/geolook/internal/analytics"
	"github.com/kanadeblisst00/geolook/internal/generate"
	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/jobs"
	"github.com/kanadeblisst00/geolook/internal/project"
	"github.com/kanadeblisst00/geolook/internal/publish"
	"github.com/kanadeblisst00/geolook/internal/sample"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/tasks"
)

//go:embed ui.html
var uiHTML []byte

func UIHTML() []byte {
	return uiHTML
}

func ListProjects() []map[string]any {
	out := make([]map[string]any, 0)
	summaries, err := store.MustDefault().Projects().ListSummaries(context.Background())
	if err != nil {
		return out
	}
	for _, sum := range summaries {
		s := geolib.MapVal(sum.Tasks, "summary")
		byStat := geolib.MapVal(s, "by_status")
		p0Open := 0
		for _, t := range tasks.TasksSlice(sum.Tasks) {
			if geolib.Str(t, "priority") == "P0" && geolib.Str(t, "status") != "done" {
				p0Open++
			}
		}
		out = append(out, map[string]any{
			"slug":        sum.Slug,
			"name":        sum.Name,
			"site":        sum.Site,
			"market":      sum.Market,
			"avg_score":   sum.Audit["avg_score"],
			"pages":       sum.Audit["page_count"],
			"tasks_total": geolib.IntVal(s, "total"),
			"tasks_done":  geolib.IntVal(byStat, "done"),
			"p0_open":     p0Open,
		})
	}
	return out
}

var (
	reMDTitle = regexp.MustCompile(`(?m)^#\s*(.+)$`)
	reQID     = regexp.MustCompile(`\bq\d{3}\b`)
	reQNum    = regexp.MustCompile(`^q(\d+)$`)
)

func Project(slug string) map[string]any {
	ctx := context.Background()
	st := store.MustDefault()
	pdir := geolib.ProjectDir(slug)
	cfg := geolib.LoadConfig(slug)
	audRaw, _, _ := st.States().GetState(ctx, slug, store.StateAudit)
	aud, _ := audRaw.(map[string]any)
	if aud == nil {
		aud = map[string]any{}
	}
	td := tasks.Load(slug)

	verifyHist := make([]map[string]any, 0)
	vdocs, _ := st.Snapshots().ListVerify(ctx, slug)
	for _, vd := range vdocs {
		v := vd.Data
		rs, _ := v["results"].([]any)
		pass, fail, man := 0, 0, 0
		for _, rr := range rs {
			r, _ := rr.(map[string]any)
			switch geolib.Str(r, "verdict") {
			case "通过":
				pass++
			case "未达标":
				fail++
			case "待人工":
				man++
			}
		}
		dt := geolib.Str(v, "verified_at")
		if dt == "" {
			dt = vd.Date
		}
		if len(dt) > 10 {
			dt = dt[:10]
		}
		verifyHist = append(verifyHist, map[string]any{
			"date":      dt,
			"pass":      pass,
			"fail":      fail,
			"manual":    man,
			"avg_score": v["audit_avg_score"],
		})
	}

	deliveries := make([]string, 0)
	if dents, err := os.ReadDir(filepath.Join(pdir, "delivery")); err == nil {
		for _, d := range dents {
			if d.IsDir() {
				deliveries = append(deliveries, d.Name())
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(deliveries)))
	}

	lintRaw, _, _ := st.States().GetState(ctx, slug, store.StateLint)
	lint, _ := lintRaw.(map[string]any)
	if lint == nil {
		lint, _ = geolib.ReadJSON(filepath.Join(pdir, "assets", "drafts", "_lint.json"), nil).(map[string]any)
	}

	contentPub := make([]map[string]any, 0)
	cdir := filepath.Join(pdir, "content")
	if _, err := os.Stat(cdir); err == nil {
		pubByPath := make(map[string][]map[string]any)
		if rawPubRaw, ok, _ := st.States().GetState(ctx, slug, store.StatePublish); ok {
			if rawPub, ok := rawPubRaw.([]any); ok {
				for _, rr := range rawPub {
					r, _ := rr.(map[string]any)
					if geolib.BoolVal(r, "ok") {
						p := geolib.Str(r, "path")
						pubByPath[p] = append(pubByPath[p], map[string]any{
							"platform":      r["platform"],
							"platform_name": r["platform_name"],
							"url":           geolib.Str(r, "url"),
							"at":            geolib.Str(r, "at"),
						})
					}
				}
			}
		}
		cfiles, _ := filepath.Glob(filepath.Join(cdir, "*.md"))
		sort.Strings(cfiles)
		for _, f := range cfiles {
			fname := filepath.Base(f)
			if fname == "facts.md" {
				continue
			}
			data, _ := os.ReadFile(f)
			hr := []rune(string(data))
			if len(hr) > 800 {
				hr = hr[:800]
			}
			head := string(hr)
			title := fname
			if m := reMDTitle.FindStringSubmatch(head); len(m) == 2 {
				title = strings.TrimSpace(m[1])
			}
			tr := []rune(title)
			if len(tr) > 80 {
				title = string(tr[:80])
			}
			qids := reQID.FindAllString(head, -1)
			if qids == nil {
				qids = []string{}
			}
			pubList := pubByPath["content/"+fname]
			if pubList == nil {
				pubList = []map[string]any{}
			}
			contentPub = append(contentPub, map[string]any{
				"path":      fname,
				"title":     title,
				"qids":      qids,
				"published": pubList,
			})
		}
	}

	var audPages []map[string]any
	if rawPages, ok := aud["pages"].([]any); ok {
		for _, pp := range rawPages {
			if m, ok := pp.(map[string]any); ok {
				audPages = append(audPages, m)
			}
		}
	}
	sort.SliceStable(audPages, func(i, j int) bool {
		return geolib.FloatVal(audPages[i], "score") < geolib.FloatVal(audPages[j], "score")
	})
	if len(audPages) > 200 {
		audPages = audPages[:200]
	}
	if audPages == nil {
		audPages = []map[string]any{}
	}

	var delivFiles []string
	if df, err := filepath.Glob(filepath.Join(pdir, "deliverables", "*.html")); err == nil {
		for _, f := range df {
			delivFiles = append(delivFiles, filepath.Base(f))
		}
		sort.Strings(delivFiles)
	}
	if delivFiles == nil {
		delivFiles = []string{}
	}

	qs, _ := cfg["questions"].([]any)
	mkt := geolib.Str(cfg, "market")
	if mkt == "" {
		mkt = "cn"
	}

	bpRaw, _, _ := st.States().GetState(ctx, slug, store.StateBlueprint)
	distRaw, _, _ := st.States().GetState(ctx, slug, store.StateDistribution)
	distMap, _ := distRaw.(map[string]any)

	return map[string]any{
		"slug":   slug,
		"brand":  nonNilMap(geolib.MapVal(cfg, "brand")),
		"market": mkt,
		"audit": map[string]any{
			"avg_score":          aud["avg_score"],
			"page_count":         aud["page_count"],
			"grade_distribution": nonNilMap(geolib.MapVal(aud, "grade_distribution")),
			"language_coverage":  nonNilMap(geolib.MapVal(aud, "language_coverage")),
			"site":               nonNilMap(geolib.MapVal(aud, "site")),
			"site_issues":        geolib.SliceStr(aud["site_issues"]),
			"layers":             nonNilSlice(aud["layers"]),
			"block_gap":          nonNilSlice(aud["block_gap"]),
			"pages":              audPages,
		},
		"tasks":          tasks.TasksSlice(td),
		"verify_history": verifyHist,
		"deliveries":     deliveries,
		"lint": map[string]any{
			"total": geolib.IntVal(lint, "total_issues"),
			"high":  geolib.IntVal(lint, "high"),
		},
		"content_pub":        contentPub,
		"blueprint":          bpRaw,
		"distribution":       nonNilMap(distMap),
		"question_count":     len(qs),
		"deliverables_files": delivFiles,
		"analytics":          safeAnalytics(slug),
		"facts_struct":       factsStruct(slug),
	}
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func nonNilSlice(v any) any {
	if v == nil {
		return []any{}
	}
	return v
}

func factsStruct(slug string) map[string]any {
	f := generate.ParseFacts(slug)
	delete(f, "raw")
	return f
}

func safeAnalytics(slug string) map[string]any {
	var out map[string]any
	func() {
		defer func() {
			if r := recover(); r != nil {
				out = map[string]any{"error": fmt.Sprintf("Panic: %v", r)}
			}
		}()
		out = analytics.Build(slug)
	}()
	return out
}

func Workbench(slug, qid string) map[string]any {
	pdir := geolib.ProjectDir(slug)
	cfg := geolib.LoadConfig(slug)
	var q any
	if qs, ok := cfg["questions"].([]any); ok {
		for _, it := range qs {
			if m, ok := it.(map[string]any); ok && geolib.Str(m, "id") == qid {
				q = m
				break
			}
		}
	}
	sources := make([]map[string]any, 0)
	cdir := filepath.Join(pdir, "content")
	if files, err := filepath.Glob(filepath.Join(cdir, "*.md")); err == nil {
		sort.Strings(files)
		for _, f := range files {
			if qid != "" {
				b, _ := os.ReadFile(f)
				hr := []rune(string(b))
				if len(hr) > 800 {
					hr = hr[:800]
				}
				if strings.Contains(string(hr), qid) {
					sources = append(sources, map[string]any{"kind": "content", "path": filepath.Base(f)})
				}
			}
		}
	}
	for _, pair := range [][2]string{{"draft", "drafts"}, {"outline", "outlines"}} {
		p := filepath.Join(pdir, "assets", pair[1], qid+".md")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			sources = append(sources, map[string]any{"kind": pair[0], "path": pair[1] + "/" + qid + ".md"})
		}
	}
	return map[string]any{"question": q, "sources": sources}
}

func AssetTree(slug string) []map[string]any {
	adir := filepath.Join(geolib.ProjectDir(slug), "assets")
	out := make([]map[string]any, 0)
	if _, err := os.Stat(adir); err != nil {
		return out
	}
	var paths []string
	_ = filepath.WalkDir(adir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := filepath.Ext(p)
		if ext == ".txt" || ext == ".json" || ext == ".html" || ext == ".md" {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	for _, p := range paths {
		rel, _ := filepath.Rel(adir, p)
		rel = filepath.ToSlash(rel)
		st, _ := os.Stat(p)
		grp := "根目录"
		if idx := strings.IndexByte(rel, '/'); idx >= 0 {
			grp = rel[:idx]
		}
		sz := int64(0)
		if st != nil {
			sz = st.Size()
		}
		out = append(out, map[string]any{"path": rel, "size": sz, "group": grp})
	}
	return out
}

func resolveSafe(baseDir, rel string) (string, error) {
	base, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	if realB, err := filepath.EvalSymlinks(base); err == nil {
		base = realB
	}
	target, err := filepath.Abs(filepath.Join(base, rel))
	if err != nil {
		return "", err
	}
	if realT, err := filepath.EvalSymlinks(target); err == nil {
		target = realT
	}
	if target != base && !strings.HasPrefix(target, base+string(filepath.Separator)) {
		return "", os.ErrPermission
	}
	return target, nil
}

func ReadAsset(slug, rel string) (map[string]any, error) {
	base := filepath.Join(geolib.ProjectDir(slug), "assets")
	target, err := resolveSafe(base, rel)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(target)
	if err != nil || st.IsDir() {
		return nil, os.ErrNotExist
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": rel, "text": string(data)}, nil
}

var envMu sync.Mutex

func WriteEnv(updates map[string]string) error {
	envMu.Lock()
	defer envMu.Unlock()
	if err := store.MustDefault().Settings().SetBatch(context.Background(), updates); err != nil {
		return err
	}
	keys := make([]string, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := updates[k]
		if v != "" {
			_ = os.Setenv(k, v)
		} else {
			_ = os.Unsetenv(k)
		}
	}
	return nil
}

func CreateProject(rawURL, name, slug, market string, maxPages int) map[string]any {
	return project.InitProject(project.InitOptions{
		URL:      rawURL,
		Name:     name,
		Slug:     slug,
		Market:   market,
		MaxPages: maxPages,
		Force:    false,
	})
}

// ---------------------------------------------------------------- 访问令牌

const AuthCookie = "glk_auth"

func TokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func AuthOK(token, cookieHeader, queryToken, headerToken string) bool {
	if token == "" {
		return true
	}
	for _, cand := range []string{queryToken, headerToken} {
		if cand != "" && subtle.ConstantTimeCompare([]byte(cand), []byte(token)) == 1 {
			return true
		}
	}
	digest := TokenDigest(token)
	for _, part := range strings.Split(cookieHeader, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && k == AuthCookie && v != "" && subtle.ConstantTimeCompare([]byte(v), []byte(digest)) == 1 {
			return true
		}
	}
	return false
}

const loginHTML = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>GeoLook · 登录</title>
<style>
:root{--bg:#161826;--surface:#232532;--deep:#1b1d2b;--text:#e9e9ed;--t500:#9397ab;--accent:#9184d9;--a300:#d2cefd;--err:#f87171}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;background:radial-gradient(ellipse at 50% 0%,rgba(145,132,217,.14),transparent 60%),var(--bg);
color:var(--text);font:14px/1.5 "Inter",system-ui,-apple-system,"PingFang SC",sans-serif;display:grid;place-items:center;padding:20px}
.card{width:100%;max-width:360px;background:var(--surface);border-radius:14px;padding:28px 24px;
box-shadow:0 0 0 1px #3f424d,0 16px 40px rgba(0,0,0,.45);text-align:center}
.logo{font-size:22px;font-weight:600;letter-spacing:-.02em;margin-bottom:4px}
.sub{color:var(--t500);font-size:12px;margin-bottom:18px}
.row{display:flex;gap:8px}
input{flex:1;min-width:0;background:var(--deep);border:1px solid #3f424d;border-radius:8px;color:var(--text);
padding:10px 12px;font:inherit;outline:none}
input:focus{border-color:var(--accent)}
button{background:var(--accent);border:0;border-radius:8px;color:#15172a;font:500 14px/1 inherit;
padding:10px 18px;cursor:pointer;flex:none}
button:hover{filter:brightness(1.06)}
.err{color:var(--err);font-size:12px;margin-top:10px;min-height:16px}
</style></head><body>
<form class="card" id="f">
  <div class="logo">Geo<span style="color:var(--accent)">Look</span></div>
  <div class="sub">输入访问令牌以进入工作台</div>
  <div class="row">
    <input id="t" type="password" placeholder="访问令牌 / Access token" autocomplete="current-password" autofocus>
    <button type="submit">进入</button>
  </div>
  <div class="err" id="err"></div>
</form>
<script>
document.getElementById('f').onsubmit=async e=>{
  e.preventDefault();
  const err=document.getElementById('err');err.textContent='';
  const tok=document.getElementById('t').value;
  try{
    const r=await fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({token:tok})});
    const j=await r.json().catch(()=>({}));
    if(r.ok&&j.ok){location.reload();return}
    err.textContent=j.error||'访问令牌无效';
  }catch(_){err.textContent='连接失败，请重试'}
};
</script></body></html>`

type handler struct {
	token string
}

func NewHandler(token string) http.Handler {
	return &handler{token: token}
}

func sendBytes(w http.ResponseWriter, code int, body []byte, ctype string) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func sendJSON(w http.ResponseWriter, code int, obj any) {
	b, err := geolib.MarshalJSONCompact(obj)
	if err != nil {
		b = []byte(`{"error":"json encode error"}`)
		code = 500
	}
	sendBytes(w, code, b, "application/json; charset=utf-8")
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
}

func (h *handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendBytes(w, http.StatusMethodNotAllowed, []byte("method not allowed"), "text/plain")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
		return
	}
	cand := geolib.Str(body, "token")
	if h.token == "" || subtle.ConstantTimeCompare([]byte(cand), []byte(h.token)) != 1 {
		sendJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "访问令牌错误"})
		return
	}
	w.Header().Set("Set-Cookie", fmt.Sprintf("%s=%s; HttpOnly; SameSite=Strict; Path=/", AuthCookie, TokenDigest(h.token)))
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *handler) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	if h.token == "" {
		return true
	}
	qt := r.URL.Query().Get("token")
	if qt != "" && subtle.ConstantTimeCompare([]byte(qt), []byte(h.token)) == 1 {
		loc := r.URL.Path
		if loc == "" {
			loc = "/"
		}
		w.Header().Set("Location", loc)
		w.Header().Set("Set-Cookie", fmt.Sprintf("%s=%s; HttpOnly; SameSite=Strict; Path=/", AuthCookie, TokenDigest(h.token)))
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusFound)
		return false
	}
	if AuthOK(h.token, r.Header.Get("Cookie"), "", r.Header.Get("X-Geolook-Token")) {
		return true
	}
	if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
		sendBytes(w, http.StatusUnauthorized, []byte(loginHTML), "text/html; charset=utf-8")
	} else {
		sendJSON(w, http.StatusUnauthorized, map[string]any{"error": "未授权：需要 X-Geolook-Token 头或先在浏览器登录"})
	}
	return false
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if r.URL.Path == "/api/login" {
		h.handleLogin(w, r)
		return
	}
	if !h.checkAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.handleGET(w, r)
	case http.MethodPost:
		h.handlePOST(w, r)
	default:
		sendBytes(w, http.StatusMethodNotAllowed, []byte("method not allowed"), "text/plain")
	}
}

func (h *handler) handleGET(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			if ee, ok := rec.(geolib.ExitError); ok {
				msg := ee.Msg
				if msg == "" {
					msg = "项目不存在"
				}
				sendJSON(w, http.StatusNotFound, map[string]any{"error": msg})
				return
			}
			sendJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Panic: %v", rec)})
		}
	}()

	p := r.URL.Path
	q := r.URL.Query()

	switch {
	case p == "/" || p == "/index.html":
		sendBytes(w, http.StatusOK, uiHTML, "text/html; charset=utf-8")

	case p == "/api/health":
		if err := store.MustDefault().Ping(context.Background()); err != nil {
			sendJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "storage": "postgres", "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "storage": "postgres"})

	case p == "/api/projects":
		sendJSON(w, 200, ListProjects())

	case p == "/api/actions":
		sendJSON(w, 200, jobs.Actions)

	case strings.HasPrefix(p, "/api/p/"):
		slug := strings.TrimPrefix(p, "/api/p/")
		sendJSON(w, 200, Project(slug))

	case strings.HasPrefix(p, "/api/config/"):
		slug := strings.TrimPrefix(p, "/api/config/")
		if !geolib.SlugOK.MatchString(slug) {
			geolib.Die(fmt.Sprintf("非法项目标识：%q", slug))
		}
		cfg, _ := store.MustDefault().Projects().GetConfig(context.Background(), slug)
		if cfg == nil {
			cfg = map[string]any{}
		}
		sendJSON(w, 200, cfg)

	case strings.HasPrefix(p, "/api/facts/"):
		slug := strings.TrimPrefix(p, "/api/facts/")
		fp := filepath.Join(geolib.ProjectDir(slug), "content", "facts.md")
		data, err := os.ReadFile(fp)
		sendJSON(w, 200, map[string]any{"exists": err == nil, "text": string(data)})

	case strings.HasPrefix(p, "/api/assets/"):
		slug := strings.TrimPrefix(p, "/api/assets/")
		sendJSON(w, 200, AssetTree(slug))

	case strings.HasPrefix(p, "/api/asset/"):
		slug := strings.TrimPrefix(p, "/api/asset/")
		res, err := ReadAsset(slug, q.Get("path"))
		if err != nil {
			if os.IsPermission(err) {
				sendJSON(w, 403, map[string]any{"error": "非法路径"})
			} else {
				sendJSON(w, 404, map[string]any{"error": "文件不存在"})
			}
			return
		}
		sendJSON(w, 200, res)

	case strings.HasPrefix(p, "/api/workbench/"):
		slug := strings.TrimPrefix(p, "/api/workbench/")
		sendJSON(w, 200, Workbench(slug, q.Get("qid")))

	case strings.HasPrefix(p, "/api/samples/"):
		slug := strings.TrimPrefix(p, "/api/samples/")
		limit := 300
		if rawLim := q.Get("limit"); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil {
				if n < 1 {
					n = 1
				} else if n > 2000 {
					n = 2000
				}
				limit = n
			}
		}
		sendJSON(w, 200, sample.ListSamples(slug, q.Get("date"), q.Get("platform"), q.Get("qid"), q.Get("flag"), limit))

	case strings.HasPrefix(p, "/api/sample/"):
		slug := strings.TrimPrefix(p, "/api/sample/")
		row := sample.GetSample(slug, q.Get("key"))
		if row == nil {
			sendJSON(w, 404, map[string]any{"error": "找不到该样本"})
			return
		}
		sendJSON(w, 200, row)

	case strings.HasPrefix(p, "/api/collect/queue/"):
		slug := strings.TrimPrefix(p, "/api/collect/queue/")
		cfg := geolib.LoadConfig(slug)
		limit := 20
		if rawLim := q.Get("limit"); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil {
				if n < 1 {
					n = 1
				} else if n > 200 {
					n = 200
				}
				limit = n
			}
		}
		intent := q.Get("intent")
		var picked []string
		for _, g := range strings.Split(q.Get("groups"), ",") {
			if strings.TrimSpace(g) != "" {
				picked = append(picked, g)
			}
		}
		if len(picked) == 0 && intent == "buyer" {
			for g := range sample.BuyerGroups {
				picked = append(picked, g)
			}
			sort.Strings(picked)
		}
		if picked == nil {
			picked = []string{}
		}
		pickedSet := make(map[string]bool, len(picked))
		for _, g := range picked {
			pickedSet[g] = true
		}
		allQ, _ := cfg["questions"].([]any)
		qs := make([]map[string]any, 0)
		counts := make(map[string]int)
		for _, qq := range allQ {
			qm, _ := qq.(map[string]any)
			if qm == nil {
				continue
			}
			grp := geolib.Str(qm, "group")
			if grp == "" {
				grp = "未分组"
			}
			counts[grp]++
			if len(qs) < limit && (len(picked) == 0 || pickedSet[geolib.Str(qm, "group")]) {
				qs = append(qs, qm)
			}
		}
		groups := make([]map[string]any, 0, len(counts))
		for g2, c := range counts {
			groups = append(groups, map[string]any{"name": g2, "count": c, "buyer": sample.BuyerGroups[g2]})
		}
		sort.SliceStable(groups, func(i, j int) bool {
			return geolib.IntVal(groups[i], "count") > geolib.IntVal(groups[j], "count")
		})
		plats := make([]map[string]any, 0)
		for code, mp := range sample.ManualOnly {
			plats = append(plats, map[string]any{"code": code, "label": mp.Label, "market": mp.Market})
		}
		for _, code := range sample.ProviderOrder {
			if !sample.Available(code) {
				sp := sample.Providers[code]
				plats = append(plats, map[string]any{"code": code, "label": sp.Name, "market": sp.Market})
			}
		}
		sendJSON(w, 200, map[string]any{
			"slug":      slug,
			"brand":     geolib.Str(geolib.MapVal(cfg, "brand"), "name"),
			"questions": qs,
			"platforms": plats,
			"groups":    groups,
			"selected":  picked,
		})

	case p == "/api/keys":
		rows := make([]map[string]any, 0)
		for _, code := range sample.ProviderOrder {
			spec := sample.Providers[code]
			key := os.Getenv(spec.KeyEnv)
			tail := ""
			if len(key) >= 8 {
				tail = key[len(key)-4:]
			}
			mod := spec.Model
			modSet := false
			if spec.ModelEnv != "" {
				if v := os.Getenv(spec.ModelEnv); v != "" {
					mod = v
					modSet = true
				}
			}
			var menvVal any
			if spec.ModelEnv != "" {
				menvVal = spec.ModelEnv
			}
			rows = append(rows, map[string]any{
				"code": code, "label": spec.Name, "market": spec.Market,
				"search": spec.Search, "env": spec.KeyEnv, "ok": sample.Available(code),
				"key_tail": tail, "model": mod, "model_env": menvVal, "model_set": modSet,
				"note": spec.Note,
			})
		}
		for code, mp := range sample.ManualOnly {
			rows = append(rows, map[string]any{
				"code": code, "label": mp.Label, "market": mp.Market,
				"search": true, "env": nil, "ok": nil,
			})
		}
		sendJSON(w, 200, rows)

	case strings.HasPrefix(p, "/api/factcheck/"):
		slug := strings.TrimPrefix(p, "/api/factcheck/")
		if !geolib.SlugOK.MatchString(slug) {
			geolib.Die(fmt.Sprintf("非法项目标识：%q", slug))
		}
		raw, ok, _ := store.MustDefault().States().GetState(context.Background(), slug, store.StateFactcheck)
		if !ok || raw == nil {
			raw = []any{}
		}
		sendJSON(w, 200, raw)

	case strings.HasPrefix(p, "/api/expand/"):
		slug := strings.TrimPrefix(p, "/api/expand/")
		if !geolib.SlugOK.MatchString(slug) {
			geolib.Die(fmt.Sprintf("非法项目标识：%q", slug))
		}
		raw, ok, _ := store.MustDefault().States().GetState(context.Background(), slug, store.StateExpand)
		if !ok || raw == nil {
			raw = map[string]any{}
		}
		sendJSON(w, 200, raw)

	case strings.HasPrefix(p, "/api/publish/"):
		slug := strings.TrimPrefix(p, "/api/publish/")
		cfg := geolib.LoadConfig(slug)
		pubMap := geolib.MapVal(cfg, "publishing")
		pubs := make([]map[string]any, 0, len(publish.PublisherOrder))
		for _, code := range publish.PublisherOrder {
			spec := publish.Publishers[code]
			pcfg := geolib.MapVal(pubMap, code)
			cfgRows := make([]map[string]any, 0, len(spec.Cfg))
			for _, f := range spec.Cfg {
				cfgRows = append(cfgRows, map[string]any{"key": f.Key, "hint": f.Hint, "value": geolib.Str(pcfg, f.Key)})
			}
			pubs = append(pubs, map[string]any{
				"code": code, "name": spec.Name, "note": spec.Note, "market": spec.Market,
				"guide": spec.Guide, "env": spec.Env, "missing": publish.MissingEnv(code),
				"cfg": cfgRows,
			})
		}
		sendJSON(w, 200, map[string]any{"publishers": pubs, "records": publish.Records(slug)})

	case strings.HasPrefix(p, "/api/content/"):
		slug := strings.TrimPrefix(p, "/api/content/")
		base := filepath.Join(geolib.ProjectDir(slug), "content")
		rel := q.Get("path")
		if rel != "" {
			target, err := resolveSafe(base, rel)
			if err != nil {
				sendJSON(w, 403, map[string]any{"error": "非法路径"})
				return
			}
			st, err := os.Stat(target)
			if err != nil || st.IsDir() {
				sendJSON(w, 404, map[string]any{"error": "文件不存在"})
				return
			}
			data, _ := os.ReadFile(target)
			sendJSON(w, 200, map[string]any{"path": rel, "text": string(data)})
			return
		}
		files := make([]string, 0)
		if matches, err := filepath.Glob(filepath.Join(base, "*.md")); err == nil {
			sort.Strings(matches)
			for _, f := range matches {
				files = append(files, filepath.Base(f))
			}
		}
		sendJSON(w, 200, map[string]any{"files": files})

	case p == "/api/jobs":
		slug := q.Get("slug")
		var running any
		if slug != "" {
			if jid := jobs.RunningFor(slug); jid != "" {
				running = jid
			}
		}
		sendJSON(w, 200, map[string]any{"jobs": jobs.Recent(slug), "running": running})

	case strings.HasPrefix(p, "/api/job/"):
		jid := strings.TrimPrefix(p, "/api/job/")
		job := jobs.Get(jid)
		if job == nil {
			sendJSON(w, 404, map[string]any{"error": "job not found"})
			return
		}
		off := 0
		if rawOff := q.Get("offset"); rawOff != "" {
			n, err := strconv.Atoi(rawOff)
			if err != nil {
				sendJSON(w, 400, map[string]any{"error": "offset 必须是整数"})
				return
			}
			off = n
		}
		text, newOff := jobs.Tail(jid, off)
		sendJSON(w, 200, map[string]any{"job": job, "log": text, "offset": newOff})

	case strings.HasPrefix(p, "/api/files/"):
		slug := strings.TrimPrefix(p, "/api/files/")
		pdir := geolib.ProjectDir(slug)
		ls := func(sub, pat string) []string {
			matches, _ := filepath.Glob(filepath.Join(pdir, sub, pat))
			out := make([]string, 0, len(matches))
			for _, m := range matches {
				out = append(out, filepath.Base(m))
			}
			sort.Sort(sort.Reverse(sort.StringSlice(out)))
			return out
		}
		var reports, deliveries []string
		for _, name := range ls("reports", "*") {
			if strings.HasPrefix(name, "2") {
				reports = append(reports, name)
			}
		}
		if reports == nil {
			reports = []string{}
		}
		for _, name := range ls("delivery", "*") {
			if strings.HasPrefix(name, "2") {
				deliveries = append(deliveries, name)
			}
		}
		if deliveries == nil {
			deliveries = []string{}
		}
		deliv := make([]string, 0)
		if matches, err := filepath.Glob(filepath.Join(pdir, "deliverables", "*.html")); err == nil {
			for _, m := range matches {
				deliv = append(deliv, filepath.Base(m))
			}
			sort.Strings(deliv)
		}
		cont := make([]string, 0)
		if matches, err := filepath.Glob(filepath.Join(pdir, "content", "*.md")); err == nil {
			for _, m := range matches {
				cont = append(cont, filepath.Base(m))
			}
			sort.Strings(cont)
		}
		sendJSON(w, 200, map[string]any{
			"reports":      reports,
			"deliveries":   deliveries,
			"samples":      ls("samples", "*.md"),
			"deliverables": deliv,
			"content":      cont,
		})

	case strings.HasPrefix(p, "/files/"):
		rel := strings.TrimPrefix(p, "/files/")
		target, err := resolveSafe(geolib.Work, rel)
		if err != nil {
			sendBytes(w, 403, []byte("forbidden"), "text/plain")
			return
		}
		st, err := os.Stat(target)
		if err != nil || st.IsDir() {
			sendBytes(w, 404, []byte("not found"), "text/plain")
			return
		}
		f, err := os.Open(target)
		if err != nil {
			sendBytes(w, 404, []byte("not found"), "text/plain")
			return
		}
		defer f.Close()
		ctype := mime.TypeByExtension(filepath.Ext(target))
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		if (strings.HasPrefix(ctype, "text/") || ctype == "application/json") && !strings.Contains(ctype, "charset") {
			ctype += "; charset=utf-8"
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, st.Name(), st.ModTime(), f)

	default:
		sendBytes(w, 404, []byte("not found"), "text/plain")
	}
}

func (h *handler) handlePOST(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			if ee, ok := rec.(geolib.ExitError); ok {
				msg := ee.Msg
				if msg == "" {
					msg = "操作失败（常见原因：项目标识已被占用）"
				}
				sendJSON(w, 400, map[string]any{"ok": false, "error": msg})
				return
			}
			sendJSON(w, 500, map[string]any{"ok": false, "error": fmt.Sprintf("Panic: %v", rec)})
		}
	}()

	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			sendJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "请求体超过 16MB 限制"})
			return
		}
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if len(strings.TrimSpace(string(rawBody))) == 0 {
		rawBody = []byte("{}")
	}
	var body map[string]any
	if err := json.Unmarshal(rawBody, &body); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "invalid json"})
		return
	}
	p := r.URL.Path

	switch {
	case p == "/api/task":
		var missing []string
		for _, k := range []string{"slug", "id", "status"} {
			if _, ok := body[k]; !ok {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			sendJSON(w, 400, map[string]any{"error": "缺参数：" + strings.Join(missing, ", ")})
			return
		}
		st := geolib.Str(body, "status")
		valid := []string{"todo", "doing", "done", "blocked", "wontfix"}
		isValid := false
		for _, v := range valid {
			if st == v {
				isValid = true
				break
			}
		}
		if !isValid {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "非法状态：" + st, "valid": valid})
			return
		}
		t, err := tasks.SetStatus(geolib.Str(body, "slug"), geolib.Str(body, "id"), st, geolib.Str(body, "note"))
		if err != nil {
			sendJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "task": t})

	case p == "/api/init":
		u := strings.TrimSpace(geolib.Str(body, "url"))
		if u == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "请填写官网地址"})
			return
		}
		mp := geolib.IntVal(body, "max_pages")
		if mp <= 0 {
			mp = 25
		}
		mkt := geolib.Str(body, "market")
		if mkt == "" {
			mkt = "cn"
		}
		cfg := CreateProject(u, geolib.Str(body, "name"), geolib.Str(body, "slug"), mkt, mp)
		sendJSON(w, 200, map[string]any{"ok": true, "slug": cfg["slug"]})

	case p == "/api/run":
		params, _ := body["params"].(map[string]any)
		job, err := jobs.Start(geolib.Str(body, "slug"), geolib.Str(body, "action"), params)
		if err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "job": job})

	case strings.HasPrefix(p, "/api/sample/"):
		slug := strings.TrimPrefix(p, "/api/sample/")
		key := geolib.Str(body, "key")
		if key == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "缺少 key"})
			return
		}
		patch, _ := body["patch"].(map[string]any)
		res := sample.PatchSample(slug, key, patch)
		code := 400
		if geolib.BoolVal(res, "ok") {
			code = 200
		}
		sendJSON(w, code, res)

	case strings.HasPrefix(p, "/api/collect/"):
		slug := strings.TrimPrefix(p, "/api/collect/")
		rawRecs, ok := body["records"].([]any)
		if !ok || len(rawRecs) == 0 {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "records 必须是非空数组"})
			return
		}
		if len(rawRecs) > 200 {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "单次最多 200 条"})
			return
		}
		records := make([]map[string]any, 0, len(rawRecs))
		for _, rr := range rawRecs {
			if m, ok := rr.(map[string]any); ok {
				records = append(records, m)
			}
		}
		if jid := jobs.RunningFor(slug); jid != "" {
			if jb := jobs.Get(jid); jb != nil {
				act := geolib.Str(jb, "action")
				if act == "sample" || act == "sample-import" || act == "serve" || act == "cycle" || act == "autopilot" {
					lbl := geolib.Str(jb, "label")
					if lbl == "" {
						lbl = act
					}
					sendJSON(w, 409, map[string]any{
						"ok":    false,
						"error": fmt.Sprintf("任务「%s」正在运行，会写同一份样本文件——等它结束后再上传", lbl),
					})
					return
				}
			}
		}
		var res map[string]any
		_ = geolib.ProjectLock(slug, func() error {
			res = sample.CollectImport(slug, records)
			return nil
		})
		code := 400
		if geolib.BoolVal(res, "ok") {
			code = 200
		}
		sendJSON(w, code, res)

	case strings.HasPrefix(p, "/api/job/") && strings.HasSuffix(p, "/stop"):
		jid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/job/"), "/stop")
		sendJSON(w, 200, map[string]any{"ok": jobs.Stop(jid)})

	case strings.HasPrefix(p, "/api/config/"):
		slug := strings.TrimPrefix(p, "/api/config/")
		var saveErr error
		_ = geolib.ProjectLock(slug, func() error {
			cur, _ := store.MustDefault().Projects().GetConfig(context.Background(), slug)
			if cur == nil {
				cur = map[string]any{}
			}
			for k, v := range body {
				cur[k] = v
			}
			saveErr = geolib.SaveConfig(slug, cur)
			return saveErr
		})
		if saveErr != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": saveErr.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})

	case strings.HasPrefix(p, "/api/facts/"):
		slug := strings.TrimPrefix(p, "/api/facts/")
		fp := filepath.Join(geolib.ProjectDir(slug), "content", "facts.md")
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.WriteFile(fp, []byte(geolib.Str(body, "text")), 0o644); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})

	case strings.HasPrefix(p, "/api/asset/"):
		slug := strings.TrimPrefix(p, "/api/asset/")
		base := filepath.Join(geolib.ProjectDir(slug), "assets")
		target, err := resolveSafe(base, geolib.Str(body, "path"))
		if err != nil {
			sendJSON(w, 403, map[string]any{"ok": false, "error": "非法路径"})
			return
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.WriteFile(target, []byte(geolib.Str(body, "text")), 0o644); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})

	case p == "/api/precheck":
		sendJSON(w, 200, analytics.Precheck(geolib.Str(body, "text")))

	case strings.HasPrefix(p, "/api/factcheck/"):
		slug := strings.TrimPrefix(p, "/api/factcheck/")
		items, ok := body["items"].([]any)
		if !ok {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "items 必须是数组"})
			return
		}
		var writeErr error
		_ = geolib.ProjectLock(slug, func() error {
			writeErr = store.MustDefault().States().SetState(context.Background(), slug, store.StateFactcheck, items)
			return writeErr
		})
		if writeErr != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": writeErr.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "count": len(items)})

	case strings.HasPrefix(p, "/api/content/"):
		slug := strings.TrimPrefix(p, "/api/content/")
		base := filepath.Join(geolib.ProjectDir(slug), "content")
		rel := strings.TrimSpace(geolib.Str(body, "path"))
		if strings.Contains(rel, "/") || strings.Contains(rel, "\\") || strings.Contains(rel, "..") ||
			strings.HasPrefix(rel, ".") || !strings.HasSuffix(rel, ".md") || len([]rune(rel)) <= 3 {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "文件名须是 .md，不能包含路径"})
			return
		}
		if err := os.MkdirAll(base, 0o755); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.WriteFile(filepath.Join(base, rel), []byte(geolib.Str(body, "text")), 0o644); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})

	case p == "/api/keys":
		allowed := make(map[string]bool)
		for _, spec := range sample.Providers {
			allowed[spec.KeyEnv] = true
			if spec.ModelEnv != "" {
				allowed[spec.ModelEnv] = true
			}
		}
		for _, spec := range publish.Publishers {
			for _, e := range spec.Env {
				allowed[e] = true
			}
		}
		updates, ok := body["updates"].(map[string]any)
		if !ok || len(updates) == 0 {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "updates 必须是非空对象"})
			return
		}
		var bad []string
		clean := make(map[string]string, len(updates))
		for k, v := range updates {
			if !allowed[k] {
				bad = append(bad, k)
			}
			s := ""
			if v != nil {
				s = strings.TrimSpace(fmt.Sprintf("%v", v))
			}
			if strings.ContainsAny(s, "\n\r") {
				sendJSON(w, 400, map[string]any{"ok": false, "error": "值不能包含换行"})
				return
			}
			clean[k] = s
		}
		if len(bad) > 0 {
			sort.Strings(bad)
			sendJSON(w, 400, map[string]any{"ok": false, "error": "不允许的变量：" + strings.Join(bad, ", ")})
			return
		}
		if err := WriteEnv(clean); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})

	case strings.HasPrefix(p, "/api/publishcfg/"):
		slug := strings.TrimPrefix(p, "/api/publishcfg/")
		code := geolib.Str(body, "platform")
		spec, ok := publish.Publishers[code]
		if !ok {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "未知渠道 " + code})
			return
		}
		keys := make(map[string]bool, len(spec.Cfg))
		for _, f := range spec.Cfg {
			keys[f.Key] = true
		}
		rawCfg, _ := body["cfg"].(map[string]any)
		clean := make(map[string]string)
		for k, v := range rawCfg {
			if keys[k] {
				s := ""
				if v != nil {
					s = strings.TrimSpace(fmt.Sprintf("%v", v))
				}
				clean[k] = s
			}
		}
		var saveErr error
		_ = geolib.ProjectLock(slug, func() error {
			cfg, _ := store.MustDefault().Projects().GetConfig(context.Background(), slug)
			if cfg == nil {
				cfg = map[string]any{}
			}
			pub := geolib.MapVal(cfg, "publishing")
			if pub == nil {
				pub = map[string]any{}
				cfg["publishing"] = pub
			}
			pub[code] = clean
			saveErr = geolib.SaveConfig(slug, cfg)
			return saveErr
		})
		if saveErr != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": saveErr.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})

	case strings.HasPrefix(p, "/api/publish/"):
		slug := strings.TrimPrefix(p, "/api/publish/")
		res := publish.Publish(slug, geolib.Str(body, "platform"), geolib.Str(body, "path"), geolib.Str(body, "title"))
		code := 400
		if geolib.BoolVal(res, "ok") {
			code = 200
		}
		sendJSON(w, code, res)

	case strings.HasPrefix(p, "/api/distribution/"):
		slug := strings.TrimPrefix(p, "/api/distribution/")
		qid := strings.TrimSpace(geolib.Str(body, "qid"))
		ch := strings.TrimSpace(geolib.Str(body, "channel"))
		if qid == "" || ch == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "缺 qid / channel"})
			return
		}
		var dist map[string]any
		var writeErr error
		_ = geolib.ProjectLock(slug, func() error {
			ctx := context.Background()
			st := store.MustDefault()
			rawDist, _, _ := st.States().GetState(ctx, slug, store.StateDistribution)
			dist, _ = rawDist.(map[string]any)
			if dist == nil {
				dist = map[string]any{}
			}
			if geolib.BoolVal(body, "on") {
				qmap := geolib.MapVal(dist, qid)
				if qmap == nil {
					qmap = map[string]any{}
					dist[qid] = qmap
				}
				qmap[ch] = geolib.NowISO()
			} else {
				if qmap := geolib.MapVal(dist, qid); qmap != nil {
					delete(qmap, ch)
					if len(qmap) == 0 {
						delete(dist, qid)
					}
				}
			}
			writeErr = st.States().SetState(ctx, slug, store.StateDistribution, dist)
			return writeErr
		})
		if writeErr != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": writeErr.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "distribution": dist})

	case p == "/api/questions-add":
		slug := geolib.Str(body, "slug")
		items, ok := body["items"].([]any)
		if slug == "" || !ok || len(items) == 0 {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "缺 slug / items"})
			return
		}
		var addedIDs []string
		var saveErr error
		_ = geolib.ProjectLock(slug, func() error {
			cfg, _ := store.MustDefault().Projects().GetConfig(context.Background(), slug)
			if cfg == nil {
				cfg = map[string]any{}
			}
			qs, _ := cfg["questions"].([]any)
			existing := make(map[string]bool)
			used := make(map[int]bool)
			for _, qq := range qs {
				if q, ok := qq.(map[string]any); ok {
					existing[strings.TrimSpace(geolib.Str(q, "text"))] = true
					if m := reQNum.FindStringSubmatch(geolib.Str(q, "id")); len(m) == 2 {
						if n, err := strconv.Atoi(m[1]); err == nil {
							used[n] = true
						}
					}
				}
			}
			series := map[string]int{"cn": 1, "global": 101, "both": 901}
			for _, ii := range items {
				it, _ := ii.(map[string]any)
				text := strings.TrimSpace(geolib.Str(it, "text"))
				mk := geolib.Str(it, "market")
				if _, ok := series[mk]; !ok {
					mk = "cn"
				}
				grp := strings.TrimSpace(geolib.Str(it, "group"))
				if grp == "" {
					grp = "场景"
				}
				if text == "" || existing[text] {
					continue
				}
				n := series[mk]
				for used[n] {
					n++
				}
				used[n] = true
				qid := fmt.Sprintf("q%03d", n)
				qs = append(qs, map[string]any{"id": qid, "group": grp, "market": mk, "text": text, "source": "expand"})
				existing[text] = true
				addedIDs = append(addedIDs, qid)
			}
			if addedIDs == nil {
				addedIDs = []string{}
			}
			if len(addedIDs) > 0 {
				cfg["questions"] = qs
				saveErr = geolib.SaveConfig(slug, cfg)
			}
			return saveErr
		})
		if saveErr != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": saveErr.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "added": len(addedIDs), "ids": addedIDs})

	case p == "/api/sample-import":
		slug := geolib.Str(body, "slug")
		file := strings.TrimSpace(geolib.Str(body, "file"))
		if file == "" || !strings.HasSuffix(file, ".md") {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "采样表文件名须为 .md"})
			return
		}
		samplesDir := filepath.Join(geolib.ProjectDir(slug), "samples")
		path, err := resolveSafe(samplesDir, file)
		if err != nil {
			sendJSON(w, 403, map[string]any{"ok": false, "error": "非法路径"})
			return
		}
		if txt, exists := body["text"]; exists && txt != nil {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			if err := os.WriteFile(path, []byte(fmt.Sprintf("%v", txt)), 0o644); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		sample.SampleImport(slug, path)
		sendJSON(w, 200, map[string]any{"ok": true})

	default:
		sendBytes(w, 404, []byte("not found"), "text/plain")
	}
}

func MonitorTick() {
	list, err := store.MustDefault().Projects().List(context.Background())
	if err != nil {
		return
	}
	today := geolib.Today()
	for _, cfg := range list {
		slug := geolib.Str(cfg, "slug")
		if slug == "" {
			continue
		}
		mon := geolib.MapVal(cfg, "monitor")
		every := geolib.IntVal(mon, "every_days")
		if every <= 0 || geolib.Str(mon, "next_run") > today {
			continue
		}
		if jobs.RunningFor(slug) != "" {
			continue
		}
		if _, err := jobs.Start(slug, "serve", nil); err != nil {
			geolib.Info(fmt.Sprintf("周期复跑跳过 %s：%v", slug, err))
			continue
		}
		mon["next_run"] = time.Now().AddDate(0, 0, every).Format("2006-01-02")
		cfg["monitor"] = mon
		_ = geolib.SaveConfig(slug, cfg)
		geolib.Info(fmt.Sprintf("周期复跑触发：%s，下次 %s", slug, geolib.Str(mon, "next_run")))
	}
}

func monitorLoop(stopCh <-chan struct{}) {
	ticker := time.NewTicker(1800 * time.Second)
	defer ticker.Stop()
	for {
		func() {
			defer func() {
				if r := recover(); r != nil {
					geolib.Info(fmt.Sprintf("周期复跑检查出错：%v", r))
				}
			}()
			MonitorTick()
		}()
		select {
		case <-stopCh:
			return
		case <-ticker.C:
		}
	}
}

func openBrowserURL(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}

func Run(port int, openBrowser bool, host, token string) {
	if port == 0 {
		port = 8765
	}
	if host == "" {
		host = os.Getenv("GEOLOOK_HOST")
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if token == "" {
		token = os.Getenv("GEOLOOK_TOKEN")
	}
	if host != "127.0.0.1" && host != "localhost" && token == "" {
		geolib.Die(fmt.Sprintf("绑定到 %s 会把看板暴露给网络上的所有人。先设置访问令牌再启动：export GEOLOOK_TOKEN=$(openssl rand -hex 16)", host))
	}

	origExit := geolib.ExitFunc
	geolib.ExitFunc = func(code int, msg string) { panic(geolib.ExitError{Code: code, Msg: msg}) }
	defer func() { geolib.ExitFunc = origExit }()

	jobs.ReapOrphans()
	stopCh := make(chan struct{})
	defer close(stopCh)
	go monitorLoop(stopCh)

	addr := fmt.Sprintf("%s:%d", host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		geolib.Die(fmt.Sprintf("监听 %s 失败：%v", addr, err))
	}

	dispHost := host
	if host == "0.0.0.0" {
		dispHost = "127.0.0.1"
	}
	u := fmt.Sprintf("http://%s:%d/", dispHost, port)
	suffix := ""
	if token != "" {
		suffix = "，访问需令牌（GEOLOOK_TOKEN）"
	}
	geolib.Info(fmt.Sprintf("看板已启动：%s（Ctrl+C 退出）%s", u, suffix))
	if openBrowser {
		time.AfterFunc(600*time.Millisecond, func() { openBrowserURL(u) })
	}

	srv := &http.Server{
		Handler:           NewHandler(token),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		geolib.Info("看板已停止")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		geolib.Die(err.Error())
	}
}
