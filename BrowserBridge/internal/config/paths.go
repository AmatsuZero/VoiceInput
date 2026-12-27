package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Version is injected at build time via -ldflags.
var Version = "0.1.0-dev"

const (
	ProtocolVersion = "1.0"
	DefaultPortMin  = 19210
	DefaultPortMax  = 19212
	AppName         = "VoiceInput"
	DefaultTeamID   = "PPV4JP2JKT"
	AppGroupSuffix  = "com.daubert.voiceinput.shared"
)

// Paths holds all filesystem & IPC locations used by voiceinput-bridge.
type Paths struct {
	BridgeDir        string
	WorkspacesDir    string
	LogDir           string
	ControlSocket    string
	VoiceSocket      string
	VoiceTokenFile   string
	AppGroupDir      string
	LockFile         string
	RuntimeFile      string
	LifecycleFile    string
	TaskJournalFile  string
	PairedClients    string
	ExternalToken    string
}

// DefaultPaths returns OS-native default locations for macOS (darwin) and Windows.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve user home dir: %w", err)
	}
	return defaultPathsForOS(runtime.GOOS, home, os.Getenv("LOCALAPPDATA")), nil
}

func defaultPathsForOS(goos, home, localAppData string) Paths {
	if goos == "windows" {
		base := localAppData
		if strings.TrimSpace(base) == "" {
			base = filepath.Join(home, "AppData", "Local")
		}
		appBase := filepath.Join(base, AppName)
		bridgeDir := filepath.Join(appBase, "bridge")
		return Paths{
			BridgeDir:       bridgeDir,
			WorkspacesDir:   filepath.Join(bridgeDir, "workspaces"),
			LogDir:          filepath.Join(appBase, "Logs"),
			ControlSocket:   `\\.\pipe\voiceinput-bridge-v1`,
			VoiceSocket:     `\\.\pipe\voiceinput-voice-v1`,
			VoiceTokenFile:  filepath.Join(appBase, "ipc", "voice.token"),
			AppGroupDir:     "",
			LockFile:        filepath.Join(bridgeDir, "bridge.lock"),
			RuntimeFile:     filepath.Join(bridgeDir, "runtime.json"),
			LifecycleFile:   filepath.Join(bridgeDir, "lifecycle.json"),
			TaskJournalFile: filepath.Join(bridgeDir, "active-task-journal.json"),
			PairedClients:   filepath.Join(bridgeDir, "paired-clients.json"),
			ExternalToken:   filepath.Join(bridgeDir, "external-mcp.token"),
		}
	}

	// macOS (default) & other Unix
	appBase := filepath.Join(home, "Library", "Application Support", AppName)
	bridgeDir := filepath.Join(appBase, "bridge")
	ipcDir := filepath.Join(appBase, "ipc")
	logDir := filepath.Join(home, "Library", "Logs", AppName)
	appGroupDir := filepath.Join(home, "Library", "Group Containers", DefaultTeamID+"."+AppGroupSuffix, "bridge")

	return Paths{
		BridgeDir:       bridgeDir,
		WorkspacesDir:   filepath.Join(bridgeDir, "workspaces"),
		LogDir:          logDir,
		ControlSocket:   filepath.Join(bridgeDir, "daemon.sock"),
		VoiceSocket:     filepath.Join(ipcDir, "voice.sock"),
		VoiceTokenFile:  filepath.Join(ipcDir, "voice.token"),
		AppGroupDir:     appGroupDir,
		LockFile:        filepath.Join(bridgeDir, "bridge.lock"),
		RuntimeFile:     filepath.Join(bridgeDir, "runtime.json"),
		LifecycleFile:   filepath.Join(bridgeDir, "lifecycle.json"),
		TaskJournalFile: filepath.Join(bridgeDir, "active-task-journal.json"),
		PairedClients:   filepath.Join(bridgeDir, "paired-clients.json"),
		ExternalToken:   filepath.Join(bridgeDir, "external-mcp.token"),
	}
}

// RecomputeDerived updates all files inside BridgeDir when BridgeDir is overridden.
func (p *Paths) RecomputeDerived() {
	p.WorkspacesDir = filepath.Join(p.BridgeDir, "workspaces")
	p.LockFile = filepath.Join(p.BridgeDir, "bridge.lock")
	p.RuntimeFile = filepath.Join(p.BridgeDir, "runtime.json")
	p.LifecycleFile = filepath.Join(p.BridgeDir, "lifecycle.json")
	p.TaskJournalFile = filepath.Join(p.BridgeDir, "active-task-journal.json")
	p.PairedClients = filepath.Join(p.BridgeDir, "paired-clients.json")
	p.ExternalToken = filepath.Join(p.BridgeDir, "external-mcp.token")
}

// ExpandPath expands leading "~/" to the user home directory.
func ExpandPath(raw string) string {
	if raw == "" || raw == "~" {
		if raw == "~" {
			if home, err := os.UserHomeDir(); err == nil {
				return home
			}
		}
		return raw
	}
	if strings.HasPrefix(raw, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, raw[2:])
		}
	}
	return raw
}

// EnsurePrivateDir creates a directory (and parents) with owner-only 0700 permissions.
func EnsurePrivateDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(dir, 0o700)
	}
	return nil
}

// AtomicWriteFile writes data to a temporary file in the same directory with 0600 permissions,
// fsyncs it, and atomically renames it into place.
func AtomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := EnsurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if runtime.GOOS != "windows" {
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("chmod temp file: %w", err)
		}
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmpName, path, err)
	}
	cleanup = false
	return nil
}
