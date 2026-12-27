package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/mcpserver"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

func TestWorkspaceIsolationAndPermissions(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workspaces")
	ws, err := PrepareWorkspace(root, "sess_01", "task_01", "http://127.0.0.1:19210/mcp", "secret_token_123")
	if err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws.Dir, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("isolated workspace must not contain .git")
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(ws.MCPConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 mcp-config.json, got %o", st.Mode().Perm())
		}
	}
	RemoveMCPConfig(ws.MCPConfigPath)
	if _, err := os.Stat(ws.MCPConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected ephemeral mcp-config.json to be deleted")
	}
}

func TestProbeFailClosedRejectsOldCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub test")
	}
	dir := t.TempDir()
	fakeClaude := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo '1.0.0-old'; exit 0; fi\necho 'Usage: claude --help (missing safe-mode)'\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	av := ProbeClaudeBinary(context.Background(), fakeClaude)
	if av.Status != "sandbox_unsupported" {
		t.Fatalf("Fail-Closed MUST reject old claude binary lacking sandbox flags, got %+v", av)
	}
}

func TestStreamParsersClaudeAndCodex(t *testing.T) {
	claudeLines := []string{
		`{"type":"assistant","session_id":"cl_sess_99","message":{"content":[{"type":"tool_use","name":"mcp__voiceinput_browser__browser_snapshot"},{"type":"text","text":"正在分析抖音页面"}]}}`,
		`{"type":"result","session_id":"cl_sess_99","result":"已找到 MrBeast 最高播放量视频"}`,
	}
	var gotSess, gotStep, gotMsg, gotDone bool
	for _, ln := range claudeLines {
		for _, ev := range ParseClaudeStreamLine([]byte(ln)) {
			switch ev.Kind {
			case EventSessionID:
				gotSess = ev.AgentSessionID == "cl_sess_99"
			case EventStepUpdate:
				gotStep = true
			case EventAssistantMessage:
				gotMsg = true
			case EventDone:
				gotDone = true
			}
		}
	}
	if !gotSess || !gotStep || !gotMsg || !gotDone {
		t.Fatalf("missing parsed Claude events: sess=%v step=%v msg=%v done=%v", gotSess, gotStep, gotMsg, gotDone)
	}

	codexLines := []string{
		`{"type":"thread.started","thread_id":"th_42"}`,
		`{"type":"item.completed","item":{"type":"mcp_tool_call","tool":"browser_click"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"完成点击"}}`,
		`{"type":"turn.completed"}`,
	}
	gotSess, gotStep, gotMsg, gotDone = false, false, false, false
	for _, ln := range codexLines {
		for _, ev := range ParseCodexEventLine([]byte(ln)) {
			switch ev.Kind {
			case EventSessionID:
				gotSess = ev.AgentSessionID == "th_42"
			case EventStepUpdate:
				gotStep = true
			case EventAssistantMessage:
				gotMsg = true
			case EventDone:
				gotDone = true
			}
		}
	}
	if !gotSess || !gotStep || !gotMsg || !gotDone {
		t.Fatalf("missing parsed Codex events: sess=%v step=%v msg=%v done=%v", gotSess, gotStep, gotMsg, gotDone)
	}
}

type fakeAgentAdapter struct {
	id         string
	behavior   string // "hang" | "crash" | "complete"
	lastResume string
	mu         sync.Mutex
}

func (f *fakeAgentAdapter) ID() string { return f.id }
func (f *fakeAgentAdapter) Probe(_ context.Context) protocol.AgentAvailability {
	return protocol.AgentAvailability{ID: f.id, Status: "ready", Version: "mock-1.0"}
}

