package lifecycle

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func TestSingletonLockFiveConcurrentAcquires(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "bridge.lock")
	runtimePath := filepath.Join(dir, "runtime.json")

	var wins atomic.Int32
	var already atomic.Int32
	var wg sync.WaitGroup
	var winnersMu sync.Mutex
	var held []SingletonLock

	start := make(chan struct{})
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lk, err := AcquireSingletonLock(lockPath, runtimePath)
			if err == nil {
				wins.Add(1)
				winnersMu.Lock()
				held = append(held, lk)
				winnersMu.Unlock()
				return
			}
			if _, ok := IsAlreadyRunning(err); ok {
				already.Add(1)
				return
			}
			t.Errorf("unexpected lock error: %v", err)
		}()
	}
	close(start)
	wg.Wait()

	defer func() {
		for _, lk := range held {
			_ = lk.Release()
		}
	}()

	if wins.Load() != 1 || already.Load() != 4 {
		t.Fatalf("expected 1 winner and 4 already-running, got wins=%d already=%d", wins.Load(), already.Load())
	}

	// After releasing the winner, a new daemon must cleanly acquire the lock.
	if err := held[0].Release(); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	held = nil

	lk2, err := AcquireSingletonLock(lockPath, runtimePath)
	if err != nil {
		t.Fatalf("re-acquire after release failed: %v", err)
	}
	_ = lk2.Release()
}

func TestLifecycleUserStoppedForbidsResurrection(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(dir, "lifecycle.json"), func() time.Time { return now })

	dec, err := store.RecordStartup(false)
	if err != nil || !dec.AllowStart {
		t.Fatalf("initial start failed: dec=%+v err=%v", dec, err)
	}
	if _, err := store.RecordShutdown(ExitUserStopped); err != nil {
		t.Fatalf("RecordShutdown failed: %v", err)
	}

	canWake, code, _, err := store.CanShimWakeUp()
	if err != nil {
		t.Fatal(err)
	}
	if canWake || code != protocol.ErrServiceStoppedByUser {
		t.Fatalf("shim must NOT wake user-stopped daemon: canWake=%v code=%s", canWake, code)
	}

	dec2, err := store.RecordStartup(false)
	if err != nil {
		t.Fatal(err)
	}
	if dec2.AllowStart || dec2.Code != protocol.ErrServiceStoppedByUser {
		t.Fatalf("automatic restart must be refused after user stop: %+v", dec2)
	}

	// Explicit manual restart re-enables running state.
	dec3, err := store.RecordStartup(true)
	if err != nil || !dec3.AllowStart {
		t.Fatalf("manual restart should succeed: dec=%+v err=%v", dec3, err)
	}
}

func TestLifecycleCrashLoopCircuitBreakerAndManualReset(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(dir, "lifecycle.json"), func() time.Time { return now })

	// Boot 0 -> runs -> crashes (no RecordShutdown called)
	dec, err := store.RecordStartup(false)
	if err != nil || !dec.AllowStart {
		t.Fatalf("boot 0 failed: %+v %v", dec, err)
	}

	// Crash recovery 1 (at +10s) -> allowed (1 crash in 60s)
	now = now.Add(10 * time.Second)
	dec1, err := store.RecordStartup(false)
	if err != nil || !dec1.AllowStart || !dec1.RecoveredFromCrash {
		t.Fatalf("recovery 1 expected allow: %+v %v", dec1, err)
	}

	// Crash recovery 2 (at +20s) -> allowed (2 crashes in 60s)
	now = now.Add(10 * time.Second)
	dec2, err := store.RecordStartup(false)
	if err != nil || !dec2.AllowStart || !dec2.RecoveredFromCrash {
		t.Fatalf("recovery 2 expected allow: %+v %v", dec2, err)
	}

	// Crash recovery 3 (at +30s) -> 3rd crash within 60s => TRIP BREAKER!
	now = now.Add(10 * time.Second)
	dec3, err := store.RecordStartup(false)
	if err != nil {
		t.Fatal(err)
	}
	if dec3.AllowStart || !dec3.TrippedNow || dec3.Code != protocol.ErrServiceCrashLoop {
		t.Fatalf("expected circuit breaker trip on 3rd crash in 60s, got %+v", dec3)
	}

	// Shim must see SERVICE_CRASH_LOOP and refuse to wake up.
	canWake, code, st, err := store.CanShimWakeUp()
	if err != nil {
		t.Fatal(err)
	}
	if canWake || code != protocol.ErrServiceCrashLoop || st.CircuitBreaker.State != BreakerOpen {
		t.Fatalf("expected breaker open for shim: canWake=%v code=%s st=%+v", canWake, code, st)
	}

	// Manual restart clears crash window and closes circuit breaker.
	now = now.Add(5 * time.Second)
	dec4, err := store.RecordStartup(true)
	if err != nil || !dec4.AllowStart || dec4.State.CircuitBreaker.State != BreakerClosed || len(dec4.State.CrashWindowTimestamps) != 0 {
		t.Fatalf("expected manual restart to reset breaker, got %+v err=%v", dec4, err)
	}
}

func TestJournalRecoverOrphanKillsProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix process group test")
	}
	dir := t.TempDir()
	js := NewJournalStore(filepath.Join(dir, "active-task-journal.json"), nil)

	cmd := exec.Command("/bin/sleep", "30")
	PrepareAgentCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	mp, err := AttachStartedAgent(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("AttachStartedAgent: %v", err)
	}
	defer func() {
		_ = cmd.Wait()
	}()

	err = js.Save(TaskJournalEntry{
		TaskID:           "task_orphan",
		SessionID:        "sess_1",
		Origin:           "sidepanel",
		AgentID:          "claude-code",
		AgentPGID:        mp.PGID(),
		AgentStartTime:   mp.StartTimeUnix(),
		ClientInstanceID: "chrome_1",
		WindowID:         1,
		AllowedTabIDs:    []int{101},
		State:            "running",
	})
	if err != nil {
		t.Fatalf("Save journal: %v", err)
	}

	// Mismatched start time must NOT kill the process (PID reuse protection).
	if KillOrphanProcessGroup(mp.PGID(), mp.StartTimeUnix()-3600) {
		t.Fatalf("expected PID-reuse guard to skip mismatched startTime")
	}

	entry, killed, err := js.RecoverOrphan()
	if err != nil {
		t.Fatalf("RecoverOrphan failed: %v", err)
	}
	if !killed || entry == nil || entry.State != "interrupted" || entry.AgentPGID != 0 {
		t.Fatalf("expected orphan kill & interrupted state, got killed=%v entry=%+v", killed, entry)
	}
}
