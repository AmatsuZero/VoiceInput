package logging

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

const (
	DefaultMaxFileBytes = 5 * 1024 * 1024 // 5 MB per file
	DefaultRetainDays   = 7
	DefaultRingCapacity = 512
	debugMaxValueLen    = 256
)

// allowedFields is the strict zero-content metadata whitelist (design §4.4).
// Any field not in this set is redacted unless VOICEINPUT_BRIDGE_DEBUG_PAYLOAD=1,
// and secrets (token/cookie/password/authorization) are ALWAYS redacted.
var allowedFields = map[string]struct{}{
	"action":           {},
	"agentId":          {},
	"browserType":      {},
	"clientInstanceId": {},
	"cmdId":            {},
	"component":        {},
	"crashCount":       {},
	"durationMs":       {},
	"errorCode":        {},
	"event":            {},
	"exitCode":         {},
	"host":             {},
	"msgType":          {},
	"pgid":             {},
	"pid":              {},
	"port":             {},
	"reason":           {},
	"riskRuleId":       {},
	"rssBytes":         {},
	"sessionId":        {},
	"state":            {},
	"taskId":           {},
	"toolName":         {},
	"transport":        {},
	"version":          {},
	"windowId":         {},
}

var alwaysSecretSubstrings = []string{
	"token",
	"secret",
	"password",
	"passwd",
	"cookie",
	"authorization",
	"bearer",
	"apikey",
	"api_key",
}

// Entry represents one structured JSONL log record.
type Entry struct {
	Timestamp string         `json:"ts"`
	Level     string         `json:"level"`
	Message   string         `json:"msg"`
	Fields    map[string]any `json:"fields,omitempty"`
}

// Options configures the RedactedLogger.
type Options struct {
	Dir           string
	MaxFileBytes  int64
	RetainDays    int
	RingCapacity  int
	DebugPayload  bool
	Now           func() time.Time
}

// RedactedLogger writes strictly redacted rolling JSONL logs and degrades to an
// in-memory ring buffer if disk writes fail.
type RedactedLogger struct {
	mu           sync.Mutex
	dir          string
	maxFileBytes int64
	retainDays   int
	debugPayload bool
	now          func() time.Time

	curDate     string
	curSeq      int
	curFile     *os.File
	curBytes    int64
	degraded    bool
	ring        []Entry
	ringCap     int
	ringNext    int
	ringFull    bool
	lastClean   string
}

// NewRedactedLogger creates a rolling JSONL logger. If dir is empty or unwritable,
// it silently degrades to the in-memory ring buffer without failing startup.
func NewRedactedLogger(opts Options) *RedactedLogger {
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = DefaultMaxFileBytes
	}
	if opts.RetainDays <= 0 {
		opts.RetainDays = DefaultRetainDays
	}
	if opts.RingCapacity <= 0 {
		opts.RingCapacity = DefaultRingCapacity
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if !opts.DebugPayload && os.Getenv("VOICEINPUT_BRIDGE_DEBUG_PAYLOAD") == "1" {
		opts.DebugPayload = true
	}

	l := &RedactedLogger{
		dir:          opts.Dir,
		maxFileBytes: opts.MaxFileBytes,
		retainDays:   opts.RetainDays,
		debugPayload: opts.DebugPayload,
		now:          opts.Now,
		ring:         make([]Entry, 0, opts.RingCapacity),
		ringCap:      opts.RingCapacity,
	}
	if opts.Dir == "" {
		l.degraded = true
	}
	return l
}

// Info logs an informational metadata record.
func (l *RedactedLogger) Info(msg string, fields map[string]any) {
	l.log("INFO", msg, fields)
}

// Warn logs a warning metadata record.
func (l *RedactedLogger) Warn(msg string, fields map[string]any) {
	l.log("WARN", msg, fields)
}

// Error logs an error metadata record.
func (l *RedactedLogger) Error(msg string, fields map[string]any) {
	l.log("ERROR", msg, fields)
}

// CurrentLogPath returns the active log file path (or directory hint if not yet opened).
func (l *RedactedLogger) CurrentLogPath() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.curFile != nil {
		return l.curFile.Name()
	}
	if l.dir == "" {
		return ""
	}
	return filepath.Join(l.dir, fmt.Sprintf("bridge-%s.jsonl", l.now().UTC().Format("2006-01-02")))
}

// IsDegraded reports whether disk persistence failed and entries are held in memory.
func (l *RedactedLogger) IsDegraded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.degraded
}

// RingSnapshot returns a chronological copy of buffered entries in memory.
func (l *RedactedLogger) RingSnapshot() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.ringFull {
		out := make([]Entry, len(l.ring))
		copy(out, l.ring)
		return out
	}
	out := make([]Entry, 0, l.ringCap)
	out = append(out, l.ring[l.ringNext:]...)
	out = append(out, l.ring[:l.ringNext]...)
	return out
}

