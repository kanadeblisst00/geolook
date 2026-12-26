package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
)

var (
	JobsDir = filepath.Join(geolib.Root, ".jobs")
	reJobID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

func validJobID(jobID string) bool {
	return reJobID.MatchString(jobID)
}

type ActionSpec struct {
	Label string   `json:"label"`
	Args  []string `json:"args"`
	Desc  string   `json:"desc"`
	Slow  bool     `json:"slow,omitempty"`
}

var Actions = map[string]ActionSpec{
	"crawl":        {Label: "抓取站点", Args: []string{"--max-pages"}, Desc: "重新抓取官网页面"},
	"audit":        {Label: "页面体检", Args: []string{}, Desc: "六维打分"},
	"sample":       {Label: "AI 答案采样", Args: []string{"--limit", "--repeat", "--platforms"}, Desc: "打问题库到各平台", Slow: true},
	"bootstrap":    {Label: "自动推导底座", Args: []string{"--skip-llm"}, Desc: "从官网正文推出品牌事实、竞品、问题库", Slow: true},
	"deliverables": {Label: "出三份交付物", Args: []string{}, Desc: "诊断报告 / 优化方案 / 执行方案"},
	"plan":         {Label: "生成工单", Args: []string{}, Desc: "诊断结果 → 带验收标准的工单"},
	"expand":       {Label: "拓词扩题", Args: []string{"--no-llm"}, Desc: "下拉词扩出真实需求候选题（入库需手动勾选）"},
	"blueprint":    {Label: "生成建设蓝图", Args: []string{}, Desc: "在哪些平台建、建什么内容、覆盖度"},
	"generate":     {Label: "生成资产", Args: []string{"--asset", "--draft", "--draft-limit"}, Desc: "llms.txt / JSON-LD / 片段 / 大纲"},
	"lint":         {Label: "初稿风险检查", Args: []string{}, Desc: "查 AI 初稿的编造风险"},
	"report":       {Label: "生成报告", Args: []string{}, Desc: "Markdown + HTML"},
	"verify":       {Label: "自动验收", Args: []string{"--no-recrawl"}, Desc: "重抓并判定工单是否闭环", Slow: true},
	"deliver":      {Label: "打包交付", Args: []string{}, Desc: "客户交付包"},
	"sample-sheet": {Label: "导出人工采样表", Args: []string{}, Desc: "无 API 平台用"},
	"autopilot":    {Label: "全自动引导", Args: []string{"--no-sample", "--limit", "--skip-llm"}, Desc: "推导底座 → 采样 → 工单 → 资产 → 三份交付物", Slow: true},
	"serve":        {Label: "跑完整周期", Args: []string{"--max-pages", "--limit", "--no-sample", "--draft", "--draft-limit"}, Desc: "抓取→体检→采样→工单→资产→报告→验收→交付", Slow: true},
}

var FlagArgs = map[string]bool{
	"--no-recrawl": true, "--draft": true, "--no-sample": true, "--skip-llm": true, "--no-llm": true,
}

type ProcessHandle interface {
	PID() int
	Wait() (int, error)
	KillGroup(sig syscall.Signal) error
}

type realProcess struct {
	cmd *exec.Cmd
}

func (p *realProcess) PID() int { return p.cmd.Process.Pid }
func (p *realProcess) Wait() (int, error) {
	err := p.cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return -int(ws.Signal()), err
		}
		return ee.ExitCode(), err
	}
	return 1, err
}
func (p *realProcess) KillGroup(sig syscall.Signal) error {
	pgid, err := syscall.Getpgid(p.cmd.Process.Pid)
	if err == nil {
		return syscall.Kill(-pgid, sig)
	}
	return p.cmd.Process.Signal(sig)
}

var (
	mu       sync.Mutex
	running  = make(map[string]string)
	starting = make(map[string]bool)
	procs    = make(map[string]ProcessHandle)

	StartCmdFunc = defaultStartCmd
	KillFunc     = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	GetpgidFunc  = syscall.Getpgid
	BinPathFunc  = os.Executable
)

