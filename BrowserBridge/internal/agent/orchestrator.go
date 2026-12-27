package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
	"github.com/daubert/voiceinput/browser-bridge/internal/mcpserver"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

// Orchestrator drives side-panel natural-language browser automation tasks end-to-end (§8 / §4.3 / §10.4).
type Orchestrator struct {
	workspacesRoot string
	mcpURLProvider func() string
	registry       *gateway.ClientRegistry
	leases         *mcpserver.LeaseManager
	driver         driver.BrowserDriver
	gate           *safety.Gate
	journal        *lifecycle.JournalStore
	logger         *logging.RedactedLogger

	mu                sync.Mutex
	adapters          map[string]Adapter
	cachedAvail       []protocol.AgentAvailability
	sessionAgentIDs   map[string]string // voiceinput sessionId -> external agentSessionId/threadId
	activeHandle      TurnHandle
	activeTaskID      string
	activeCancelled   bool
	interruptedEntry  *lifecycle.TaskJournalEntry
}

// OrchestratorOptions configures the Agent Bridge Orchestrator.
type OrchestratorOptions struct {
	WorkspacesRoot  string
	MCPURLProvider  func() string
	Registry        *gateway.ClientRegistry
	Leases          *mcpserver.LeaseManager
	Driver          driver.BrowserDriver
	Gate            *safety.Gate
	Journal         *lifecycle.JournalStore
	Logger          *logging.RedactedLogger
	Adapters        []Adapter
	InitialRecovery *lifecycle.TaskJournalEntry
}

// NewOrchestrator creates an Orchestrator and prunes stale workspaces.
func NewOrchestrator(opts OrchestratorOptions) *Orchestrator {
	o := &Orchestrator{
		workspacesRoot:   opts.WorkspacesRoot,
		mcpURLProvider:   opts.MCPURLProvider,
		registry:         opts.Registry,
		leases:           opts.Leases,
		driver:           opts.Driver,
		gate:             opts.Gate,
		journal:          opts.Journal,
		logger:           opts.Logger,
		adapters:         make(map[string]Adapter),
		sessionAgentIDs:  make(map[string]string),
		interruptedEntry: opts.InitialRecovery,
	}
	for _, ad := range opts.Adapters {
		o.adapters[ad.ID()] = ad
	}
	if opts.WorkspacesRoot != "" {
		go PruneOldWorkspaces(opts.WorkspacesRoot, 24*time.Hour)
	}
	return o
}

// ProbeAgents runs Fail-Closed probes across all registered adapters and caches the availability list.
func (o *Orchestrator) ProbeAgents(ctx context.Context) []protocol.AgentAvailability {
	o.mu.Lock()
	list := make([]Adapter, 0, len(o.adapters))
	for _, id := range []string{"claude-code", "codex"} {
		if ad, ok := o.adapters[id]; ok {
			list = append(list, ad)
		}
	}
	for id, ad := range o.adapters {
		if id != "claude-code" && id != "codex" {
			list = append(list, ad)
		}
	}
	o.mu.Unlock()

	results := make([]protocol.AgentAvailability, 0, len(list))
	for _, ad := range list {
		results = append(results, ad.Probe(ctx))
	}

	o.mu.Lock()
	o.cachedAvail = results
	o.mu.Unlock()
	return results
}

// AvailableAgents returns the latest cached availability snapshot.
func (o *Orchestrator) AvailableAgents() []protocol.AgentAvailability {
	o.mu.Lock()
	defer o.mu.Unlock()
	cp := make([]protocol.AgentAvailability, len(o.cachedAvail))
	copy(cp, o.cachedAvail)
	return cp
}

// InterruptedSummary returns the currently unresolved interrupted task summary (if any) for hello.ack.
func (o *Orchestrator) InterruptedSummary() *protocol.InterruptedTaskSummary {
	o.mu.Lock()
	entry := o.interruptedEntry
	o.mu.Unlock()
	if entry == nil {
		return nil
	}
	return &protocol.InterruptedTaskSummary{
		TaskID:              entry.TaskID,
		SessionID:           entry.SessionID,
		Reason:              "bridge_restarted",
		Recoverable:         entry.AgentSessionID != "",
		UncertainSideEffect: entry.PendingSideEffectCmd != "",
	}
}

