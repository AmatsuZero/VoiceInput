package safety

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const (
	DefaultHoldTimeout     = 300 * time.Second // >= 5 minutes (§10.3)
	MaxHoldTimeout         = 600 * time.Second
	DefaultKeepAlivePeriod = 15 * time.Second
)

// EnvelopeSender sends Wire v1 messages to a target browser clientInstanceID.
type EnvelopeSender interface {
	SendTo(clientInstanceID string, env protocol.Envelope) error
}

// ApprovalOutcome carries the user's response from the Way-A confirmation card.
type ApprovalOutcome struct {
	Decision          string // "approve" | "reject" | "takeover"
	ApprovedRequestID string
}

type pendingApproval struct {
	requestID        string
	taskID           string
	clientInstanceID string
	cmdID            string
	ref              int
	domain           string
	action           protocol.BrowserAction
	ch               chan ApprovalOutcome
}

type pendingTakeover struct {
	requestID        string
	taskID           string
	clientInstanceID string
	ch               chan error
}

type approvedGrant struct {
	taskID string
	cmdID  string
	ref    int
	domain string
	action protocol.BrowserAction
}

// Gate manages >=5-minute long-hold confirmations, human takeovers, one-shot approvedRequestId
// binding, MV3 disconnect invalidation, and deterministic <1ms cancellation (§10.3 / §10.4).
type Gate struct {
	sender          EnvelopeSender
	holdTimeout     time.Duration
	keepAlivePeriod time.Duration

	mu               sync.Mutex
	pendingApprovals map[string]*pendingApproval
	pendingTakeovers map[string]*pendingTakeover
	grants           map[string]approvedGrant
}

// NewGate constructs a Safety Gate.
func NewGate(sender EnvelopeSender, holdTimeout, keepAlivePeriod time.Duration) *Gate {
	if holdTimeout <= 0 {
		holdTimeout = DefaultHoldTimeout
	}
	if holdTimeout > MaxHoldTimeout {
		holdTimeout = MaxHoldTimeout
	}
	if keepAlivePeriod <= 0 {
		keepAlivePeriod = DefaultKeepAlivePeriod
	}
	return &Gate{
		sender:           sender,
		holdTimeout:      holdTimeout,
		keepAlivePeriod:  keepAlivePeriod,
		pendingApprovals: make(map[string]*pendingApproval),
		pendingTakeovers: make(map[string]*pendingTakeover),
		grants:           make(map[string]approvedGrant),
	}
}

// RequestApproval suspends the calling MCP tool until user approves, rejects, chooses takeover,
// times out (>=5min default), or task is cancelled.
func (g *Gate) RequestApproval(
	ctx context.Context,
	clientID string,
	req protocol.ApprovalRequestPayload,
	ref int,
	onKeepAlive func(),
) (ApprovalOutcome, error) {
	if req.RequestID == "" {
		req.RequestID = protocol.NewID("apr")
	}
	if req.TimeoutSeconds <= 0 {
		req.TimeoutSeconds = int(g.holdTimeout.Seconds())
	}

	pa := &pendingApproval{
		requestID:        req.RequestID,
		taskID:           req.TaskID,
		clientInstanceID: clientID,
		cmdID:            req.CmdID,
		ref:              ref,
		domain:           req.Domain,
		action:           req.Action,
		ch:               make(chan ApprovalOutcome, 1),
	}

	g.mu.Lock()
	g.pendingApprovals[req.RequestID] = pa
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.pendingApprovals, req.RequestID)
		g.mu.Unlock()
	}()

	env, err := protocol.NewEnvelope(protocol.TypeApprovalRequest, req)
	if err != nil {
		return ApprovalOutcome{}, err
	}
	if err := g.sender.SendTo(clientID, env); err != nil {
		return ApprovalOutcome{}, err
	}

	holdTimer := time.NewTimer(g.holdTimeout)
	defer holdTimer.Stop()
	keepTicker := time.NewTicker(g.keepAlivePeriod)
	defer keepTicker.Stop()

	for {
		select {
		case out := <-pa.ch:
			if out.Decision == "stopped" {
				return ApprovalOutcome{}, protocol.NewCodedError(protocol.ErrStopped, "approval cancelled")
			}
			if out.Decision == "disconnected" {
				return ApprovalOutcome{}, protocol.NewCodedError(protocol.ErrExtensionDisconnected,
					"extension disconnected while awaiting approval; stale requestId invalidated")
			}
			return out, nil
		case <-keepTicker.C:
			if onKeepAlive != nil {
				onKeepAlive()
			}
		case <-holdTimer.C:
			expEnv, _ := protocol.NewEnvelope(protocol.TypeApprovalExpired, protocol.ApprovalExpiredPayload{
				RequestID: req.RequestID,
				TaskID:    req.TaskID,
			})
			_ = g.sender.SendTo(clientID, expEnv)
			return ApprovalOutcome{}, protocol.NewCodedError(protocol.ErrApprovalTimeout,
				"high-risk confirmation timed out; default-denied for safety")
		case <-ctx.Done():
			expEnv, _ := protocol.NewEnvelope(protocol.TypeApprovalExpired, protocol.ApprovalExpiredPayload{
				RequestID: req.RequestID,
				TaskID:    req.TaskID,
			})
			_ = g.sender.SendTo(clientID, expEnv)
			return ApprovalOutcome{}, protocol.NewCodedError(protocol.ErrStopped, "task cancelled while awaiting approval")
		}
	}
}

