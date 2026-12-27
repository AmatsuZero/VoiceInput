package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	subcmd := os.Args[1]
	args := os.Args[2:]

	switch subcmd {
	case "daemon":
		os.Exit(runDaemon(args))
	case "native-host":
		os.Exit(runNativeHostShim(args))
	case "mcp-stdio":
		os.Exit(runMCPStdioShim(args))
	case "version", "--version", "-v":
		fmt.Printf("voiceinput-bridge %s (protocol %s, %s/%s)\n",
			config.Version, config.ProtocolVersion, runtime.GOOS, runtime.GOARCH)
		os.Exit(0)
	case "help", "--help", "-h":
		printUsage()
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", subcmd)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: voiceinput-bridge <daemon|native-host|mcp-stdio|version> [flags]")
}

type daemonApp struct {
	cfg            config.DaemonConfig
	logger         *logging.RedactedLogger
	lifecycleStore *lifecycle.Store
	journalStore   *lifecycle.JournalStore
	wsPort         int
	exePath        string

	mu              sync.Mutex
	shutdownOnce    sync.Once
	shutdownReason  string
	shutdownCh      chan struct{}
	interruptedTask *protocol.InterruptedTaskSummary
}

func runDaemon(args []string) int {
	cfg, err := config.ParseDaemonFlags("daemon", args, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse flags: %v\n", err)
		return 2
	}

	if err := config.EnsurePrivateDir(cfg.Paths.BridgeDir); err != nil {
		fmt.Fprintf(os.Stderr, "init bridge dir: %v\n", err)
		return 1
	}

	logger := logging.NewRedactedLogger(logging.Options{Dir: cfg.Paths.LogDir})
	defer logger.Close()

	// Step 1: Acquire machine-wide singleton lock before mutating lifecycle state.
	lock, err := lifecycle.AcquireSingletonLock(cfg.Paths.LockFile, cfg.Paths.RuntimeFile)
	if err != nil {
		if already, ok := lifecycle.IsAlreadyRunning(err); ok {
			emitReadyLine(map[string]any{
				"event":           "already_running",
				"pid":             already.Existing.PID,
				"wsPort":          already.Existing.WSPort,
				"controlSock":     already.Existing.ControlSock,
				"protocolVersion": config.ProtocolVersion,
			})
			logger.Info("daemon_already_running", map[string]any{
				"component": "daemon",
				"pid":       already.Existing.PID,
				"port":      already.Existing.WSPort,
			})
			return 0
		}
		fmt.Fprintf(os.Stderr, "acquire singleton lock: %v\n", err)
		return 1
	}
	defer lock.Release()

	// Step 2: Evaluate persistent lifecycle state (user_stopped guard & 60s 3-crash circuit breaker).
	lcStore := lifecycle.NewStore(cfg.Paths.LifecycleFile, nil)
	decision, err := lcStore.RecordStartup(cfg.ManualRestart)
	if err != nil {
		fmt.Fprintf(os.Stderr, "record lifecycle startup: %v\n", err)
		return 1
	}
	if !decision.AllowStart {
		logger.Warn("daemon_startup_blocked", map[string]any{
			"component":  "daemon",
			"errorCode":  string(decision.Code),
			"crashCount": len(decision.State.CrashWindowTimestamps),
			"state":      decision.State.CircuitBreaker.State,
		})
		emitReadyLine(map[string]any{
			"event":           "blocked",
			"code":            string(decision.Code),
			"message":         decision.Message,
			"protocolVersion": config.ProtocolVersion,
		})
		// Exit code 0 intentionally stops launchd KeepAlive.Crashed from spinning in a crash loop (§4.3).
		return 0
	}

	// Step 3: Recover any interrupted task checkpoint & clean verified orphan Agent process groups.
	journalStore := lifecycle.NewJournalStore(cfg.Paths.TaskJournalFile, nil)
	var interrupted *protocol.InterruptedTaskSummary
	if recovered, killedOrphan, jerr := journalStore.RecoverOrphan(); jerr == nil && recovered != nil {
		interrupted = &protocol.InterruptedTaskSummary{
			TaskID:              recovered.TaskID,
			SessionID:           recovered.SessionID,
			Reason:              "bridge_restarted",
			Recoverable:         recovered.AgentSessionID != "",
			UncertainSideEffect: recovered.PendingSideEffectCmd != "",
		}
		logger.Warn("recovered_interrupted_task", map[string]any{
			"component": "daemon",
			"taskId":    recovered.TaskID,
			"sessionId": recovered.SessionID,
			"reason":    fmt.Sprintf("orphan_killed=%v", killedOrphan),
		})
	}

	wsPort := cfg.WSPort
	if wsPort == 0 {
		wsPort = config.DefaultPortMin
	}
	exePath, _ := os.Executable()

	app := &daemonApp{
		cfg:             cfg,
		logger:          logger,
		lifecycleStore:  lcStore,
		journalStore:    journalStore,
		wsPort:          wsPort,
		exePath:         exePath,
		shutdownReason:  lifecycle.ExitCleanShutdown,
		shutdownCh:      make(chan struct{}),
		interruptedTask: interrupted,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ctrlSrv := control.NewServer(cfg.Paths.ControlSocket, app, logger)
	if err := ctrlSrv.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "start control server: %v\n", err)
		return 1
	}
	defer ctrlSrv.Close()

	rtInfo := lifecycle.RuntimeInfo{
		PID:             os.Getpid(),
		WSPort:          wsPort,
		ControlSock:     cfg.Paths.ControlSocket,
		ProtocolVersion: config.ProtocolVersion,
		Version:         config.Version,
		StartedAt:       time.Now().Unix(),
	}
	if err := lock.WriteRuntime(rtInfo); err != nil {
		logger.Warn("write_runtime_failed", map[string]any{"component": "daemon", "reason": err.Error()})
	}

	logger.Info("daemon_ready", map[string]any{
		"component": "daemon",
		"pid":       rtInfo.PID,
		"port":      rtInfo.WSPort,
		"version":   config.Version,
	})
	emitReadyLine(map[string]any{
		"event":           "ready",
		"pid":             rtInfo.PID,
		"wsPort":          rtInfo.WSPort,
		"controlSock":     rtInfo.ControlSock,
		"protocolVersion": config.ProtocolVersion,
	})

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		logger.Info("daemon_signal_received", map[string]any{
			"component": "daemon",
			"reason":    sig.String(),
		})
	case <-app.shutdownCh:
		// Give RPC response a brief window to flush before closing listener.
		time.Sleep(30 * time.Millisecond)
	}

	cancel()
	app.mu.Lock()
	reason := app.shutdownReason
	app.mu.Unlock()

	if _, err := lcStore.RecordShutdown(reason); err != nil {
		logger.Warn("record_shutdown_failed", map[string]any{"component": "daemon", "reason": err.Error()})
	}
	logger.Info("daemon_stopped", map[string]any{
		"component": "daemon",
		"reason":    reason,
	})
	return 0
}

