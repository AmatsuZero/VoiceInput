package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultPathsForOS(t *testing.T) {
	mac := defaultPathsForOS("darwin", "/Users/alice", "")
	if !strings.HasSuffix(filepath.ToSlash(mac.ControlSocket), "/Library/Application Support/VoiceInput/bridge/daemon.sock") {
		t.Fatalf("unexpected mac control socket: %s", mac.ControlSocket)
	}
	if !strings.HasSuffix(filepath.ToSlash(mac.VoiceSocket), "/Library/Application Support/VoiceInput/ipc/voice.sock") {
		t.Fatalf("unexpected mac voice socket: %s", mac.VoiceSocket)
	}
	if !strings.Contains(mac.AppGroupDir, DefaultTeamID+"."+AppGroupSuffix) {
		t.Fatalf("unexpected mac app group dir: %s", mac.AppGroupDir)
	}

	win := defaultPathsForOS("windows", `C:\Users\alice`, `C:\Users\alice\AppData\Local`)
	if win.ControlSocket != `\\.\pipe\voiceinput-bridge-v1` {
		t.Fatalf("unexpected windows control pipe: %s", win.ControlSocket)
	}
	if win.VoiceSocket != `\\.\pipe\voiceinput-voice-v1` {
		t.Fatalf("unexpected windows voice pipe: %s", win.VoiceSocket)
	}
}

func TestParseDaemonFlags(t *testing.T) {
	tmp := t.TempDir()
	var buf bytes.Buffer
	cfg, err := ParseDaemonFlags("daemon", []string{
		"--bridge-dir", tmp,
		"--ws-port", "19211",
		"--manual-restart",
		"--mock-voice",
		"--allow-external-mcp",
	}, &buf)
	if err != nil {
		t.Fatalf("ParseDaemonFlags failed: %v", err)
	}
	if cfg.Paths.BridgeDir != tmp {
		t.Fatalf("expected bridge dir %s, got %s", tmp, cfg.Paths.BridgeDir)
	}
	if cfg.Paths.LifecycleFile != filepath.Join(tmp, "lifecycle.json") {
		t.Fatalf("expected derived lifecycle file, got %s", cfg.Paths.LifecycleFile)
	}
	if cfg.WSPort != 19211 || !cfg.ManualRestart || !cfg.MockVoice || !cfg.AllowExternalMCP {
		t.Fatalf("unexpected parsed flags: %+v", cfg)
	}
}

func TestAtomicWriteFilePermissions(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "sub", "secret.json")
	if err := AtomicWriteFile(target, []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("AtomicWriteFile failed: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != `{"ok":true}` {
		t.Fatalf("unexpected file contents: %q err=%v", string(data), err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(target)
		if err != nil {
			t.Fatalf("stat failed: %v", err)
		}
		if perm := st.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 file perm, got %o", perm)
		}
	}
}
