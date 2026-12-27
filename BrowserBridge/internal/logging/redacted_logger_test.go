package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRedactedLoggerZeroPayloadLeak(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	logger := NewRedactedLogger(Options{
		Dir: dir,
		Now: func() time.Time { return now },
	})
	defer logger.Close()

	logger.Info("tool_executed", map[string]any{
		"taskId":     "task_123",
		"toolName":   "browser_type",
		"host":       "www.douyin.com",
		"durationMs": 42,
		"prompt":     "帮我打开抖音找 MrBeast",
		"inputValue": "my-secret-password",
		"dom":        "<html>sensitive</html>",
		"authToken":  "bearer-xyz",
	})

	logPath := filepath.Join(dir, "bridge-2026-12-27.jsonl")
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "task_123") || !strings.Contains(text, "www.douyin.com") {
		t.Fatalf("expected whitelisted metadata in log: %s", text)
	}
	for _, forbidden := range []string{"MrBeast", "my-secret-password", "sensitive", "bearer-xyz"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("log leaked forbidden content %q: %s", forbidden, text)
		}
	}
}

func TestRedactedLoggerRotationAndRetention(t *testing.T) {
	dir := t.TempDir()
	// Pre-populate an 8-day-old file that must be pruned.
	oldFile := filepath.Join(dir, "bridge-2026-12-18.jsonl")
	if err := os.WriteFile(oldFile, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keepFile := filepath.Join(dir, "bridge-2026-12-25.jsonl")
	if err := os.WriteFile(keepFile, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	logger := NewRedactedLogger(Options{
		Dir:          dir,
		MaxFileBytes: 220, // force quick rotation
		RetainDays:   7,
		Now:          func() time.Time { return now },
	})
	defer logger.Close()

	for i := 0; i < 6; i++ {
		logger.Info("heartbeat_check", map[string]any{
			"component": "gateway",
			"taskId":    "task_rotate",
			"pid":       1000 + i,
		})
	}

	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected old log file to be pruned")
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("expected recent log file to remain: %v", err)
	}
	rotated := filepath.Join(dir, "bridge-2026-12-27.1.jsonl")
	if _, err := os.Stat(rotated); err != nil {
		t.Fatalf("expected rotated file %s to exist: %v", rotated, err)
	}
}

func TestRedactedLoggerDegradesToRingOnWriteFailure(t *testing.T) {
	tmp := t.TempDir()
	// Point Dir to a regular file so MkdirAll fails cleanly.
	blockingFile := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	logger := NewRedactedLogger(Options{
		Dir:          filepath.Join(blockingFile, "logs"),
		RingCapacity: 3,
	})
	defer logger.Close()

	for i := 0; i < 5; i++ {
		logger.Warn("disk_unavailable", map[string]any{"crashCount": i})
	}
	if !logger.IsDegraded() {
		t.Fatalf("expected logger to be in degraded ring mode")
	}
	snap := logger.RingSnapshot()
	if len(snap) != 3 {
		t.Fatalf("expected ring capacity 3, got %d", len(snap))
	}
	if snap[0].Fields["crashCount"] != 2 || snap[2].Fields["crashCount"] != 4 {
		t.Fatalf("unexpected ring order: %+v", snap)
	}
}
