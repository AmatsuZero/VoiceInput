package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

// WorkspaceInfo holds paths for a single isolated session workspace.
type WorkspaceInfo struct {
	Dir           string
	MCPConfigPath string
}

// PrepareWorkspace creates an isolated 0700 empty workspace directory (zero .git, zero user files)
// and writes a 0600 ephemeral mcp-config.json bound strictly to taskID and taskMCPToken (§8.3).
func PrepareWorkspace(workspacesRoot, sessionID, taskID, mcpURL, taskMCPToken string) (WorkspaceInfo, error) {
	if err := config.EnsurePrivateDir(workspacesRoot); err != nil {
		return WorkspaceInfo{}, err
	}
	safeSession := filepath.Base(sessionID)
	if safeSession == "" || safeSession == "." || safeSession == ".." {
		safeSession = "sess_default"
	}
	dir := filepath.Join(workspacesRoot, safeSession)
	if err := config.EnsurePrivateDir(dir); err != nil {
		return WorkspaceInfo{}, err
	}

	mcpCfg := map[string]any{
		"mcpServers": map[string]any{
			"voiceinput_browser": map[string]any{
				"type": "http",
				"url":  mcpURL,
				"headers": map[string]string{
					"Authorization":        "Bearer " + taskMCPToken,
					"X-VoiceInput-Task-Id": taskID,
				},
			},
		},
	}
	b, err := json.MarshalIndent(mcpCfg, "", "  ")
	if err != nil {
		return WorkspaceInfo{}, err
	}
	cfgPath := filepath.Join(dir, fmt.Sprintf("mcp-config-%s.json", filepath.Base(taskID)))
	if err := config.AtomicWriteFile(cfgPath, append(b, '\n')); err != nil {
		return WorkspaceInfo{}, err
	}
	return WorkspaceInfo{
		Dir:           dir,
		MCPConfigPath: cfgPath,
	}, nil
}

// RemoveMCPConfig deletes the ephemeral per-task MCP config file containing the short-lived bearer token.
func RemoveMCPConfig(cfgPath string) {
	if cfgPath != "" {
		_ = os.Remove(cfgPath)
	}
}

// PruneOldWorkspaces removes isolated workspaces untouched for more than maxAge (default 24h).
func PruneOldWorkspaces(workspacesRoot string, maxAge time.Duration) {
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	entries, err := os.ReadDir(workspacesRoot)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(workspacesRoot, e.Name()))
		}
	}
}
