package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

const (
	DefaultExternalIdleTimeout = 3 * time.Minute
	DefaultExternalAcceptWait  = 45 * time.Second
)

// TaskLease represents the sole machine-wide active browser automation task (§5.2 / §6.6).
type TaskLease struct {
	TaskID             string
	SessionID          string
	Origin             string // "sidepanel" | "external_mcp"
	ExternalClientName string
	OwnerConnID        string
	ClientInstanceID   string
	BrowserType        string
	WindowID           int
	AgentID            string
	Summary            string
	StartedAt          int64
	TaskMCPToken       string

	Scope     *safety.TaskScope
	Snapshots *safety.SnapshotStore
	Ctx       context.Context
	Cancel    context.CancelFunc

	lastActivity atomic.Int64
}

// Touch updates the lease's last tool activity timestamp for idle timeout tracking.
func (l *TaskLease) Touch() {
	l.lastActivity.Store(time.Now().UnixNano())
}

// LastActivityTime returns the last recorded activity timestamp.
func (l *TaskLease) LastActivityTime() time.Time {
	ns := l.lastActivity.Load()
	if ns == 0 {
		return time.UnixMilli(l.StartedAt)
	}
	return time.Unix(0, ns)
}

// ToSummary builds the Wire v1 ActiveTaskSummary for hello.ack and TASK_BUSY responses.
func (l *TaskLease) ToSummary() *protocol.ActiveTaskSummary {
	if l == nil {
		return nil
	}
	return &protocol.ActiveTaskSummary{
		TaskID:             l.TaskID,
		SessionID:          l.SessionID,
		Origin:             l.Origin,
		ExternalClientName: l.ExternalClientName,
		BrowserType:        l.BrowserType,
		WindowID:           l.WindowID,
		Summary:            l.Summary,
		StartedAt:          l.StartedAt,
	}
}

type externalAuthResult struct {
	accepted      bool
	windowID      int
	allowedTabIDs []int
	reason        string
}

// LeaseManager coordinates the sole global ActiveTaskLease across side-panel tasks and external MCP clients.
type LeaseManager struct {
	registry              *gateway.ClientRegistry
	driver                driver.BrowserDriver
	gate                  *safety.Gate
	idleTimeout           time.Duration
	externalAcceptWait    time.Duration
	allowExternalNoPrompt bool

	mu               sync.Mutex
	active           *TaskLease
	pendingExtReq    map[string]chan externalAuthResult
	onLeaseReleased  func(taskID string, reason string)
}

// LeaseManagerOptions configures LeaseManager.
type LeaseManagerOptions struct {
	Registry              *gateway.ClientRegistry
	Driver                driver.BrowserDriver
	Gate                  *safety.Gate
	IdleTimeout           time.Duration
	ExternalAcceptWait    time.Duration
	AllowExternalNoPrompt bool
}

// NewLeaseManager creates a LeaseManager.
func NewLeaseManager(opts LeaseManagerOptions) *LeaseManager {
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultExternalIdleTimeout
	}
	if opts.ExternalAcceptWait <= 0 {
		opts.ExternalAcceptWait = DefaultExternalAcceptWait
	}
	return &LeaseManager{
		registry:              opts.Registry,
		driver:                opts.Driver,
		gate:                  opts.Gate,
		idleTimeout:           opts.IdleTimeout,
		externalAcceptWait:    opts.ExternalAcceptWait,
		allowExternalNoPrompt: opts.AllowExternalNoPrompt,
		pendingExtReq:         make(map[string]chan externalAuthResult),
	}
}

// SetOnLeaseReleased installs a callback notified whenever an active lease terminates.
func (m *LeaseManager) SetOnLeaseReleased(fn func(taskID string, reason string)) {
	m.mu.Lock()
	m.onLeaseReleased = fn
	m.mu.Unlock()
}

// Active returns the currently held global TaskLease, or nil if idle.
func (m *LeaseManager) Active() *TaskLease {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// ActiveSummary returns a Wire v1 summary of the active task, or nil.
func (m *LeaseManager) ActiveSummary() *protocol.ActiveTaskSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active.ToSummary()
}

