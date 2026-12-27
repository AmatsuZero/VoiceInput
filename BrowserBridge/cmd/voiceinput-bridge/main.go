package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/agent"
	"github.com/daubert/voiceinput/browser-bridge/internal/appdriver"
	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
	"github.com/daubert/voiceinput/browser-bridge/internal/mcpserver"
	"github.com/daubert/voiceinput/browser-bridge/internal/policy"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
	"github.com/daubert/voiceinput/browser-bridge/internal/shim"
	"github.com/daubert/voiceinput/browser-bridge/internal/voice"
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
	pairing        *gateway.PairingManager
	gwServer       *gateway.Server
	browserDriver  *driver.WebExtensionDriver
	appRegistry    *appdriver.Registry
	policyEngine   *policy.Engine
	safetyGate     *safety.Gate
	leases         *mcpserver.LeaseManager
	mcpCore        *mcpserver.Core
	orchestrator   *agent.Orchestrator
	voiceProvider  voice.Provider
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
	var recoveredEntry *lifecycle.TaskJournalEntry
	var interrupted *protocol.InterruptedTaskSummary
	if recovered, killedOrphan, jerr := journalStore.RecoverOrphan(); jerr == nil && recovered != nil {
		recoveredEntry = recovered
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

	exePath, _ := os.Executable()

	pairingMgr, err := gateway.NewPairingManager(
		cfg.Paths.PairedClients,
		cfg.Paths.ExternalToken,
		cfg.Paths.AppGroupDir,
		nil,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init pairing manager: %v\n", err)
		return 1
	}

	registry := gateway.NewClientRegistry()
	webDriver := driver.NewWebExtensionDriver(registry)
	riskEngine, err := safety.NewRiskEngine("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "init risk engine: %v\n", err)
		return 1
	}
	policyEngine, err := policy.NewEngine()
	if err != nil {
		fmt.Fprintf(os.Stderr, "init app policy engine: %v\n", err)
		return 1
	}
	appRegistry := appdriver.NewRegistry(appdriver.DefaultIdleTimeout)
	appRegistry.Register(appdriver.NewBrowserAppDriver(webDriver, registry))
	safetyGate := safety.NewGate(registry, 0, 0)
	leaseMgr := mcpserver.NewLeaseManager(mcpserver.LeaseManagerOptions{
		Registry:              registry,
		Driver:                webDriver,
		Gate:                  safetyGate,
		AllowExternalNoPrompt: cfg.AllowExternalMCP,
	})
	mcpCore := mcpserver.NewCore(mcpserver.CoreOptions{
		Leases:     leaseMgr,
		Driver:     webDriver,
		AppReg:     appRegistry,
		PolicyEng:  policyEngine,
		Gate:       safetyGate,
		RiskEngine: riskEngine,
		Pairing:    pairingMgr,
		Logger:     logger,
	})
	registry.SetLifecycleHooks(
		func(info gateway.ClientInfo, _ protocol.HelloPayload) {
			webDriver.NotifyClientConnected(info.ClientInstanceID)
		},
		func(clientID string) {
			webDriver.NotifyClientDisconnected(clientID)
			safetyGate.InvalidateClientRequests(clientID)
		},
	)

	app := &daemonApp{
		cfg:             cfg,
		logger:          logger,
		lifecycleStore:  lcStore,
		journalStore:    journalStore,
		pairing:         pairingMgr,
		browserDriver:   webDriver,
		appRegistry:     appRegistry,
		policyEngine:    policyEngine,
		safetyGate:      safetyGate,
		leases:          leaseMgr,
		mcpCore:         mcpCore,
		voiceProvider:   buildVoiceProvider(cfg),
		exePath:         exePath,
		shutdownReason:  lifecycle.ExitCleanShutdown,
		shutdownCh:      make(chan struct{}),
		interruptedTask: interrupted,
	}
	mcpCore.SetAuditHandler(app.handleToolAudit)

	orch := agent.NewOrchestrator(agent.OrchestratorOptions{
		WorkspacesRoot: cfg.Paths.WorkspacesDir,
		MCPURLProvider: func() string {
			return fmt.Sprintf("http://127.0.0.1:%d/mcp", app.wsPort)
		},
		Registry:        registry,
		Leases:          leaseMgr,
		Driver:          webDriver,
		Gate:            safetyGate,
		Journal:         journalStore,
		Logger:          logger,
		InitialRecovery: recoveredEntry,
		Adapters: []agent.Adapter{
			agent.NewClaudeCodeAdapter(""),
			agent.NewCodexAdapter(""),
		},
	})
	app.orchestrator = orch

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app.voiceProvider.SetStatusCallback(func(avail bool, reason protocol.ErrorCode) {
		if app.gwServer == nil {
			return
		}
		state := "healthy"
		msg := "VoiceInput 本地语音服务已就绪"
		if !avail {
			state = "degraded"
			msg = "本地语音引擎不可用，已自动回退为文字输入模式"
		}
		availCopy := avail
		env, err := protocol.NewEnvelope(protocol.TypeServiceStatus, protocol.ServiceStatusPayload{
			State:          state,
			VoiceAvailable: &availCopy,
			Code:           reason,
			Message:        msg,
		})
		if err == nil {
			app.gwServer.Registry().Broadcast(env)
		}
	})
	app.voiceProvider.Start(ctx)
	defer app.voiceProvider.Close()

	// Non-blocking background Fail-Closed probe of local Claude Code & Codex CLIs.
	go orch.ProbeAgents(ctx)

	gwSrv := gateway.NewServer(gateway.Options{
		Pairing:     pairingMgr,
		Registry:    registry,
		Logger:      logger,
		AckProvider: app.buildHelloAck,
		OnMessage:   app.handleExtensionEnvelope,
		MCPHandler:  mcpCore.HTTPHandler(),
	})
	boundPort, err := gwSrv.Start(ctx, cfg.WSPort)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start gateway server: %v\n", err)
		return 1
	}
	defer gwSrv.Close()
	app.gwServer = gwSrv
	app.wsPort = boundPort

	ctrlSrv := control.NewServer(cfg.Paths.ControlSocket, app, logger)
	ctrlSrv.SetStreamHandlers(gwSrv.ServeNativeStream, mcpCore.ServeStdioConn)
	if err := ctrlSrv.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "start control server: %v\n", err)
		return 1
	}
	defer ctrlSrv.Close()

	rtInfo := lifecycle.RuntimeInfo{
		PID:             os.Getpid(),
		WSPort:          boundPort,
		ControlSock:     cfg.Paths.ControlSocket,
		ProtocolVersion: config.ProtocolVersion,
		Version:         config.Version,
		StartedAt:       time.Now().Unix(),
	}
	if err := lock.WriteRuntime(rtInfo); err != nil {
		logger.Warn("write_runtime_failed", map[string]any{"component": "daemon", "reason": err.Error()})
	}
	if err := pairingMgr.PublishSafariRuntime(boundPort); err != nil {
		logger.Warn("publish_safari_runtime_failed", map[string]any{"component": "daemon", "reason": err.Error()})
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
	connCount := 0
	var browsers []control.ConnectedBrowserSummary
	if a.gwServer != nil {
		list := a.gwServer.Registry().List()
		connCount = len(list)
		browsers = make([]control.ConnectedBrowserSummary, 0, len(list))
		for _, c := range list {
			browsers = append(browsers, control.ConnectedBrowserSummary{
				ClientInstanceID: c.ClientInstanceID,
				BrowserType:      c.BrowserType,
				Transport:        c.Transport,
				ExtensionVersion: c.ExtensionVersion,
			})
		}
	}
	return control.HealthResult{
		OK:              true,
		PID:             os.Getpid(),
		Version:         config.Version,
		ProtocolVersion: config.ProtocolVersion,
		WSPort:          a.wsPort,
		RSSBytes:        ms.Sys,
		VoiceAvailable:  a.voiceAvailable(),
		ConnectedCount:  connCount,
		Browsers:        browsers,
		ActiveTask:      a.leases.ActiveSummary(),
		AvailableAgents: a.availableAgents(),
		CircuitBreaker:  st.CircuitBreaker,
		LogPath:         a.logger.CurrentLogPath(),
	}, nil
}