func (f *fakeAgentAdapter) StartTurn(_ context.Context, req TurnRequest) (TurnHandle, error) {
	f.mu.Lock()
	f.lastResume = req.ResumeAgentSessionID
	beh := f.behavior
	f.mu.Unlock()

	if req.OnEvent != nil {
		req.OnEvent(AgentEvent{Kind: EventSessionID, AgentSessionID: "ext_sess_abc"})
		req.OnEvent(AgentEvent{Kind: EventStepUpdate, Text: "开始规划"})
	}

	var cmd *exec.Cmd
	switch beh {
	case "hang":
		cmd = exec.Command("sleep", "30")
	case "crash":
		cmd = exec.Command("sh", "-c", "sleep 0.05; exit 42")
	default:
		cmd = exec.Command("sh", "-c", "sleep 0.02; exit 0")
	}
	lifecycle.PrepareAgentCommand(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp, err := lifecycle.AttachStartedAgent(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		return nil, err
	}
	h := &cliTurnHandle{cmd: cmd, mp: mp, done: make(chan error, 1)}
	go func() {
		defer mp.Close()
		err := cmd.Wait()
		if err == nil && req.OnEvent != nil {
			req.OnEvent(AgentEvent{Kind: EventDone, Text: "ok"})
		}
		h.done <- err
	}()
	return h, nil
}

type recordingTransport struct {
	mu     sync.Mutex
	events []protocol.TaskEventPayload
}

func (r *recordingTransport) Send(env protocol.Envelope) error {
	if env.Type == protocol.TypeTaskEvent {
		var ev protocol.TaskEventPayload
		if err := env.DecodePayload(&ev); err == nil {
			r.mu.Lock()
			r.events = append(r.events, ev)
			r.mu.Unlock()
		}
	}
	return nil
}
func (r *recordingTransport) Close() error { return nil }

func (r *recordingTransport) hasKind(kind string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range r.events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

func TestOrchestrator_DeterministicStopUnder300msAndCrashManualResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sh/sleep process group test")
	}
	tmp := t.TempDir()
	reg := gateway.NewClientRegistry()
	tr := &recordingTransport{}
	reg.Register(protocol.HelloPayload{
		ClientInstanceID: "chrome_1",
		BrowserType:      "chrome",
		Windows:          []protocol.WindowSummary{{WindowID: 1, ActiveTabID: 101, Focused: true}},
	}, tr)

	drv := driver.NewWebExtensionDriver(reg)
	gate := safety.NewGate(reg, 2*time.Second, 20*time.Millisecond)
	leases := mcpserver.NewLeaseManager(mcpserver.LeaseManagerOptions{
		Registry: reg, Driver: drv, Gate: gate,
	})
	journal := lifecycle.NewJournalStore(filepath.Join(tmp, "active-task-journal.json"), nil)

	fakeAd := &fakeAgentAdapter{id: "claude-code", behavior: "hang"}
	orch := NewOrchestrator(OrchestratorOptions{
		WorkspacesRoot: filepath.Join(tmp, "workspaces"),
		MCPURLProvider: func() string { return "http://127.0.0.1:19210/mcp" },
		Registry:       reg,
		Leases:         leases,
		Driver:         drv,
		Gate:           gate,
		Journal:        journal,
		Adapters:       []Adapter{fakeAd},
	})

	// 1. Start hanging task and verify Stop completes in <= 300ms!
	orch.StartTask(context.Background(), "chrome_1", protocol.TaskStartPayload{
		TaskID:        "task_stop_1",
		SessionID:     "sess_1",
		AgentID:       "claude-code",
		WindowID:      1,
		AllowedTabIDs: []int{101},
		Prompt:        "test hang",
	})

	stopStart := time.Now()
	if !orch.CancelTask("task_stop_1", "stopped_by_user") {
		t.Fatalf("expected CancelTask to return true")
	}
	elapsed := time.Since(stopStart)
	if elapsed > 300*time.Millisecond {
		t.Fatalf("Stop exceeded 300ms target: %v", elapsed)
	}
	if leases.Active() != nil {
		t.Fatalf("expected lease cleared after Stop")
	}
	if !tr.hasKind("cancelled") {
		t.Fatalf("expected cancelled task.event broadcast")
	}

	// 2. Simulate unexpected Agent crash -> MUST emit `interrupted` (recoverable=true) and allow manual `task.resume`!
	fakeAd.mu.Lock()
	fakeAd.behavior = "crash"
	fakeAd.mu.Unlock()

	orch.StartTask(context.Background(), "chrome_1", protocol.TaskStartPayload{
		TaskID:        "task_crash_1",
		SessionID:     "sess_2",
		AgentID:       "claude-code",
		WindowID:      1,
		AllowedTabIDs: []int{101},
		Prompt:        "test crash",
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !tr.hasKind("interrupted") {
		time.Sleep(15 * time.Millisecond)
	}
	if !tr.hasKind("interrupted") {
		t.Fatalf("expected interrupted task.event after unexpected Agent crash")
	}
	if orch.InterruptedSummary() == nil || !orch.InterruptedSummary().Recoverable {
		t.Fatalf("expected recoverable InterruptedSummary, got %+v", orch.InterruptedSummary())
	}

	// 3. User clicks "继续任务" -> resumes with preserved external agentSessionId!
	fakeAd.mu.Lock()
	fakeAd.behavior = "complete"
	fakeAd.mu.Unlock()

	orch.ResumeInterruptedTask(context.Background(), "chrome_1", protocol.TaskResumePayload{
		TaskID:    "task_crash_1",
		SessionID: "sess_2",
	})

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !tr.hasKind("done") {
		time.Sleep(15 * time.Millisecond)
	}
	if !tr.hasKind("done") {
		t.Fatalf("expected done task.event after manual resume")
	}
	fakeAd.mu.Lock()
	gotResume := fakeAd.lastResume
	fakeAd.mu.Unlock()
	if gotResume != "ext_sess_abc" {
		t.Fatalf("expected resume to pass preserved agentSessionId ext_sess_abc, got %q", gotResume)
	}
}