// ValidateInternalTaskToken checks whether bearer matches the active task's ephemeral TaskMCPToken.
func (m *LeaseManager) ValidateInternalTaskToken(bearer, taskID string) (*TaskLease, bool) {
	m.mu.Lock()
	cur := m.active
	m.mu.Unlock()
	if cur == nil || cur.TaskMCPToken == "" || bearer == "" {
		return nil, false
	}
	if taskID != "" && cur.TaskID != taskID {
		return nil, false
	}
	if len(bearer) != len(cur.TaskMCPToken) || subtle.ConstantTimeCompare([]byte(bearer), []byte(cur.TaskMCPToken)) != 1 {
		return nil, false
	}
	return cur, true
}

// AcquireSidePanelLease reserves the global singleton task lease for a side-panel task.start.
func (m *LeaseManager) AcquireSidePanelLease(
	parentCtx context.Context,
	req protocol.TaskStartPayload,
	clientInfo gateway.ClientInfo,
) (*TaskLease, error) {
	m.mu.Lock()
	if m.active != nil {
		busy := m.active.ToSummary()
		m.mu.Unlock()
		return nil, protocol.NewCodedError(protocol.ErrTaskBusy,
			fmt.Sprintf("another task (%s) is already active on %s window %d", busy.TaskID, busy.BrowserType, busy.WindowID),
			map[string]any{"activeTask": busy})
	}
	tok, err := newEphemeralToken()
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parentCtx)
	lease := &TaskLease{
		TaskID:           req.TaskID,
		SessionID:        req.SessionID,
		Origin:           "sidepanel",
		ClientInstanceID: clientInfo.ClientInstanceID,
		BrowserType:      clientInfo.BrowserType,
		WindowID:         req.WindowID,
		AgentID:          req.AgentID,
		Summary:          truncateSummary(req.Prompt, 64),
		StartedAt:        time.Now().UnixMilli(),
		TaskMCPToken:     tok,
		Scope:            safety.NewTaskScope(req.AllowedTabIDs),
		Snapshots:        safety.NewSnapshotStore(),
		Ctx:              ctx,
		Cancel:           cancel,
	}
	lease.Touch()
	m.active = lease
	m.mu.Unlock()
	return lease, nil
}