func defaultStartCmd(bin string, args []string, logf *os.File, dir string) (ProcessHandle, error) {
	cmd := exec.Command(bin, args...)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &realProcess{cmd: cmd}, nil
}

func logPath(jobID string) string { return filepath.Join(JobsDir, jobID+".log") }

func writeJob(job map[string]any) {
	_ = store.MustDefault().Jobs().UpsertJob(context.Background(), job)
}

func Get(jobID string) map[string]any {
	if !validJobID(jobID) {
		return nil
	}
	j, ok, _ := store.MustDefault().Jobs().GetJob(context.Background(), jobID)
	if !ok {
		return nil
	}
	return j
}

func Tail(jobID string, offset int) (string, int) {
	if !validJobID(jobID) {
		return "", offset
	}
	f, err := os.Open(logPath(jobID))
	if err != nil {
		return "", offset
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", offset
	}
	size := int(st.Size())
	if offset < 0 {
		offset = 0
	}
	if offset >= size {
		return "", size
	}
	if _, err := f.Seek(int64(offset), io.SeekStart); err != nil {
		return "", offset
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", offset
	}
	return string(data), offset + len(data)
}

func RunningFor(slug string) string {
	mu.Lock()
	jid := running[slug]
	isBusy := starting[jid] || procs[jid] != nil
	mu.Unlock()
	if jid == "" {
		return ""
	}
	if isBusy {
		return jid
	}
	j := Get(jid)
	if j != nil && geolib.Str(j, "status") == "running" {
		return jid
	}
	return ""
}

func Recent(slug string, limits ...int) []map[string]any {
	limit := 12
	if len(limits) > 0 && limits[0] > 0 {
		limit = limits[0]
	}
	list, err := store.MustDefault().Jobs().RecentJobs(context.Background(), slug, limit)
	if err != nil || len(list) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(list))
	for _, j := range list {
		delete(j, "cmd")
		out = append(out, j)
	}
	return out
}

func newJobID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func cloneJobMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func releaseSlug(slug, jid string) {
	mu.Lock()
	if running[slug] == jid {
		delete(running, slug)
	}
	delete(starting, jid)
	mu.Unlock()
}