func (a *daemonApp) StatusSnapshot() control.StatusSnapshot {
	return control.StatusSnapshot{
		OK:                  true,
		PID:                 os.Getpid(),
		ProtocolVersion:     config.ProtocolVersion,
		AppControlAvailable: a.appRegistry != nil && a.policyEngine != nil,
		ConnectedBrowsers:   a.gwServer.Registry().Count(),
		VoiceAvailable:      a.voiceAvailable(),
		ActiveTask:          a.leases.Active() != nil,
	}
}

func (a *daemonApp) GetPairingCode(_ context.Context) (control.PairingCodeResult, error) {
	if a.pairing == nil {
		return control.PairingCodeResult{Active: false}, nil
	}
	active, code, exp := a.pairing.CurrentCode()
	if !active {
		var err error
		code, exp, err = a.pairing.EnsureActiveCode()
		if err != nil {
			return control.PairingCodeResult{}, err
		}
		active = true
	}
	return control.PairingCodeResult{
		Active:           active,
		Code:             code,
		ExpiresInSeconds: exp,
	}, nil
}

func (a *daemonApp) buildHelloAck() protocol.HelloAckPayload {
	a.mu.Lock()
	interrupted := a.interruptedTask
	a.mu.Unlock()
	if a.orchestrator != nil {
		if cur := a.orchestrator.InterruptedSummary(); cur != nil {
			interrupted = cur
		}
	}
	return protocol.HelloAckPayload{
		ProtocolVersion: config.ProtocolVersion,
		DaemonVersion:   config.Version,
		HelperVersion:   config.Version,
		AvailableAgents: a.availableAgents(),
		VoiceAvailable:  a.voiceAvailable(),
		ActiveTask:      a.leases.ActiveSummary(),
		InterruptedTask: interrupted,
	}
}

