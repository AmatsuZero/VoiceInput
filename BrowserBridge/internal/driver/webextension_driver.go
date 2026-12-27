package driver

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const (
	DefaultCommandTimeoutMs = 15000
	MaxWaitForTimeoutMs     = 30000
	DefaultReconnectWait    = 5 * time.Second
	DefaultReadOnlyBackoff  = 500 * time.Millisecond
)

type inflightCommand struct {
	cmdID            string
	taskID           string
	clientInstanceID string
	action           protocol.BrowserAction
	resultCh         chan DriverResult
	disconnectCh     chan struct{}
	disconnectedOnce sync.Once
}

func (c *inflightCommand) markDisconnected() {
	c.disconnectedOnce.Do(func() {
		close(c.disconnectCh)
	})
}

// WebExtensionDriver is the v1 default BrowserDriver executing atomic actions over
// Chrome/Safari WebExtension via Extension Gateway (§5.1, §6.5, §4.5).
type WebExtensionDriver struct {
	registry        *gateway.ClientRegistry
	reconnectWait   time.Duration
	readOnlyBackoff time.Duration

	mu               sync.Mutex
	inflight         map[string]*inflightCommand
	reconnectWaiters map[string][]chan struct{}
}

// NewWebExtensionDriver constructs a WebExtensionDriver backed by registry.
func NewWebExtensionDriver(registry *gateway.ClientRegistry) *WebExtensionDriver {
	return &WebExtensionDriver{
		registry:         registry,
		reconnectWait:    DefaultReconnectWait,
		readOnlyBackoff:  DefaultReadOnlyBackoff,
		inflight:         make(map[string]*inflightCommand),
		reconnectWaiters: make(map[string][]chan struct{}),
	}
}

// SetTimings overrides reconnect/backoff timings for deterministic unit testing.
func (d *WebExtensionDriver) SetTimings(reconnectWait, readOnlyBackoff time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if reconnectWait > 0 {
		d.reconnectWait = reconnectWait
	}
	if readOnlyBackoff >= 0 {
		d.readOnlyBackoff = readOnlyBackoff
	}
}

func (d *WebExtensionDriver) ID() string { return "webextension" }

func (d *WebExtensionDriver) Capabilities() DriverCapabilities {
	return DriverCapabilities{
		SupportsAuthenticatedTabs: true,
		SupportsScreenshot:        true,
		SupportsNetworkDebug:      false,
	}
}

func (d *WebExtensionDriver) ListClients(_ context.Context) ([]gateway.ClientInfo, error) {
	return d.registry.List(), nil
}

// HandleCommandResult routes an inbound command.result envelope to the waiting Execute call.
func (d *WebExtensionDriver) HandleCommandResult(res protocol.CommandResultPayload) {
	d.mu.Lock()
	cmd, ok := d.inflight[res.CmdID]
	d.mu.Unlock()
	if !ok {
		return
	}
	select {
	case cmd.resultCh <- DriverResult{
		CmdID:     res.CmdID,
		OK:        res.OK,
		Data:      res.Data,
		ErrorCode: res.ErrorCode,
		ErrorMsg:  res.ErrorMsg,
	}:
	default:
	}
}

// NotifyClientDisconnected signals in-flight commands for clientID that the MV3 channel dropped.
func (d *WebExtensionDriver) NotifyClientDisconnected(clientID string) {
	d.mu.Lock()
	for _, cmd := range d.inflight {
		if cmd.clientInstanceID == clientID {
			cmd.markDisconnected()
		}
	}
	d.mu.Unlock()
}

// NotifyClientConnected wakes any goroutines waiting for clientID to reconnect.
func (d *WebExtensionDriver) NotifyClientConnected(clientID string) {
	d.mu.Lock()
	waiters := d.reconnectWaiters[clientID]
	delete(d.reconnectWaiters, clientID)
	d.mu.Unlock()

	for _, ch := range waiters {
		close(ch)
	}
}

