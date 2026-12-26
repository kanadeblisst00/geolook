package jobs

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kanadeblisst00/geolook/internal/geolib"
	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

type fakeProc struct {
	pid int
	ch  chan int
}

func (f *fakeProc) PID() int { return f.pid }
func (f *fakeProc) Wait() (int, error) {
	code := <-f.ch
	return code, nil
}
func (f *fakeProc) KillGroup(_ syscall.Signal) error {
	close(f.ch)
	return nil
}

func setupJobsTest(t *testing.T) func() {
	t.Helper()
	storetest.UseTestStore(t, &JobsDir)
	origStart := StartCmdFunc
	origKill := KillFunc
	origGetpgid := GetpgidFunc
	ClearForTest()
	return func() {
		StartCmdFunc = origStart
		KillFunc = origKill
		GetpgidFunc = origGetpgid
		ClearForTest()
	}
}

func writeTestJob(t *testing.T, id string, extra map[string]any) {
	t.Helper()
	j := map[string]any{
		"id": id, "slug": "x", "action": "audit", "label": "页面体检",
		"status": "running", "started_at": "2026-07-28T10:00:00",
		"finished_at": nil, "exit_code": nil,
	}
	for k, v := range extra {
		j[k] = v
	}
	if err := store.MustDefault().Jobs().UpsertJob(context.Background(), j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}
}

func TestReapOrphans(t *testing.T) {
	defer setupJobsTest(t)()

	writeTestJob(t, "deadjob12345", map[string]any{"pid": 999999})
	KillFunc = func(_ int, _ syscall.Signal) error { return syscall.ESRCH }
	if n := ReapOrphans(); n != 1 {
		t.Fatalf("expected 1 reaped, got %d", n)
	}
	j := Get("deadjob12345")
	if j["status"] != "interrupted" || j["finished_at"] == nil {
		t.Fatalf("unexpected dead job: %#v", j)
	}

	writeTestJob(t, "livejob12345", map[string]any{"pid": os.Getpid()})
	KillFunc = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	if n := ReapOrphans(); n != 0 {
		t.Fatalf("expected 0 reaped for live pid, got %d", n)
	}

	writeTestJob(t, "donejob123456", map[string]any{"status": "done", "pid": 999999})
	if n := ReapOrphans(); n != 0 {
		t.Fatalf("expected 0 reaped for done job, got %d", n)
	}

	writeTestJob(t, "youngjob12345", map[string]any{"started_at": geolib.NowISO()})
	if n := ReapOrphans(); n != 0 {
		t.Fatalf("expected 0 reaped for young job without pid, got %d", n)
	}

	writeTestJob(t, "oldjob1234567", map[string]any{"started_at": "2023-11-14T22:13:20Z"})
	if n := ReapOrphans(); n != 1 {
		t.Fatalf("expected 1 reaped for old job without pid, got %d", n)
	}
}

func TestStartAndStop(t *testing.T) {
	defer setupJobsTest(t)()

	StartCmdFunc = func(_ string, _ []string, _ *os.File, _ string) (ProcessHandle, error) {
		return nil, errors.New("boom")
	}
	if _, err := Start("x", "audit", nil); err == nil {
		t.Fatal("expected start error")
	}
	recent := Recent("x", 10)
	if len(recent) != 1 || recent[0]["status"] != "failed" || !strings.Contains(geolib.Str(recent[0], "error"), "boom") {
		t.Fatalf("unexpected failed job: %#v", recent)
	}

	ch := make(chan int, 1)
	ch <- 0
	StartCmdFunc = func(_ string, _ []string, _ *os.File, _ string) (ProcessHandle, error) {
		return &fakeProc{pid: 424242, ch: ch}, nil
	}
	job, err := Start("x", "audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	j := Get(job["id"].(string))
	if int(j["pid"].(float64)) != 424242 {
		t.Fatalf("expected pid 424242, got %v", j["pid"])
	}
	time.Sleep(50 * time.Millisecond)

	writeTestJob(t, "orphan1234567", map[string]any{"pid": 31337})
	GetpgidFunc = func(_ int) (int, error) { return 31337, nil }
	var killedPgid int
	KillFunc = func(pid int, _ syscall.Signal) error {
		killedPgid = pid
		return nil
	}
	if !Stop("orphan1234567") || killedPgid != -31337 {
		t.Fatalf("expected stop fallback to killpg -31337, got %d", killedPgid)
	}
	if Get("orphan1234567")["status"] != "stopped" {
		t.Fatal("expected stopped status")
	}
	if Stop("nosuchjob000") || Get("nosuchjob000") != nil {
		t.Fatal("unknown job should return false/nil")
	}

	// JobID traversal rejection
	if Get("../foo") != nil || Stop("../foo") {
		t.Fatal("invalid jobID should be rejected")
	}
	if txt, off := Tail("../foo", 0); txt != "" || off != 0 {
		t.Fatalf("invalid jobID Tail should return empty, got %q %d", txt, off)
	}

	// Incremental Tail reading
	logP := logPath("tailjob1")
	_ = os.WriteFile(logP, []byte("line1\n"), 0o644)
	t1, off1 := Tail("tailjob1", 0)
	if t1 != "line1\n" || off1 != 6 {
		t.Fatalf("unexpected first tail: %q %d", t1, off1)
	}
	_ = os.WriteFile(logP, []byte("line1\nline2\n"), 0o644)
	t2, off2 := Tail("tailjob1", off1)
	if t2 != "line2\n" || off2 != 12 {
		t.Fatalf("unexpected second tail: %q %d", t2, off2)
	}
}

func TestConcurrentStartSingleWinner(t *testing.T) {
	defer setupJobsTest(t)()
	gate := make(chan int)
	var starts int32
	StartCmdFunc = func(_ string, _ []string, _ *os.File, _ string) (ProcessHandle, error) {
		atomic.AddInt32(&starts, 1)
		return &fakeProc{pid: 12345, ch: gate}, nil
	}
	var wg sync.WaitGroup
	var okCount int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Start("conc", "audit", nil); err == nil {
				atomic.AddInt32(&okCount, 1)
			}
		}()
	}
	wg.Wait()
	close(gate)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && RunningFor("conc") != "" {
		time.Sleep(10 * time.Millisecond)
	}
	if okCount != 1 || starts != 1 {
		t.Fatalf("expected exactly 1 winner, got ok=%d starts=%d", okCount, starts)
	}
}
