package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// ClaudeCodeAdapter drives the locally installed Claude Code CLI in strict browser-only sandbox mode (§8.2).
type ClaudeCodeAdapter struct {
	binPath string
}

// NewClaudeCodeAdapter creates a ClaudeCodeAdapter using binPath (defaults to "claude").
func NewClaudeCodeAdapter(binPath string) *ClaudeCodeAdapter {
	if binPath == "" {
		binPath = "claude"
	}
	return &ClaudeCodeAdapter{binPath: binPath}
}

func (a *ClaudeCodeAdapter) ID() string { return "claude-code" }

func (a *ClaudeCodeAdapter) Probe(ctx context.Context) protocol.AgentAvailability {
	return ProbeClaudeBinary(ctx, a.binPath)
}

// BuildArgs constructs the exact Fail-Closed sandbox argument list for Claude Code (never --bare).
func (a *ClaudeCodeAdapter) BuildArgs(req TurnRequest) []string {
	sysPrompt := req.SystemPrompt
	if sysPrompt == "" {
		sysPrompt = DefaultBrowserSystemPrompt
	}
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--strict-mcp-config",
		"--mcp-config", req.MCPConfigPath,
		"--tools", "",
		"--safe-mode",
		"--no-chrome",
		"--permission-mode", "dontAsk",
		"--permission-prompts", "none",
		"--allowedTools", "mcp__voiceinput_browser__*",
		"--append-system-prompt", sysPrompt,
	}
	if req.ResumeAgentSessionID != "" {
		args = append(args, "--resume", req.ResumeAgentSessionID)
	}
	userPrompt := buildUserTurnPrompt(req)
	args = append(args, userPrompt)
	return args
}

func (a *ClaudeCodeAdapter) StartTurn(ctx context.Context, req TurnRequest) (TurnHandle, error) {
	av := a.Probe(ctx)
	if av.Status == "not_installed" {
		return nil, protocol.NewCodedError(protocol.ErrAgentNotInstalled, av.Reason)
	}
	if av.Status != "ready" {
		return nil, protocol.NewCodedError(protocol.ErrAgentSandboxUnsupported, av.Reason)
	}

	path, err := exec.LookPath(a.binPath)
	if err != nil {
		return nil, protocol.NewCodedError(protocol.ErrAgentNotInstalled, err.Error())
	}

	cmd := exec.Command(path, a.BuildArgs(req)...)
	cmd.Dir = req.WorkDir
	lifecycle.PrepareAgentCommand(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp, err := lifecycle.AttachStartedAgent(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		return nil, err
	}

	h := &cliTurnHandle{
		cmd:  cmd,
		mp:   mp,
		done: make(chan error, 1),
	}

	go func() {
		defer mp.Close()
		var wg sync.WaitGroup
		wg.Add(2)

		var stderrTail string
		go func() {
			defer wg.Done()
			b, _ := io.ReadAll(io.LimitReader(stderr, 4096))
			stderrTail = strings.TrimSpace(string(b))
		}()

		go func() {
			defer wg.Done()
			sc := bufio.NewScanner(stdout)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				for _, ev := range ParseClaudeStreamLine(sc.Bytes()) {
					if req.OnEvent != nil {
						req.OnEvent(ev)
					}
				}
			}
		}()

		wg.Wait()
		waitErr := cmd.Wait()
		if waitErr != nil && stderrTail != "" {
			waitErr = fmt.Errorf("%w: %s", waitErr, stderrTail)
		}
		h.done <- waitErr
	}()

	return h, nil
}

// ParseClaudeStreamLine parses one NDJSON line emitted by `claude -p --output-format stream-json`.
func ParseClaudeStreamLine(line []byte) []AgentEvent {
	var raw map[string]any
	if err := json.Unmarshal(line, &raw); err != nil {
		return nil
	}
	var events []AgentEvent
	if sid, ok := raw["session_id"].(string); ok && sid != "" {
		events = append(events, AgentEvent{Kind: EventSessionID, AgentSessionID: sid})
	}

	msgType, _ := raw["type"].(string)
	switch msgType {
	case "assistant":
		if msg, ok := raw["message"].(map[string]any); ok {
			if content, ok := msg["content"].([]any); ok {
				for _, item := range content {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					switch m["type"] {
					case "text":
						if txt, ok := m["text"].(string); ok && strings.TrimSpace(txt) != "" {
							events = append(events, AgentEvent{Kind: EventAssistantMessage, Text: txt})
						}
					case "tool_use":
						if name, ok := m["name"].(string); ok && name != "" {
							events = append(events, AgentEvent{Kind: EventStepUpdate, Text: "调用工具 " + shortToolName(name)})
						}
					}
				}
			}
		}
	case "stream_event":
		if ev, ok := raw["event"].(map[string]any); ok {
			if delta, ok := ev["delta"].(map[string]any); ok {
				if delta["type"] == "text_delta" {
					if txt, ok := delta["text"].(string); ok && txt != "" {
						events = append(events, AgentEvent{Kind: EventAssistantMessage, Text: txt})
					}
				}
			}
		}
	case "result":
		if isErr, _ := raw["is_error"].(bool); isErr {
			txt, _ := raw["result"].(string)
			events = append(events, AgentEvent{Kind: EventError, Text: txt, ErrorCode: protocol.ErrAgentCrashed})
		} else {
			txt, _ := raw["result"].(string)
			events = append(events, AgentEvent{Kind: EventDone, Text: txt})
		}
	}
	return events
}

type cliTurnHandle struct {
	cmd  *exec.Cmd
	mp   lifecycle.ManagedProcess
	done chan error

	mu      sync.Mutex
	waited  bool
	waitErr error
}

func (h *cliTurnHandle) PID() int             { return h.mp.PID() }
func (h *cliTurnHandle) PGID() int            { return h.mp.PGID() }
func (h *cliTurnHandle) StartTimeUnix() int64 { return h.mp.StartTimeUnix() }

func (h *cliTurnHandle) Wait() error {
	h.mu.Lock()
	if h.waited {
		err := h.waitErr
		h.mu.Unlock()
		return err
	}
	h.mu.Unlock()

	err := <-h.done
	h.mu.Lock()
	h.waited = true
	h.waitErr = err
	h.mu.Unlock()
	return err
}

func (h *cliTurnHandle) Abort() error {
	// Fast deterministic process-group termination: 100ms SIGINT grace -> immediate SIGKILL (<=150ms total).
	return h.mp.TerminateGracefully(100 * time.Millisecond)
}

func buildUserTurnPrompt(req TurnRequest) string {
	var b strings.Builder
	if req.CurrentURL != "" || req.CurrentTitle != "" {
		fmt.Fprintf(&b, "[当前标签页上下文] title=%q url=%s\n\n", req.CurrentTitle, req.CurrentURL)
	}
	b.WriteString(req.Prompt)
	return b.String()
}

func shortToolName(name string) string {
	if idx := strings.LastIndex(name, "__"); idx >= 0 && idx+2 < len(name) {
		return name[idx+2:]
	}
	return name
}
