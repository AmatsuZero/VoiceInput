package config

import (
	"flag"
	"fmt"
	"io"
)

// DaemonConfig holds parsed runtime options for `voiceinput-bridge daemon` and shims.
type DaemonConfig struct {
	Paths            Paths
	WSPort           int  // 0 means auto-probe DefaultPortMin..DefaultPortMax (19210..19212)
	ManualRestart    bool // resets 60s 3-crash circuit breaker and re-enables running state
	MockVoice        bool // use built-in MockVoiceClient when VoiceInput main app is absent
	AllowExternalMCP bool // allow external MCP clients in dev/verification without waiting for extension accept card
}

// ParseDaemonFlags parses CLI flags for daemon and shim commands.
func ParseDaemonFlags(cmdName string, args []string, errOut io.Writer) (DaemonConfig, error) {
	defaults, err := DefaultPaths()
	if err != nil {
		return DaemonConfig{}, err
	}

	cfg := DaemonConfig{
		Paths: defaults,
	}

	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	if errOut != nil {
		fs.SetOutput(errOut)
	}

	var bridgeDir string
	var controlSock string
	var voiceSock string
	var voiceTokenFile string
	var logDir string
	var appGroupDir string

	fs.StringVar(&bridgeDir, "bridge-dir", "", "Override bridge state directory (contains lock, lifecycle, runtime, workspaces)")
	fs.StringVar(&controlSock, "control-sock", "", "Override local control socket / named pipe path")
	fs.StringVar(&voiceSock, "voice-sock", "", "Override VoiceInput local voice IPC socket / named pipe path")
	fs.StringVar(&voiceTokenFile, "voice-token-file", "", "Override VoiceInput rotating voice.token path")
	fs.StringVar(&logDir, "log-dir", "", "Override redacted JSONL log directory")
	fs.StringVar(&appGroupDir, "app-group-dir", "", "Override macOS App Group directory for Safari .appex runtime discovery")
	fs.IntVar(&cfg.WSPort, "ws-port", 0, "Override loopback WebSocket/MCP port (default probes 19210-19212)")
	fs.BoolVar(&cfg.ManualRestart, "manual-restart", false, "Reset crash circuit breaker and restart daemon")
	fs.BoolVar(&cfg.MockVoice, "mock-voice", false, "Enable built-in MockVoiceClient for standalone testing")
	fs.BoolVar(&cfg.AllowExternalMCP, "allow-external-mcp", false, "Allow external MCP clients to start sessions without extension prompt (dev/verification)")

	if err := fs.Parse(args); err != nil {
		return DaemonConfig{}, err
	}

	if bridgeDir != "" {
		cfg.Paths.BridgeDir = ExpandPath(bridgeDir)
		cfg.Paths.RecomputeDerived()
		if controlSock == "" && cfg.Paths.ControlSocket != `\\.\pipe\voiceinput-bridge-v1` {
			cfg.Paths.ControlSocket = ExpandPath(bridgeDir) + "/daemon.sock"
		}
		if appGroupDir == "" {
			// Isolated --bridge-dir runs must not write into the user's real macOS App Group container
			// unless --app-group-dir is explicitly provided.
			cfg.Paths.AppGroupDir = ""
		}
	}
	if controlSock != "" {
		cfg.Paths.ControlSocket = ExpandPath(controlSock)
	}
	if voiceSock != "" {
		cfg.Paths.VoiceSocket = ExpandPath(voiceSock)
	}
	if voiceTokenFile != "" {
		cfg.Paths.VoiceTokenFile = ExpandPath(voiceTokenFile)
	}
	if logDir != "" {
		cfg.Paths.LogDir = ExpandPath(logDir)
	}
	if appGroupDir != "" {
		cfg.Paths.AppGroupDir = ExpandPath(appGroupDir)
	}

	if cfg.WSPort < 0 || cfg.WSPort > 65535 {
		return DaemonConfig{}, fmt.Errorf("invalid --ws-port %d: must be 0 or 1..65535", cfg.WSPort)
	}

	return cfg, nil
}
