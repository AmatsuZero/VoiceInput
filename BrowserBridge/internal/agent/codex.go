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

	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// CodexAdapter drives the locally installed Codex CLI in strict browser-only Fail-Closed sandbox mode (§8.2).
// Uses `codex exec --json` / `codex exec resume` with all local shell/computer/browser tools hard-disabled.
type CodexAdapter struct {
	binPath string
}

// NewCodexAdapter creates a CodexAdapter using binPath (defaults to "codex").
func NewCodexAdapter(binPath string) *CodexAdapter {
	if binPath == "" {
		binPath = "codex"
	}
	return &CodexAdapter{binPath: binPath}
}

func (a *CodexAdapter) ID() string { return "codex" }

func (a *CodexAdapter) Probe(ctx context.Context) protocol.AgentAvailability {
	return ProbeCodexBinary(ctx, a.binPath)
}

// BuildExecArgs constructs the exact Fail-Closed sandbox argument list for Codex CLI (§8.2).
func (a *CodexAdapter) BuildExecArgs(req TurnRequest) []string {
	sysPrompt := req.SystemPrompt
	if sysPrompt == "" {
		sysPrompt = DefaultBrowserSystemPrompt
	}

	args := []string{
		"exec",
		"--json",
		"--disable", "shell_tool",
		"--disable", "unified_exec",
		"--disable", "browser_use",
		"--disable", "computer_use",
		"--disable", "apps",
		"--sandbox", "read-only",
		"--ignore-user-config",
		"--ignore-rules",
		"--no-read-memories",
		"--no-subagents",
		"--skip-git-repo-check",
		"-c", fmt.Sprintf("mcp_servers.voiceinput_browser.url=%q", req.MCPURL),
		"-c", fmt.Sprintf("mcp_servers.voiceinput_browser.http_headers.Authorization=%q", "Bearer "+req.TaskMCPToken),
		"-c", fmt.Sprintf("mcp_servers.voiceinput_browser.http_headers.X-VoiceInput-Task-Id=%q", req.TaskID),
	}

	fullPrompt := sysPrompt + "\n\n" + buildUserTurnPrompt(req)
	if req.ResumeAgentSessionID != "" {
		args = append(args, "resume", req.ResumeAgentSessionID, fullPrompt)
	} else {
		args = append(args, fullPrompt)
	}
	return args
}

func (a *CodexAdapter) StartTurn(ctx context.Context, req TurnRequest) (TurnHandle, error) {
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

	cmd := exec.Command(path, a.BuildExecArgs(req)...)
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
				for _, ev := range ParseCodexEventLine(sc.Bytes()) {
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

// ParseCodexEventLine parses one JSONL line emitted by `codex exec --json`.
func ParseCodexEventLine(line []byte) []AgentEvent {
	var raw map[string]any
	if err := json.Unmarshal(line, &raw); err != nil {
		return nil
	}
	var events []AgentEvent
	evType, _ := raw["type"].(string)
	switch evType {
	case "thread.started":
		if tid, ok := raw["thread_id"].(string); ok && tid != "" {
			events = append(events, AgentEvent{Kind: EventSessionID, AgentSessionID: tid})
		}
	case "item.completed", "item.updated":
		if item, ok := raw["item"].(map[string]any); ok {
			itemType, _ := item["type"].(string)
			switch itemType {
			case "agent_message":
				if txt, ok := item["text"].(string); ok && strings.TrimSpace(txt) != "" {
					events = append(events, AgentEvent{Kind: EventAssistantMessage, Text: txt})
				}
			case "mcp_tool_call":
				tool, _ := item["tool"].(string)
				if tool != "" {
					events = append(events, AgentEvent{Kind: EventStepUpdate, Text: "调用工具 " + shortToolName(tool)})
				}
			}
		}
	case "turn.completed":
		events = append(events, AgentEvent{Kind: EventDone})
	case "error", "turn.failed":
		msg, _ := raw["message"].(string)
		events = append(events, AgentEvent{Kind: EventError, Text: msg, ErrorCode: protocol.ErrAgentCrashed})
	}
	return events
}