// Close flushes and closes the active log file.
func (l *RedactedLogger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.curFile != nil {
		err := l.curFile.Close()
		l.curFile = nil
		return err
	}
	return nil
}

func (l *RedactedLogger) log(level, msg string, fields map[string]any) {
	now := l.now().UTC()
	entry := Entry{
		Timestamp: now.Format(time.RFC3339Nano),
		Level:     level,
		Message:   msg,
		Fields:    l.sanitize(fields),
	}

	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	raw = append(raw, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()

	l.appendRingLocked(entry)
	if l.dir == "" {
		l.degraded = true
		return
	}
	if err := l.writeDiskLocked(now, raw); err != nil {
		l.degraded = true
		if l.curFile != nil {
			_ = l.curFile.Close()
			l.curFile = nil
		}
		return
	}
	l.degraded = false
}

func (l *RedactedLogger) sanitize(fields map[string]any) map[string]any {
	if len(fields) == 0 {
		return nil
	}
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		if isAlwaysSecretKey(k) {
			out[k] = "[REDACTED]"
			continue
		}
		if _, ok := allowedFields[k]; ok {
			out[k] = v
			continue
		}
		if l.debugPayload {
			s := fmt.Sprintf("%v", v)
			if len(s) > debugMaxValueLen {
				s = s[:debugMaxValueLen] + "...(truncated)"
			}
			out[k] = s
			continue
		}
		out[k] = "[REDACTED]"
	}
	return out
}

func isAlwaysSecretKey(k string) bool {
	lower := strings.ToLower(k)
	for _, sub := range alwaysSecretSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func (l *RedactedLogger) appendRingLocked(e Entry) {
	if len(l.ring) < l.ringCap {
		l.ring = append(l.ring, e)
		if len(l.ring) == l.ringCap {
			l.ringFull = true
			l.ringNext = 0
		}
		return
	}
	l.ring[l.ringNext] = e
	l.ringNext = (l.ringNext + 1) % l.ringCap
	l.ringFull = true
}

func (l *RedactedLogger) writeDiskLocked(now time.Time, line []byte) error {
	dateStr := now.Format("2006-01-02")
	needRotate := l.curFile == nil || l.curDate != dateStr || (l.curBytes+int64(len(line)) > l.maxFileBytes)
	if needRotate {
		if l.curFile != nil {
			_ = l.curFile.Close()
			l.curFile = nil
		}
		if err := config.EnsurePrivateDir(l.dir); err != nil {
			return err
		}
		if l.curDate != dateStr {
			l.curDate = dateStr
			l.curSeq = l.findNextSeqLocked(dateStr)
		} else {
			l.curSeq++
		}
		path := l.logFilePath(dateStr, l.curSeq)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return err
		}
		l.curFile = f
		l.curBytes = info.Size()

		if l.lastClean != dateStr {
			l.cleanupOldFilesLocked(now)
			l.lastClean = dateStr
		}
	}

	n, err := l.curFile.Write(line)
	if err != nil {
		return err
	}
	l.curBytes += int64(n)
	return nil
}

func (l *RedactedLogger) logFilePath(dateStr string, seq int) string {
	if seq == 0 {
		return filepath.Join(l.dir, fmt.Sprintf("bridge-%s.jsonl", dateStr))
	}
	return filepath.Join(l.dir, fmt.Sprintf("bridge-%s.%d.jsonl", dateStr, seq))
}

func (l *RedactedLogger) findNextSeqLocked(dateStr string) int {
	base := l.logFilePath(dateStr, 0)
	info, err := os.Stat(base)
	if err != nil {
		return 0
	}
	if info.Size() < l.maxFileBytes {
		return 0
	}
	for seq := 1; seq < 1000; seq++ {
		p := l.logFilePath(dateStr, seq)
		st, err := os.Stat(p)
		if err != nil || st.Size() < l.maxFileBytes {
			return seq
		}
	}
	return 1000
}

func (l *RedactedLogger) cleanupOldFilesLocked(now time.Time) {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -l.retainDays).Format("2006-01-02")
	var toDelete []string
	for _, de := range entries {
		name := de.Name()
		if !strings.HasPrefix(name, "bridge-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		// bridge-YYYY-MM-DD(.N).jsonl
		if len(name) < len("bridge-2006-01-02.jsonl") {
			continue
		}
		datePart := name[len("bridge-") : len("bridge-")+10]
		if datePart < cutoff {
			toDelete = append(toDelete, filepath.Join(l.dir, name))
		}
	}
	sort.Strings(toDelete)
	for _, p := range toDelete {
		_ = os.Remove(p)
	}
}