// StartTask handles `task.start` from Chrome/Safari Side Panel.
func (o *Orchestrator) StartTask(ctx context.Context, clientID string, req protocol.TaskStartPayload) {
	if req.TaskID == "" {
		req.TaskID = protocol.NewID("task")
	}
	if req.SessionID == "" {
		req.SessionID = protocol.NewID("sess")
	}
	if len(req.AllowedTabIDs) == 0 && req.ActiveTabContext != nil && req.ActiveTabContext.TabID > 0 {
		req.AllowedTabIDs = []int{req.ActiveTabContext.TabID}
	}
	if req.WindowID == 0 && req.ActiveTabContext != nil && req.ActiveTabContext.WindowID > 0 {
		req.WindowID = req.ActiveTabContext.WindowID
	}

	clientInfo, ok := o.registry.Get(clientID)
	if !ok {
		return
	}

	o.mu.Lock()
	ad, adOK := o.adapters[req.AgentID]
	resumeID := o.sessionAgentIDs[req.SessionID]
	o.mu.Unlock()

	if !adOK {
		o.sendErrorEvent(clientID, req.TaskID, req.SessionID, req.WindowID, protocol.ErrAgentNotInstalled,
			fmt.Sprintf("unknown agentId %q", req.AgentID))
		return
	}

	lease, err := o.leases.AcquireSidePanelLease(ctx, req, clientInfo)
	if err != nil {
		code := protocol.ErrTaskBusy
		msg := err.Error()
		var ce *protocol.CodedError
		if errors.As(err, &ce) {
			code = ce.Code
			msg = ce.Message
		}
		o.sendErrorEvent(clientID, req.TaskID, req.SessionID, req.WindowID, code, msg)
			return
		}

		o.runTaskWithLease(lease, ad, req.Prompt, req.EffectiveURL(), req.EffectiveTitle(), resumeID)
	}

// ResumeInterruptedTask handles user clicking "继续任务" (`task.resume`) after inspecting the page (§4.3).
func (o *Orchestrator) ResumeInterruptedTask(ctx context.Context, clientID string, req protocol.TaskResumePayload) {
	o.mu.Lock()
	entry := o.interruptedEntry
	if entry == nil || (req.TaskID != "" && entry.TaskID != req.TaskID) {
		o.mu.Unlock()
		o.sendErrorEvent(clientID, req.TaskID, req.SessionID, 0, protocol.ErrInvalidMessage, "no matching interrupted task to resume")
		return
	}
	ad, adOK := o.adapters[entry.AgentID]
	o.interruptedEntry = nil
	o.mu.Unlock()

	if !adOK {
		o.sendErrorEvent(clientID, entry.TaskID, entry.SessionID, entry.WindowID, protocol.ErrAgentNotInstalled,
			fmt.Sprintf("agent %q unavailable for resume", entry.AgentID))
		return
	}
	clientInfo, ok := o.registry.Get(clientID)
	if !ok {
		return
	}
	newTaskID := protocol.NewID("task")
	startReq := protocol.TaskStartPayload{
		TaskID:        newTaskID,
		SessionID:     entry.SessionID,
		AgentID:       entry.AgentID,
		WindowID:      entry.WindowID,
		AllowedTabIDs: entry.AllowedTabIDs,
		Prompt:        "上次任务因服务或 Agent 中断而暂停。请先调用 browser_snapshot 核对当前页面最新状态，再继续完成未完成的步骤。",
	}
	lease, err := o.leases.AcquireSidePanelLease(ctx, startReq, clientInfo)
	if err != nil {
		o.sendErrorEvent(clientID, newTaskID, entry.SessionID, entry.WindowID, protocol.ErrTaskBusy, err.Error())
		return
	}
	o.runTaskWithLease(lease, ad, startReq.Prompt, "", "", entry.AgentSessionID)
}

// DiscardInterruptedTask handles user clicking "放弃" (`task.discard`).
func (o *Orchestrator) DiscardInterruptedTask(taskID string) {
	o.mu.Lock()
	if o.interruptedEntry != nil && (taskID == "" || o.interruptedEntry.TaskID == taskID) {
		o.interruptedEntry = nil
	}
	o.mu.Unlock()
	if o.journal != nil {
		_ = o.journal.Clear()
	}
}