// HandleApprovalRespond processes an inbound approval.respond from the browser extension.
func (g *Gate) HandleApprovalRespond(resp protocol.ApprovalRespondPayload) bool {
	g.mu.Lock()
	pa, ok := g.pendingApprovals[resp.RequestID]
	if !ok || pa.taskID != resp.TaskID {
		g.mu.Unlock()
		return false
	}
	out := ApprovalOutcome{Decision: resp.Decision}
	if resp.Decision == "approve" {
		out.ApprovedRequestID = resp.RequestID
		g.grants[resp.RequestID] = approvedGrant{
			taskID: pa.taskID,
			cmdID:  pa.cmdID,
			ref:    pa.ref,
			domain: pa.domain,
			action: pa.action,
		}
	}
	delete(g.pendingApprovals, resp.RequestID)
	g.mu.Unlock()

	select {
	case pa.ch <- out:
	default:
	}
	return true
}

// ConsumeApprovedRequestID verifies exact one-shot binding and immediately burns the grant (§10.1).
func (g *Gate) ConsumeApprovedRequestID(requestID, taskID, cmdID string, ref int, domain string, action protocol.BrowserAction) error {
	if requestID == "" {
		return protocol.NewCodedError(protocol.ErrApprovalRequired, "missing approvedRequestId")
	}
	g.mu.Lock()
	grant, ok := g.grants[requestID]
	if ok {
		delete(g.grants, requestID) // One-shot: burned immediately upon first consumption!
	}
	g.mu.Unlock()

	if !ok {
		return protocol.NewCodedError(protocol.ErrApprovalRequired, "approvedRequestId invalid or already consumed")
	}
	if grant.taskID != taskID || grant.cmdID != cmdID || grant.ref != ref || grant.domain != domain || grant.action != action {
		return protocol.NewCodedError(protocol.ErrApprovalRequired,
			fmt.Sprintf("approvedRequestId binding mismatch for action %s on %s", action, domain))
	}
	return nil
}

// RequestTakeover suspends the calling MCP tool until user finishes manual login/captcha/file upload.
func (g *Gate) RequestTakeover(
	ctx context.Context,
	clientID string,
	req protocol.TakeoverRequestPayload,
	onKeepAlive func(),
) error {
	if req.RequestID == "" {
		req.RequestID = protocol.NewID("tko")
	}
	if req.TimeoutSeconds <= 0 {
		req.TimeoutSeconds = int(g.holdTimeout.Seconds())
	}
	pt := &pendingTakeover{
		requestID:        req.RequestID,
		taskID:           req.TaskID,
		clientInstanceID: clientID,
		ch:               make(chan error, 1),
	}

	g.mu.Lock()
	g.pendingTakeovers[req.RequestID] = pt
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.pendingTakeovers, req.RequestID)
		g.mu.Unlock()
	}()

	env, err := protocol.NewEnvelope(protocol.TypeTakeoverRequest, req)
	if err != nil {
		return err
	}
	if err := g.sender.SendTo(clientID, env); err != nil {
		return err
	}

	holdTimer := time.NewTimer(g.holdTimeout)
	defer holdTimer.Stop()
	keepTicker := time.NewTicker(g.keepAlivePeriod)
	defer keepTicker.Stop()

	for {
		select {
		case resErr := <-pt.ch:
			return resErr
		case <-keepTicker.C:
			if onKeepAlive != nil {
				onKeepAlive()
			}
		case <-holdTimer.C:
			return protocol.NewCodedError(protocol.ErrTakeoverTimeout, "human takeover timed out")
		case <-ctx.Done():
			return protocol.NewCodedError(protocol.ErrStopped, "task cancelled during human takeover")
		}
	}
}