func Start(slug, action string, params map[string]any) (map[string]any, error) {
	spec, ok := Actions[action]
	if !ok {
		return nil, fmt.Errorf("不支持的动作：%s", action)
	}

	jid := newJobID()
	mu.Lock()
	cur := running[slug]
	if cur == "" {
		running[slug] = jid
		starting[jid] = true
		mu.Unlock()
	} else {
		isBusy := starting[cur] || procs[cur] != nil
		mu.Unlock()
		if isBusy {
			return nil, fmt.Errorf("该项目已有任务在运行，等它结束或先停止")
		}
		if j := Get(cur); j != nil && geolib.Str(j, "status") == "running" {
			return nil, fmt.Errorf("该项目已有任务在运行，等它结束或先停止")
		}
		mu.Lock()
		if cur2 := running[slug]; cur2 != "" && cur2 != cur {
			mu.Unlock()
			return nil, fmt.Errorf("该项目已有任务在运行，等它结束或先停止")
		}
		running[slug] = jid
		starting[jid] = true
		mu.Unlock()
	}

	jobsDir := JobsDir
	args := []string{action, "--slug", slug}
	allowedArgs := make(map[string]bool, len(spec.Args))
	for _, a := range spec.Args {
		allowedArgs[a] = true
	}
	for k, v := range params {
		flag := k
		if !strings.HasPrefix(flag, "--") {
			flag = "--" + k
		}
		if !allowedArgs[flag] {
			continue
		}
		if FlagArgs[flag] {
			if isTruthy(v) {
				args = append(args, flag)
			}
		} else if v != nil && v != "" {
			if arr, ok := v.([]any); ok && len(arr) == 0 {
				continue
			}
			args = append(args, flag, fmt.Sprintf("%v", v))
		}
	}

	job := map[string]any{
		"id":          jid,
		"slug":        slug,
		"action":      action,
		"label":       spec.Label,
		"status":      "running",
		"started_at":  geolib.NowISO(),
		"finished_at": nil,
		"exit_code":   nil,
		"cmd":         "geolook " + strings.Join(args, " "),
	}
	_ = os.MkdirAll(jobsDir, 0o755)
	writeJob(job)

	logf, err := os.OpenFile(filepath.Join(jobsDir, jid+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		releaseSlug(slug, jid)
		return nil, err
	}
	_, _ = fmt.Fprintf(logf, "$ geolook %s\n", strings.Join(args, " "))

	bin, err := BinPathFunc()
	if err != nil {
		bin = "geolook"
	}
	proc, err := StartCmdFunc(bin, args, logf, geolib.Root)
	if err != nil {
		_ = logf.Close()
		job["status"] = "failed"
		job["error"] = err.Error()
		job["finished_at"] = geolib.NowISO()
		writeJob(job)
		releaseSlug(slug, jid)
		return nil, err
	}
	job["pid"] = proc.PID()
	writeJob(job)
	ret := cloneJobMap(job)

	mu.Lock()
	delete(starting, jid)
	procs[jid] = proc
	mu.Unlock()

	go func(baseJob map[string]any) {
		code, _ := proc.Wait()
		_ = logf.Close()
		j := Get(jid)
		if j == nil {
			j = cloneJobMap(baseJob)
		}
		if code == 0 {
			j["status"] = "done"
		} else if code < 0 {
			j["status"] = "stopped"
		} else {
			j["status"] = "failed"
		}
		j["exit_code"] = code
		j["finished_at"] = geolib.NowISO()
		writeJob(j)
		mu.Lock()
		if running[slug] == jid {
			delete(running, slug)
		}
		delete(procs, jid)
		mu.Unlock()
	}(cloneJobMap(job))

	return ret, nil
}

func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	}
	return true
}

func Stop(jobID string) bool {
	if !validJobID(jobID) {
		return false
	}
	mu.Lock()
	proc := procs[jobID]
	mu.Unlock()
	if proc != nil {
		_ = proc.KillGroup(syscall.SIGTERM)
		return true
	}
	job := Get(jobID)
	if job == nil || geolib.Str(job, "status") != "running" {
		return false
	}
	pid := geolib.IntVal(job, "pid")
	if pid <= 0 {
		return false
	}
	pgid, err := GetpgidFunc(pid)
	if err != nil {
		return false
	}
	if err := KillFunc(-pgid, syscall.SIGTERM); err != nil {
		return false
	}
	job["status"] = "stopped"
	job["finished_at"] = geolib.NowISO()
	writeJob(job)
	return true
}

func parseJobTimestamp(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func ReapOrphans() int {
	list, err := store.MustDefault().Jobs().ListRunningJobs(context.Background())
	if err != nil || len(list) == 0 {
		return 0
	}
	reaped := 0
	for _, job := range list {
		if geolib.Str(job, "status") != "running" {
			continue
		}
		pid := geolib.IntVal(job, "pid")
		if pid <= 0 {
			if ts, ok := parseJobTimestamp(geolib.Str(job, "started_at")); ok && time.Since(ts) < 60*time.Second {
				continue
			}
		}
		alive := false
		if pid > 0 {
			err := KillFunc(pid, 0)
			if err == nil || errors.Is(err, syscall.EPERM) {
				alive = true
			}
		}
		if alive {
			continue
		}
		job["status"] = "interrupted"
		job["finished_at"] = geolib.NowISO()
		writeJob(job)
		reaped++
	}
	if reaped > 0 {
		geolib.Info(fmt.Sprintf("回收了 %d 个中断的任务记录", reaped))
	}
	return reaped
}

// ClearForTest resets in-memory job state during unit tests.
func ClearForTest() {
	mu.Lock()
	running = make(map[string]string)
	starting = make(map[string]bool)
	procs = make(map[string]ProcessHandle)
	mu.Unlock()
}