func (a *daemonApp) voiceAvailable() bool {
	if a.voiceProvider == nil {
		return false
	}
	return a.voiceProvider.Available()
}

func buildVoiceProvider(cfg config.DaemonConfig) voice.Provider {
	if cfg.MockVoice {
		return voice.NewMockClient()
	}
	return voice.NewIPCClient(cfg.Paths.VoiceSocket, cfg.Paths.VoiceTokenFile)
}

func (a *daemonApp) availableAgents() []protocol.AgentAvailability {
	if a.orchestrator == nil {
		return []protocol.AgentAvailability{}
	}
	return a.orchestrator.AvailableAgents()
}

func (a *daemonApp) handleExtensionEnvelope(ctx context.Context, clientID string, env protocol.Envelope) {
	switch env.Type {
	case protocol.TypeTaskStart:
		var req protocol.TaskStartPayload
		if err := env.DecodePayload(&req); err == nil && a.orchestrator != nil {
			go a.orchestrator.StartTask(ctx, clientID, req)
		}
	case protocol.TypeTaskResume:
		var req protocol.TaskResumePayload
		if err := env.DecodePayload(&req); err == nil && a.orchestrator != nil {
			go a.orchestrator.ResumeInterruptedTask(ctx, clientID, req)
		}
	case protocol.TypeTaskDiscard:
		var req protocol.TaskDiscardPayload
		if err := env.DecodePayload(&req); err == nil && a.orchestrator != nil {
			a.orchestrator.DiscardInterruptedTask(req.TaskID)
		}
	case protocol.TypeCommandResult:
		var res protocol.CommandResultPayload
		if err := env.DecodePayload(&res); err == nil && a.browserDriver != nil {
			res.Normalize()
			a.browserDriver.HandleCommandResult(res)
		}
	case protocol.TypeApprovalRespond:
		var resp protocol.ApprovalRespondPayload
		if err := env.DecodePayload(&resp); err == nil && a.safetyGate != nil {
			a.safetyGate.HandleApprovalRespond(resp)
		}
	case protocol.TypeTakeoverResume:
		var resp protocol.TakeoverResumePayload
		if err := env.DecodePayload(&resp); err == nil && a.safetyGate != nil {
			a.safetyGate.HandleTakeoverResume(resp)
		}
	case protocol.TypeTaskExternalAccept:
		var acc protocol.TaskExternalAcceptPayload
		if err := env.DecodePayload(&acc); err == nil && a.leases != nil {
			a.leases.HandleExternalAccept(acc)
		}
	case protocol.TypeTaskExternalReject:
		var rej protocol.TaskExternalRejectPayload
		if err := env.DecodePayload(&rej); err == nil && a.leases != nil {
			a.leases.HandleExternalReject(rej)
		}
	case protocol.TypeTaskCancel:
		var st protocol.TaskCancelPayload
		if err := env.DecodePayload(&st); err == nil {
			if a.orchestrator != nil {
				a.orchestrator.CancelTask(st.TaskID, st.Reason)
			} else if a.leases != nil {
				a.leases.StopActiveTask(st.TaskID, "stopped_by_user")
			}
		}
	case protocol.TypeTaskScopeUpdate:
		var su protocol.TaskScopeUpdatePayload
		if err := env.DecodePayload(&su); err == nil && a.leases != nil {
			if cur := a.leases.Active(); cur != nil && cur.TaskID == su.TaskID {
				cur.Scope.MergeUserApprovedTabs(su.AllowedTabIDs)
			}
		}
	case protocol.TypeVoiceStart:
		var req protocol.VoiceControlPayload
		if err := env.DecodePayload(&req); err == nil && a.voiceProvider != nil {
			if req.RequestID == "" {
				req.RequestID = protocol.NewID("vreq")
			}
			if err := a.voiceProvider.StartDictation(ctx, req, func(ev protocol.VoiceTranscriptPayload) {
				if a.gwServer == nil {
					return
				}
				ev.WindowID = req.WindowID
				if ev.AudioLevel == 0 && ev.NormalizedLevel > 0 {
					ev.AudioLevel = ev.NormalizedLevel
				}
				if ev.ErrorCode == "" && ev.Code != "" {
					ev.ErrorCode = ev.Code
				}
				if ev.Kind == "polishing" {
					ev.Kind = "partial"
				}
				outEnv, err := protocol.NewEnvelope(protocol.TypeVoiceTranscript, ev)
				if err == nil {
					_ = a.gwServer.Registry().SendTo(clientID, outEnv)
				}
			}); err != nil && a.gwServer != nil {
				outEnv, _ := protocol.NewEnvelope(protocol.TypeVoiceTranscript, protocol.VoiceTranscriptPayload{
					RequestID: req.RequestID,
					WindowID:  req.WindowID,
					Kind:      "error",
					Code:      protocol.ErrVoiceUnavailable,
					ErrorCode: protocol.ErrVoiceUnavailable,
					Message:   err.Error(),
				})
				_ = a.gwServer.Registry().SendTo(clientID, outEnv)
			}
		}
	case protocol.TypeVoiceStop:
		var req protocol.VoiceControlPayload
		if err := env.DecodePayload(&req); err == nil && a.voiceProvider != nil {
			_ = a.voiceProvider.StopDictation(req.RequestID)
		}
	case protocol.TypeVoiceCancel:
		var req protocol.VoiceControlPayload
		if err := env.DecodePayload(&req); err == nil && a.voiceProvider != nil {
			_ = a.voiceProvider.CancelDictation(req.RequestID)
		}
	}
}