func (a *daemonApp) Health(_ context.Context) (control.HealthResult, error) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	st, _ := a.lifecycleStore.Load()
	return control.HealthResult{
		OK:              true,
		PID:             os.Getpid(),
		Version:         config.Version,
		ProtocolVersion: config.ProtocolVersion,
		WSPort:          a.wsPort,
		RSSBytes:        ms.Sys,
		VoiceAvailable:  a.cfg.MockVoice,
		ConnectedCount:  0,
		ActiveTask:      nil,
		AvailableAgents: []protocol.AgentAvailability{},
		CircuitBreaker:  st.CircuitBreaker,
		LogPath:         a.logger.CurrentLogPath(),
	}, nil
}

func (a *daemonApp) GetPairingCode(_ context.Context) (control.PairingCodeResult, error) {
	return control.PairingCodeResult{Active: false}, nil
}

func (a *daemonApp) GetMCPConfig(_ context.Context) (control.MCPConfigResult, error) {
	cmdPath := a.exePath
	if cmdPath == "" {
		cmdPath = "/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge"
	}
	return control.MCPConfigResult{
		StdioConfig: map[string]any{
			"mcpServers": map[string]any{
				"voiceinput-browser": map[string]any{
					"command": cmdPath,
					"args":    []string{"mcp-stdio"},
				},
			},
		},
		HTTPURL:        fmt.Sprintf("http://127.0.0.1:%d/mcp", a.wsPort),
		RecommendedCmd: fmt.Sprintf("%s mcp-stdio", cmdPath),
	}, nil
}