// Execute dispatches one atomic browser command with explicit cmdId + timeoutMs and §6.5 anti-replay policy.
func (d *WebExtensionDriver) Execute(ctx context.Context, req DriverCommand) (DriverResult, error) {
	if !protocol.IsValidAction(req.Action) {
		return DriverResult{}, protocol.NewCodedError(protocol.ErrInvalidMessage, "forbidden or unknown browser action")
	}
	if req.CmdID == "" {
		req.CmdID = protocol.NewID("cmd")
	}
	if req.TimeoutMs <= 0 {
		req.TimeoutMs = DefaultCommandTimeoutMs
	}
	if req.Action == protocol.ActionWaitFor && req.TimeoutMs > MaxWaitForTimeoutMs {
		req.TimeoutMs = MaxWaitForTimeoutMs
	}
	if len(req.Params) == 0 {
		req.Params = json.RawMessage(`{}`)
	}

	res, disconnected, err := d.dispatchOnce(ctx, req)
	if !disconnected {
		return res, err
	}

	// Transport disconnected while command was in-flight (e.g., Chrome MV3 Service Worker sleep).
	// Wait for reconnect within bounded grace period.
	if !d.waitForReconnect(ctx, req.ClientInstanceID) {
		if protocol.IsSideEffectAction(req.Action) {
			return DriverResult{
				CmdID:     req.CmdID,
				OK:        false,
				ErrorCode: protocol.ErrUncertainSideEffect,
				ErrorMsg:  "extension disconnected during side-effect action; replay forbidden",
			}, protocol.NewCodedError(protocol.ErrUncertainSideEffect, "extension disconnected during side-effect action")
		}
		return DriverResult{
			CmdID:     req.CmdID,
			OK:        false,
			ErrorCode: protocol.ErrExtensionDisconnected,
			ErrorMsg:  "extension disconnected and did not reconnect in time",
		}, protocol.NewCodedError(protocol.ErrExtensionDisconnected, "extension disconnected")
	}

	// Side-effect actions MUST NEVER be replayed with a new cmdId!
	// Query the extension's idempotent cmdId cache using the EXACT original cmdId (§6.5 / §7.4).
	if protocol.IsSideEffectAction(req.Action) {
		cached, ok := d.queryExtensionCache(ctx, req.ClientInstanceID, req.TaskID, req.CmdID)
		if ok {
			return cached, nil
		}
		return DriverResult{
			CmdID:     req.CmdID,
			OK:        false,
			ErrorCode: protocol.ErrUncertainSideEffect,
			ErrorMsg:  "side-effect action outcome unknown after reconnect; please re-snapshot or ask user to confirm",
		}, protocol.NewCodedError(protocol.ErrUncertainSideEffect, "side-effect action outcome unknown after reconnect")
	}

	// Pure read-only actions are safe for exactly ONE backoff retry after reconnect.
	if protocol.IsReadOnlyAction(req.Action) {
		d.mu.Lock()
		backoff := d.readOnlyBackoff
		d.mu.Unlock()
		if backoff > 0 {
			select {
			case <-ctx.Done():
				return DriverResult{CmdID: req.CmdID, ErrorCode: protocol.ErrStopped}, ctx.Err()
			case <-time.After(backoff):
			}
		}
		res2, _, err2 := d.dispatchOnce(ctx, req)
		return res2, err2
	}

	return DriverResult{
		CmdID:     req.CmdID,
		OK:        false,
		ErrorCode: protocol.ErrExtensionDisconnected,
		ErrorMsg:  "extension disconnected during command",
	}, protocol.NewCodedError(protocol.ErrExtensionDisconnected, "extension disconnected")
}

// AbortTask immediately unblocks all in-flight commands for taskID and notifies the extension.
func (d *WebExtensionDriver) AbortTask(_ context.Context, clientID string, taskID string) error {
	d.mu.Lock()
	for id, cmd := range d.inflight {
		if cmd.taskID == taskID {
			select {
			case cmd.resultCh <- DriverResult{
				CmdID:     cmd.cmdID,
				OK:        false,
				ErrorCode: protocol.ErrStopped,
				ErrorMsg:  "task cancelled by user",
			}:
			default:
			}
			delete(d.inflight, id)
		}
	}
	d.mu.Unlock()

	if clientID != "" {
		env, err := protocol.NewEnvelope(protocol.TypeCommandAbort, protocol.CommandAbortPayload{
			TaskID: taskID,
		})
		if err == nil {
			_ = d.registry.SendTo(clientID, env)
		}
	}
	return nil
}