func (a *daemonApp) handleToolAudit(ev mcpserver.ToolAuditEvent) {
	a.logger.Info("mcp_tool_call", map[string]any{
		"component":  "mcpserver",
		"taskId":     ev.TaskID,
		"sessionId":  ev.SessionID,
		"tool":       ev.ToolName,
		"durationMs": ev.DurationMs,
		"status":     ev.Status,
		"errorCode":  string(ev.ErrorCode),
	})
	if a.gwServer != nil && ev.ClientID != "" {
		msg, err := protocol.NewEnvelope(protocol.TypeTaskEvent, protocol.TaskEventPayload{
			Kind:         "mcp_call",
			TaskID:       ev.TaskID,
			SessionID:    ev.SessionID,
			WindowID:     ev.WindowID,
			ToolName:     ev.ToolName,
			RedactedArgs: ev.RedactedArgs,
			DurationMs:   ev.DurationMs,
			ErrorCode:    ev.ErrorCode,
			Status:       ev.Status,
		})
		if err == nil {
			_ = a.gwServer.Registry().SendTo(ev.ClientID, msg)
		}
	}
}

func (a *daemonApp) GetMCPConfig(_ context.Context) (control.MCPConfigResult, error) {
	cmdPath := a.exePath
	if cmdPath == "" {
		cmdPath = "/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge"
	}
	extTok := ""
	if a.pairing != nil {
		extTok = a.pairing.ExternalMCPToken()
	}
	return control.MCPConfigResult{
		StdioConfig: map[string]any{
			"mcpServers": map[string]any{
				"voiceinput-control": map[string]any{
					"command": cmdPath,
					"args":    []string{"mcp-stdio"},
				},
			},
		},
		HTTPURL:        fmt.Sprintf("http://127.0.0.1:%d/mcp", a.wsPort),
		ExternalToken:  extTok,
		RecommendedCmd: fmt.Sprintf("%s mcp-stdio", cmdPath),
	}, nil
}

func (a *daemonApp) ResetPairings(_ context.Context) error {
	if a.pairing != nil {
		return a.pairing.ResetPairings()
	}
	return nil
}

func (a *daemonApp) StopActiveTask(_ context.Context) (bool, error) {
	if a.orchestrator != nil {
		return a.orchestrator.CancelTask("", "stopped_by_rpc"), nil
	}
	if a.leases != nil {
		return a.leases.StopActiveTask("", "stopped_by_rpc"), nil
	}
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

// runNativeHostShim implements the thin Chrome Native Messaging shim (§4.2 / §4.3 / §7.2).
func runNativeHostShim(args []string) int {
	cfg, err := config.ParseDaemonFlags("native-host", args, os.Stderr)
	if err != nil {
		return 2
	}
	exePath, _ := os.Executable()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := shim.RunNativeHost(ctx, cfg.Paths, exePath, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "native-host shim error: %v\n", err)
		return 1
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := shim.RunMCPStdio(ctx, cfg.Paths, exePath, nil, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "mcp-stdio shim error: %v\n", err)
		return 1
	}
	return 0
}

func emitReadyLine(obj map[string]any) {
	b, err := json.Marshal(obj)
	if err != nil {
		return
	}
	_, _ = os.Stdout.Write(append(b, '\n'))
}