func (a *daemonApp) ResetPairings(_ context.Context) error {
	return nil
}

func (a *daemonApp) StopActiveTask(_ context.Context) (bool, error) {
	return false, nil
}

func (a *daemonApp) Shutdown(_ context.Context, reason string) error {
	a.mu.Lock()
	if reason != "" {
		a.shutdownReason = reason
	}
	a.mu.Unlock()
	a.shutdownOnce.Do(func() {
		close(a.shutdownCh)
	})
	return nil
}

// runNativeHostShim implements the thin Chrome Native Messaging shim lifecycle gate (§4.2 / §4.3).
// Stage 2 connects full Wire v1 bidirectional forwarding on top of this gate.
func runNativeHostShim(args []string) int {
	cfg, err := config.ParseDaemonFlags("native-host", args, os.Stderr)
	if err != nil {
		return 2
	}
	exePath, _ := os.Executable()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	_, blocked, err := control.EnsureDaemonReady(ctx, cfg.Paths, exePath, nil)
	if err != nil {
		if blocked != nil {
			env, envErr := protocol.NewEnvelope(protocol.TypeServiceStatus, blocked)
			if envErr == nil {
				if raw, encErr := env.Encode(); encErr == nil {
					_ = writeNativeMessagingFrame(os.Stdout, raw)
				}
			}
			return 0
		}
		fmt.Fprintf(os.Stderr, "native-host shim error: %v\n", err)
		return 1
	}

	// Emit ready status frame for Stage 1 verification; Stage 2 replaces with live stream pump.
	env, err := protocol.NewEnvelope(protocol.TypeServiceStatus, protocol.ServiceStatusPayload{
		State:   "ready",
		Message: "voiceinput-bridge daemon ready",
	})
	if err == nil {
		if raw, encErr := env.Encode(); encErr == nil {
			_ = writeNativeMessagingFrame(os.Stdout, raw)
		}
	}
	return 0
}

// runMCPStdioShim implements the thin MCP stdio shim lifecycle gate (§4.2 / §6.1).
// Stage 3 connects full MCP JSON-RPC forwarding to the daemon's MCP Core.
func runMCPStdioShim(args []string) int {
	cfg, err := config.ParseDaemonFlags("mcp-stdio", args, os.Stderr)
	if err != nil {
		return 2
	}
	exePath, _ := os.Executable()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	_, blocked, err := control.EnsureDaemonReady(ctx, cfg.Paths, exePath, nil)
	if err != nil {
		if blocked != nil {
			b, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"error": map[string]any{
					"code":    -32001,
					"message": blocked.Message,
					"data":    blocked,
				},
			})
			_, _ = os.Stdout.Write(append(b, '\n'))
			return 1
		}
		fmt.Fprintf(os.Stderr, "mcp-stdio shim error: %v\n", err)
		return 1
	}
	return 0
}

func writeNativeMessagingFrame(w io.Writer, payload []byte) error {
	if len(payload) > protocol.MaxMessageBytes {
		return errors.New("native messaging frame exceeds 800KB limit")
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func emitReadyLine(obj map[string]any) {
	b, err := json.Marshal(obj)
	if err != nil {
		return
	}
	_, _ = os.Stdout.Write(append(b, '\n'))
}