// StartExternalSession handles browser_session_start from any standard external MCP client
// (Manus Desktop, Workbuddy, Doubao, Claude Desktop, Cursor, etc.).
func (m *LeaseManager) StartExternalSession(
	ctx context.Context,
	ownerConnID string,
	clientName string,
	goal string,
	preferredBrowser string,
	startURL string,
) (*TaskLease, error) {
	if clientName == "" {
		clientName = "external-mcp-client"
	}
	if startURL != "" {
		if _, err := safety.CheckNavigateURL(startURL); err != nil {
			return nil, err
		}
	}

	m.mu.Lock()
	if m.active != nil {
		busy := m.active.ToSummary()
		m.mu.Unlock()
		return nil, protocol.NewCodedError(protocol.ErrTaskBusy,
			fmt.Sprintf("another task (%s) is already active on %s window %d", busy.TaskID, busy.BrowserType, busy.WindowID),
			map[string]any{"activeTask": busy})
	}
	m.mu.Unlock()

	clientInfo, ok := m.registry.SelectPreferred(preferredBrowser)
	if !ok {
		return nil, protocol.NewCodedError(protocol.ErrExtensionDisconnected,
			"no Chrome or Safari VoiceInput extension is currently connected")
	}

	taskID := protocol.NewID("task")
	sessionID := protocol.NewID("extsess")

	var windowID int
	var allowedTabs []int

	// Send task.external_request to browser extension so the extension registers taskId and Way-A scope (§6.6).
	respCh := make(chan externalAuthResult, 1)
	m.mu.Lock()
	m.pendingExtReq[taskID] = respCh
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.pendingExtReq, taskID)
		m.mu.Unlock()
	}()

	reqEnv, err := protocol.NewEnvelope(protocol.TypeTaskExternalRequest, protocol.TaskExternalRequestPayload{
		TaskID:     taskID,
		SessionID:  sessionID,
		ClientName: clientName,
		Goal:       truncateSummary(goal, 120),
		URL:        startURL,
	})
	if err != nil {
		return nil, err
	}
	if err := m.registry.SendTo(clientInfo.ClientInstanceID, reqEnv); err != nil {
		return nil, err
	}

	waitDur := m.externalAcceptWait
	if m.allowExternalNoPrompt {
		// In dev/verification mode, still give extension 250ms to reply with task.external_accept,
		// and if using an older extension stub without external handshake, fall back to its reported active tab.
		waitDur = 250 * time.Millisecond
	}

	timer := time.NewTimer(waitDur)
	defer timer.Stop()

	select {
	case res := <-respCh:
		if !res.accepted {
			reason := res.reason
			if reason == "" {
				reason = "user rejected external MCP session request in browser"
			}
			return nil, protocol.NewCodedError(protocol.ErrApprovalRejected, reason)
		}
		windowID = res.windowID
		allowedTabs = res.allowedTabIDs
	case <-timer.C:
		if !m.allowExternalNoPrompt {
			return nil, protocol.NewCodedError(protocol.ErrApprovalTimeout,
				"timed out waiting for browser extension authorization of external MCP session")
		}
		for _, w := range clientInfo.Windows {
			if w.ActiveTabID > 0 {
				windowID = w.WindowID
				allowedTabs = []int{w.ActiveTabID}
				break
			}
		}
		if len(allowedTabs) == 0 {
			allowedTabs = []int{1}
		}
	case <-ctx.Done():
		return nil, protocol.NewCodedError(protocol.ErrStopped, "external session start cancelled")
	}

	m.mu.Lock()
	if m.active != nil {
		busy := m.active.ToSummary()
		m.mu.Unlock()
		return nil, protocol.NewCodedError(protocol.ErrTaskBusy, "another task started concurrently",
			map[string]any{"activeTask": busy})
	}
	leaseCtx, leaseCancel := context.WithCancel(context.Background())
	lease := &TaskLease{
		TaskID:             taskID,
		SessionID:          sessionID,
		Origin:             "external_mcp",
		ExternalClientName: clientName,
		OwnerConnID:        ownerConnID,
		ClientInstanceID:   clientInfo.ClientInstanceID,
		BrowserType:        clientInfo.BrowserType,
		WindowID:           windowID,
		Summary:            truncateSummary(goal, 64),
		StartedAt:          time.Now().UnixMilli(),
		Scope:              safety.NewTaskScope(allowedTabs),
		Snapshots:          safety.NewSnapshotStore(),
		Ctx:                leaseCtx,
		Cancel:             leaseCancel,
	}
	lease.Touch()
	m.active = lease
	m.mu.Unlock()

	// Start idle-timeout watchdog (Lease Release Guarantee #3; paused during pending confirmation/takeover holds!).
	go m.watchExternalIdle(lease)

	return lease, nil
}

// HandleExternalAccept completes a pending task.external_request handshake.
func (m *LeaseManager) HandleExternalAccept(p protocol.TaskExternalAcceptPayload) {
	m.mu.Lock()
	ch, ok := m.pendingExtReq[p.TaskID]
	m.mu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- externalAuthResult{accepted: true, windowID: p.WindowID, allowedTabIDs: p.AllowedTabIDs}:
	default:
	}
}

// HandleExternalReject declines a pending task.external_request handshake.
func (m *LeaseManager) HandleExternalReject(p protocol.TaskExternalRejectPayload) {
	m.mu.Lock()
	ch, ok := m.pendingExtReq[p.TaskID]
	m.mu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- externalAuthResult{accepted: false, reason: p.Reason}:
	default:
	}
}

// EndExternalSession explicitly releases the external MCP lease (Lease Release Guarantee #1).
func (m *LeaseManager) EndExternalSession(ownerConnID, summary string) (bool, error) {
	m.mu.Lock()
	cur := m.active
	if cur == nil || cur.Origin != "external_mcp" || (ownerConnID != "" && cur.OwnerConnID != ownerConnID) {
		m.mu.Unlock()
		return false, nil
	}
	m.active = nil
	cb := m.onLeaseReleased
	m.mu.Unlock()

	m.teardownLease(cur, "done", summary)
	if cb != nil {
		cb(cur.TaskID, "done")
	}
	return true, nil
}