// CancelTask executes the deterministic <=300ms Stop chain (§10.4):
// 1) mark userCancelled -> 2) revoke MCP token & cancel lease ctx -> 3) unblock SafetyGate ->
// 4) abort extension breaker -> 5) kill Agent process group -> 6) clear journal & broadcast cancelled.
func (o *Orchestrator) CancelTask(taskID, reason string) bool {
	if reason == "" {
		reason = "stopped_by_user"
	}

	o.mu.Lock()
	if o.activeTaskID != "" && (taskID == "" || o.activeTaskID == taskID) {
		o.activeCancelled = true
		handle := o.activeHandle
		o.mu.Unlock()

		// Fire extension breaker & lease revocation immediately (non-blocking, <10ms).
		stopped := o.leases.StopActiveTask(taskID, reason)

		// Kill Agent process tree deterministically (<=120ms).
		if handle != nil {
			_ = handle.Abort()
		}
		if o.journal != nil {
			_ = o.journal.Clear()
		}
		return stopped || handle != nil
	}
	o.mu.Unlock()

	// Fall back to stopping an external MCP session if no side-panel Agent is running!
	return o.leases.StopActiveTask(taskID, reason)
}

func (o *Orchestrator) runTaskWithLease(
	lease *mcpserver.TaskLease,
	ad Adapter,
	prompt, currentURL, currentTitle, resumeAgentSessionID string,
) {
	mcpURL := ""
	if o.mcpURLProvider != nil {
		mcpURL = o.mcpURLProvider()
	}
	wsInfo, err := PrepareWorkspace(o.workspacesRoot, lease.SessionID, lease.TaskID, mcpURL, lease.TaskMCPToken)
	if err != nil {
		o.leases.ReleaseTask(lease.TaskID)
		o.sendErrorEvent(lease.ClientInstanceID, lease.TaskID, lease.SessionID, lease.WindowID, protocol.ErrInvalidMessage, err.Error())
		return
	}

	var muSess sync.Mutex
	agentSessID := resumeAgentSessionID
	doneMessage := ""

	handle, err := ad.StartTurn(lease.Ctx, TurnRequest{
		TaskID:               lease.TaskID,
		SessionID:            lease.SessionID,
		ResumeAgentSessionID: resumeAgentSessionID,
		Prompt:               prompt,
		SystemPrompt:         DefaultBrowserSystemPrompt,
		CurrentURL:           currentURL,
		CurrentTitle:         currentTitle,
		WorkDir:              wsInfo.Dir,
		MCPConfigPath:        wsInfo.MCPConfigPath,
		MCPURL:               mcpURL,
		TaskMCPToken:         lease.TaskMCPToken,
		OnEvent: func(ev AgentEvent) {
			switch ev.Kind {
			case EventSessionID:
				if ev.AgentSessionID != "" {
					muSess.Lock()
					agentSessID = ev.AgentSessionID
					muSess.Unlock()
					o.mu.Lock()
					o.sessionAgentIDs[lease.SessionID] = ev.AgentSessionID
					o.mu.Unlock()
					o.saveJournal(lease, ev.AgentSessionID, 0, 0, "running")
				}
			case EventStepUpdate:
				o.sendTaskEvent(lease, protocol.TaskEventPayload{
					Kind:    "step_update",
					Summary: ev.Text,
				})
			case EventAssistantMessage:
				o.sendTaskEvent(lease, protocol.TaskEventPayload{
					Kind:    "assistant_message",
					Message: ev.Text,
				})
			case EventDone:
				muSess.Lock()
				doneMessage = ev.Text
				muSess.Unlock()
			case EventError:
				o.sendTaskEvent(lease, protocol.TaskEventPayload{
					Kind:      "error",
					ErrorCode: ev.ErrorCode,
					Message:   ev.Text,
				})
			}
		},
	})
	if err != nil {
		RemoveMCPConfig(wsInfo.MCPConfigPath)
		o.leases.ReleaseTask(lease.TaskID)
		code := protocol.ErrAgentCrashed
		msg := err.Error()
		var ce *protocol.CodedError
		if errors.As(err, &ce) {
			code = ce.Code
			msg = ce.Message
		}
		o.sendErrorEvent(lease.ClientInstanceID, lease.TaskID, lease.SessionID, lease.WindowID, code, msg)
		return
	}

	o.mu.Lock()
	o.activeHandle = handle
	o.activeTaskID = lease.TaskID
	o.activeCancelled = false
	o.mu.Unlock()

	o.saveJournal(lease, resumeAgentSessionID, handle.PGID(), handle.StartTimeUnix(), "running")

	// Monitor completion asynchronously so inbound extension loop stays completely unblocked!
	go func() {
		waitErr := handle.Wait()
		RemoveMCPConfig(wsInfo.MCPConfigPath)

		o.mu.Lock()
		wasCancelled := o.activeCancelled
		if o.activeTaskID == lease.TaskID {
			o.activeHandle = nil
			o.activeTaskID = ""
			o.activeCancelled = false
		}
		o.mu.Unlock()

		muSess.Lock()
		finalAgentSessID := agentSessID
		finalDoneMessage := doneMessage
		muSess.Unlock()

		if wasCancelled {
			// CancelTask already revoked lease and emitted task.event(cancelled).
			if o.journal != nil {
				_ = o.journal.Clear()
			}
			return
		}

		if waitErr != nil {
			// Unexpected Agent child crash -> emit task.event(interrupted) so user inspects page & chooses!
			entry := lifecycle.TaskJournalEntry{
				TaskID:           lease.TaskID,
				SessionID:        lease.SessionID,
				Origin:           "sidepanel",
				AgentID:          lease.AgentID,
				AgentSessionID:   finalAgentSessID,
				ClientInstanceID: lease.ClientInstanceID,
				BrowserType:      lease.BrowserType,
				WindowID:         lease.WindowID,
				AllowedTabIDs:    lease.Scope.AllowedTabIDs(),
				State:            "interrupted",
			}
			if o.journal != nil {
				_ = o.journal.Save(entry)
			}
			o.mu.Lock()
			o.interruptedEntry = &entry
			o.mu.Unlock()

			o.leases.ReleaseTask(lease.TaskID)
			o.sendTaskEvent(lease, protocol.TaskEventPayload{
				Kind:        "interrupted",
				Reason:      "agent_crashed",
				Recoverable: finalAgentSessID != "",
				Message:     "Agent 进程异常退出，请核对当前页面状态后选择继续、重新执行或放弃。",
			})
			return
		}

		if o.journal != nil {
			_ = o.journal.Clear()
		}
		// Strict happens-before: release singleton lease BEFORE emitting task.event(done)
		// so back-to-back tasks from the UI never hit a spurious TASK_BUSY race.
		o.leases.ReleaseTask(lease.TaskID)
		o.sendTaskEvent(lease, protocol.TaskEventPayload{
			Kind:    "done",
			Message: finalDoneMessage,
		})
	}()
}

