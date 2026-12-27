package agent

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const probeTimeout = 5 * time.Second

// Required Fail-Closed sandbox flags for Claude Code (§8.2; NEVER --bare).
var claudeRequiredFlags = []string{
	"--strict-mcp-config",
	"--mcp-config",
	"--tools",
	"--safe-mode",
	"--no-chrome",
	"--permission-mode",
	"--allowedTools",
}

// Required Fail-Closed sandbox flags for Codex CLI (§8.2).
var codexRequiredExecFlags = []string{
	"--disable",
	"--sandbox",
	"--ignore-user-config",
	"--ignore-rules",
	"--no-read-memories",
	"--no-subagents",
	"--skip-git-repo-check",
}

// ProbeClaudeBinary verifies that the installed Claude Code CLI supports ALL required Fail-Closed flags.
func ProbeClaudeBinary(ctx context.Context, bin string) protocol.AgentAvailability {
	av := protocol.AgentAvailability{ID: "claude-code", Label: "Claude Code"}
	path, err := exec.LookPath(bin)
	if err != nil {
		av.Status = "not_installed"
		av.Reason = "Claude Code CLI not found in PATH"
		return av
	}

	verCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	verOut, err := exec.CommandContext(verCtx, path, "--version").Output()
	if err != nil {
		av.Status = "not_installed"
		av.Reason = "failed to execute claude --version"
		return av
	}
	av.Version = firstLine(string(verOut))

	helpCtx, hcancel := context.WithTimeout(ctx, probeTimeout)
	defer hcancel()
	helpOut, err := exec.CommandContext(helpCtx, path, "--help").CombinedOutput()
	if err != nil && len(helpOut) == 0 {
		av.Status = "sandbox_unsupported"
		av.Reason = "failed to inspect claude --help flags"
		return av
	}
	helpStr := string(helpOut)
	var missing []string
	for _, flag := range claudeRequiredFlags {
		if !strings.Contains(helpStr, flag) {
			missing = append(missing, flag)
		}
	}
	if len(missing) > 0 {
		av.Status = "sandbox_unsupported"
		av.Reason = "Claude Code version lacks Fail-Closed sandbox flags: " + strings.Join(missing, ", ")
		return av
	}
	av.Status = "ready"
	av.Ready = true
	return av
}

// ProbeCodexBinary verifies that the installed Codex CLI supports ALL required Fail-Closed flags.
func ProbeCodexBinary(ctx context.Context, bin string) protocol.AgentAvailability {
	av := protocol.AgentAvailability{ID: "codex", Label: "Codex"}
	path, err := exec.LookPath(bin)
	if err != nil {
		av.Status = "not_installed"
		av.Reason = "Codex CLI not found in PATH"
		return av
	}

	verCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	verOut, err := exec.CommandContext(verCtx, path, "--version").Output()
	if err != nil {
		av.Status = "not_installed"
		av.Reason = "failed to execute codex --version"
		return av
	}
	av.Version = firstLine(string(verOut))

	helpCtx, hcancel := context.WithTimeout(ctx, probeTimeout)
	defer hcancel()
	topHelp, _ := exec.CommandContext(helpCtx, path, "--help").CombinedOutput()
	execHelp, err := exec.CommandContext(helpCtx, path, "exec", "--help").CombinedOutput()
	if err != nil && len(execHelp) == 0 {
		av.Status = "sandbox_unsupported"
		av.Reason = "failed to inspect codex exec --help flags"
		return av
	}
	combined := string(topHelp) + "\n" + string(execHelp)
	var missing []string
	for _, flag := range codexRequiredExecFlags {
		if !strings.Contains(combined, flag) {
			missing = append(missing, flag)
		}
	}
	if len(missing) > 0 {
		av.Status = "sandbox_unsupported"
		av.Reason = "Codex CLI version lacks Fail-Closed sandbox flags: " + strings.Join(missing, ", ")
		return av
	}
	av.Status = "ready"
	av.Ready = true
	return av
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}