// ReleaseByOwnerConn immediately releases any external MCP lease owned by a disconnecting client (Guarantee #2).
func (m *LeaseManager) ReleaseByOwnerConn(ownerConnID string) bool {
	if ownerConnID == "" {
		return false
	}
	m.mu.Lock()
	cur := m.active
	if cur == nil || cur.Origin != "external_mcp" || cur.OwnerConnID != ownerConnID {
		m.mu.Unlock()
		return false
	}
	m.active = nil
	cb := m.onLeaseReleased
	m.mu.Unlock()

	m.teardownLease(cur, "cancelled", "external MCP client disconnected")
	if cb != nil {
		cb(cur.TaskID, "client_disconnected")
	}
	return true
}

// StopActiveTask deterministically revokes the active task lease (Guarantee #4 / §10.4).
func (m *LeaseManager) StopActiveTask(taskID, reason string) bool {
	m.mu.Lock()
	cur := m.active
	if cur == nil || (taskID != "" && cur.TaskID != taskID) {
		m.mu.Unlock()
		return false
	}
	m.active = nil
	cb := m.onLeaseReleased
	m.mu.Unlock()

	if reason == "" {
		reason = "stopped_by_user"
	}
	m.teardownLease(cur, "cancelled", reason)
	if cb != nil {
		cb(cur.TaskID, reason)
	}
	return true
}

// ReleaseTask releases a finished side-panel task without broadcasting a duplicate cancel.
func (m *LeaseManager) ReleaseTask(taskID string) {
	m.mu.Lock()
	cur := m.active
	if cur == nil || cur.TaskID != taskID {
		m.mu.Unlock()
		return
	}
	m.active = nil
	cb := m.onLeaseReleased
	m.mu.Unlock()

	cur.TaskMCPToken = ""
	cur.Cancel()
	cur.Snapshots.Clear()
	if cb != nil {
		cb(cur.TaskID, "released")
	}
}

func (m *LeaseManager) teardownLease(lease *TaskLease, eventKind, reason string) {
	lease.TaskMCPToken = ""
	lease.Cancel()
	if m.gate != nil {
		m.gate.CancelTask(lease.TaskID)
	}
	if m.driver != nil && eventKind == "cancelled" {
		_ = m.driver.AbortTask(context.Background(), lease.ClientInstanceID, lease.TaskID)
	}
	lease.Snapshots.Clear()

	if m.registry != nil && lease.ClientInstanceID != "" {
		ev, err := protocol.NewEnvelope(protocol.TypeTaskEvent, protocol.TaskEventPayload{
			Kind:      eventKind,
			TaskID:    lease.TaskID,
			SessionID: lease.SessionID,
			WindowID:  lease.WindowID,
			Reason:    reason,
			Message:   reason,
		})
		if err == nil {
			_ = m.registry.SendTo(lease.ClientInstanceID, ev)
		}
	}
}

func (m *LeaseManager) watchExternalIdle(lease *TaskLease) {
	checkEvery := m.idleTimeout / 6
	if checkEvery < 20*time.Millisecond {
		checkEvery = 20 * time.Millisecond
	}
	if checkEvery > 5*time.Second {
		checkEvery = 5 * time.Second
	}
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()

	for {
		select {
		case <-lease.Ctx.Done():
			return
		case <-ticker.C:
			// Pause idle timeout while user is reviewing an approval or human takeover card (§6.6)!
			if m.gate != nil && m.gate.HasPendingHold(lease.TaskID) {
				lease.Touch()
				continue
			}
			if time.Since(lease.LastActivityTime()) >= m.idleTimeout {
				m.StopActiveTask(lease.TaskID, "external_session_idle_timeout")
				return
			}
		}
	}
}

func newEphemeralToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func truncateSummary(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "..."
}