func (o *Orchestrator) saveJournal(lease *mcpserver.TaskLease, agentSessID string, pgid int, startUnix int64, state string) {
	if o.journal == nil {
		return
	}
	_ = o.journal.Save(lifecycle.TaskJournalEntry{
		TaskID:           lease.TaskID,
		SessionID:        lease.SessionID,
		Origin:           "sidepanel",
		AgentID:          lease.AgentID,
		AgentSessionID:   agentSessID,
		AgentPGID:        pgid,
		AgentStartTime:   startUnix,
		ClientInstanceID: lease.ClientInstanceID,
		BrowserType:      lease.BrowserType,
		WindowID:         lease.WindowID,
		AllowedTabIDs:    lease.Scope.AllowedTabIDs(),
		State:            state,
	})
}

func (o *Orchestrator) sendTaskEvent(lease *mcpserver.TaskLease, p protocol.TaskEventPayload) {
	p.TaskID = lease.TaskID
	p.SessionID = lease.SessionID
	p.WindowID = lease.WindowID
	env, err := protocol.NewEnvelope(protocol.TypeTaskEvent, p)
	if err == nil {
		_ = o.registry.SendTo(lease.ClientInstanceID, env)
	}
}

func (o *Orchestrator) sendErrorEvent(clientID, taskID, sessionID string, windowID int, code protocol.ErrorCode, msg string) {
	env, err := protocol.NewEnvelope(protocol.TypeTaskEvent, protocol.TaskEventPayload{
		Kind:      "error",
		TaskID:    taskID,
		SessionID: sessionID,
		WindowID:  windowID,
		ErrorCode: code,
		Message:   msg,
	})
	if err == nil {
		_ = o.registry.SendTo(clientID, env)
	}
}
	// Note: replaced below