// HandleTakeoverResume completes a suspended takeover wait when user clicks "我已完成，继续执行".
func (g *Gate) HandleTakeoverResume(resp protocol.TakeoverResumePayload) bool {
	g.mu.Lock()
	var pt *pendingTakeover
	var key string
	if resp.RequestID != "" {
		if found, ok := g.pendingTakeovers[resp.RequestID]; ok && found.taskID == resp.TaskID {
			pt = found
			key = resp.RequestID
		}
	} else if resp.TaskID != "" {
		for id, cand := range g.pendingTakeovers {
			if cand.taskID == resp.TaskID {
				pt = cand
				key = id
				break
			}
		}
	}
	if pt == nil {
		g.mu.Unlock()
		return false
	}
	delete(g.pendingTakeovers, key)
	g.mu.Unlock()

	select {
	case pt.ch <- nil:
	default:
	}
	return true
}

// InvalidateClientRequests voids all pending requestIds belonging to clientID on MV3 disconnect (§7.4).
func (g *Gate) InvalidateClientRequests(clientID string) {
	g.mu.Lock()
	var approvals []*pendingApproval
	for id, pa := range g.pendingApprovals {
		if pa.clientInstanceID == clientID {
			approvals = append(approvals, pa)
			delete(g.pendingApprovals, id)
		}
	}
	var takeovers []*pendingTakeover
	for id, pt := range g.pendingTakeovers {
		if pt.clientInstanceID == clientID {
			takeovers = append(takeovers, pt)
			delete(g.pendingTakeovers, id)
		}
	}
	g.mu.Unlock()

	for _, pa := range approvals {
		select {
		case pa.ch <- ApprovalOutcome{Decision: "disconnected"}:
		default:
		}
	}
	for _, pt := range takeovers {
		select {
		case pt.ch <- protocol.NewCodedError(protocol.ErrExtensionDisconnected, "extension disconnected during takeover"):
		default:
		}
	}
}

// CancelTask immediately unblocks all approvals/takeovers and clears grants for taskID (<1ms).
func (g *Gate) CancelTask(taskID string) {
	g.mu.Lock()
	var approvals []*pendingApproval
	for id, pa := range g.pendingApprovals {
		if pa.taskID == taskID {
			approvals = append(approvals, pa)
			delete(g.pendingApprovals, id)
		}
	}
	var takeovers []*pendingTakeover
	for id, pt := range g.pendingTakeovers {
		if pt.taskID == taskID {
			takeovers = append(takeovers, pt)
			delete(g.pendingTakeovers, id)
		}
	}
	for id, gr := range g.grants {
		if gr.taskID == taskID {
			delete(g.grants, id)
		}
	}
	g.mu.Unlock()

	for _, pa := range approvals {
		select {
		case pa.ch <- ApprovalOutcome{Decision: "stopped"}:
		default:
		}
	}
	for _, pt := range takeovers {
		select {
		case pt.ch <- protocol.NewCodedError(protocol.ErrStopped, "task cancelled"):
		default:
		}
	}
}

// HasPendingHold reports whether taskID is currently paused waiting on user confirmation or takeover.
func (g *Gate) HasPendingHold(taskID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pa := range g.pendingApprovals {
		if pa.taskID == taskID {
			return true
		}
	}
	for _, pt := range g.pendingTakeovers {
		if pt.taskID == taskID {
			return true
		}
	}
	return false
}