func (d *WebExtensionDriver) dispatchOnce(ctx context.Context, req DriverCommand) (DriverResult, bool, error) {
	ic := &inflightCommand{
		cmdID:            req.CmdID,
		taskID:           req.TaskID,
		clientInstanceID: req.ClientInstanceID,
		action:           req.Action,
		resultCh:         make(chan DriverResult, 1),
		disconnectCh:     make(chan struct{}),
	}

	d.mu.Lock()
	d.inflight[req.CmdID] = ic
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if cur, ok := d.inflight[req.CmdID]; ok && cur == ic {
			delete(d.inflight, req.CmdID)
		}
		d.mu.Unlock()
	}()

	env, err := protocol.NewEnvelope(protocol.TypeCommandExec, protocol.CommandExecPayload{
		CmdID:             req.CmdID,
		TaskID:            req.TaskID,
		TabID:             req.TabID,
		Action:            req.Action,
		Params:            req.Params,
		TimeoutMs:         req.TimeoutMs,
		ApprovedRequestID: req.ApprovedRequestID,
	})
	if err != nil {
		return DriverResult{}, false, err
	}
	if err := d.registry.SendTo(req.ClientInstanceID, env); err != nil {
		var ce *protocol.CodedError
		if errors.As(err, &ce) && ce.Code == protocol.ErrExtensionDisconnected {
			return DriverResult{}, true, err
		}
		return DriverResult{}, false, err
	}

	timer := time.NewTimer(time.Duration(req.TimeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case res := <-ic.resultCh:
		return res, false, nil
	case <-ic.disconnectCh:
		return DriverResult{}, true, protocol.NewCodedError(protocol.ErrExtensionDisconnected, "extension disconnected")
	case <-timer.C:
		return DriverResult{
			CmdID:     req.CmdID,
			OK:        false,
			ErrorCode: protocol.ErrTransportTimeout,
			ErrorMsg:  "command timed out waiting for browser extension",
		}, false, protocol.NewCodedError(protocol.ErrTransportTimeout, "command timeout")
	case <-ctx.Done():
		return DriverResult{
			CmdID:     req.CmdID,
			OK:        false,
			ErrorCode: protocol.ErrStopped,
			ErrorMsg:  "command cancelled",
		}, false, ctx.Err()
	}
}

func (d *WebExtensionDriver) waitForReconnect(ctx context.Context, clientID string) bool {
	d.mu.Lock()
	waitDur := d.reconnectWait
	// Check if client already reconnected before we registered a waiter.
	for _, ci := range d.registry.List() {
		if ci.ClientInstanceID == clientID {
			d.mu.Unlock()
			return true
		}
	}
	ch := make(chan struct{})
	d.reconnectWaiters[clientID] = append(d.reconnectWaiters[clientID], ch)
	d.mu.Unlock()

	timer := time.NewTimer(waitDur)
	defer timer.Stop()

	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (d *WebExtensionDriver) queryExtensionCache(ctx context.Context, clientID, taskID, originalCmdID string) (DriverResult, bool) {
	ic := &inflightCommand{
		cmdID:            originalCmdID,
		taskID:           taskID,
		clientInstanceID: clientID,
		resultCh:         make(chan DriverResult, 1),
		disconnectCh:     make(chan struct{}),
	}

	d.mu.Lock()
	d.inflight[originalCmdID] = ic
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if cur, ok := d.inflight[originalCmdID]; ok && cur == ic {
			delete(d.inflight, originalCmdID)
		}
		d.mu.Unlock()
	}()

	env, err := protocol.NewEnvelope(protocol.TypeCommandQueryCache, protocol.CommandQueryCachePayload{
		CmdID:  originalCmdID,
		TaskID: taskID,
	})
	if err != nil {
		return DriverResult{}, false
	}
	if err := d.registry.SendTo(clientID, env); err != nil {
		return DriverResult{}, false
	}

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()

	select {
	case res := <-ic.resultCh:
		// If extension signals cache miss via UNCERTAIN_SIDE_EFFECT, treat as miss.
		if !res.OK && res.ErrorCode == protocol.ErrUncertainSideEffect {
			return DriverResult{}, false
		}
		return res, true
	case <-timer.C:
		return DriverResult{}, false
	case <-ctx.Done():
		return DriverResult{}, false
	}
}
