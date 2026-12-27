package mcpserver

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

type fakeTransport struct {
	mu     sync.Mutex
	onSend func(env protocol.Envelope)
}

func (f *fakeTransport) Send(env protocol.Envelope) error {
	f.mu.Lock()
	cb := f.onSend
	f.mu.Unlock()
	if cb != nil {
		go cb(env)
	}
	return nil
}

func (f *fakeTransport) Close() error { return nil }

func TestLeaseManager_SingletonConflictAndIdleRelease(t *testing.T) {
	reg := gateway.NewClientRegistry()
	tr := &fakeTransport{}
	reg.Register(protocol.HelloPayload{
		ClientInstanceID: "chrome_1",
		BrowserType:      "chrome",
		Windows:          []protocol.WindowSummary{{WindowID: 1, ActiveTabID: 101, Focused: true}},
	}, tr)

	drv := driver.NewWebExtensionDriver(reg)
	gate := safety.NewGate(reg, 2*time.Second, 20*time.Millisecond)
	mgr := NewLeaseManager(LeaseManagerOptions{
		Registry:           reg,
		Driver:             drv,
		Gate:               gate,
		IdleTimeout:        120 * time.Millisecond,
		ExternalAcceptWait: 1 * time.Second,
	})

	tr.onSend = func(env protocol.Envelope) {
		if env.Type == protocol.TypeTaskExternalRequest {
			var req protocol.TaskExternalRequestPayload
			_ = env.DecodePayload(&req)
			mgr.HandleExternalAccept(protocol.TaskExternalAcceptPayload{
				TaskID:        req.TaskID,
				WindowID:      1,
				AllowedTabIDs: []int{101},
			})
		}
	}

	lease1, err := mgr.StartExternalSession(context.Background(), "conn_1", "Manus", "test goal", "chrome", "")
	if err != nil {
		t.Fatalf("StartExternalSession failed: %v", err)
	}

	// Second concurrent client MUST get TASK_BUSY!
	_, err = mgr.StartExternalSession(context.Background(), "conn_2", "Workbuddy", "another goal", "chrome", "")
	var ce *protocol.CodedError
	if !errors.As(err, &ce) || ce.Code != protocol.ErrTaskBusy {
		t.Fatalf("expected TASK_BUSY for concurrent external client, got %v", err)
	}

	// Wait > IdleTimeout and confirm Lease Release Guarantee #3 automatically freed the lock!
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		if mgr.Active() == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.Active() != nil {
		t.Fatalf("expected external lease %s to auto-release after idle timeout", lease1.TaskID)
	}
}

func TestLeaseManager_IdleTimeoutPausedDuringApprovalHold(t *testing.T) {
	reg := gateway.NewClientRegistry()
	tr := &fakeTransport{}
	reg.Register(protocol.HelloPayload{
		ClientInstanceID: "chrome_1",
		BrowserType:      "chrome",
		Windows:          []protocol.WindowSummary{{WindowID: 1, ActiveTabID: 101, Focused: true}},
	}, tr)

	drv := driver.NewWebExtensionDriver(reg)
	gate := safety.NewGate(reg, 2*time.Second, 20*time.Millisecond)
	mgr := NewLeaseManager(LeaseManagerOptions{
		Registry:           reg,
		Driver:             drv,
		Gate:               gate,
		IdleTimeout:        90 * time.Millisecond,
		ExternalAcceptWait: 1 * time.Second,
	})

	tr.onSend = func(env protocol.Envelope) {
		if env.Type == protocol.TypeTaskExternalRequest {
			var req protocol.TaskExternalRequestPayload
			_ = env.DecodePayload(&req)
			mgr.HandleExternalAccept(protocol.TaskExternalAcceptPayload{
				TaskID:        req.TaskID,
				WindowID:      1,
				AllowedTabIDs: []int{101},
			})
		}
	}

	lease, err := mgr.StartExternalSession(context.Background(), "conn_1", "Doubao", "pay test", "chrome", "")
	if err != nil {
		t.Fatal(err)
	}

	// Start a long-hold approval that lasts longer than IdleTimeout (180ms > 90ms).
	doneCh := make(chan error, 1)
	go func() {
		_, aerr := gate.RequestApproval(lease.Ctx, "chrome_1", protocol.ApprovalRequestPayload{
			TaskID: lease.TaskID,
			CmdID:  "cmd_1",
			TabID:  101,
			Action: protocol.ActionClick,
			Domain: "example.com",
		}, 40, nil)
		doneCh <- aerr
	}()

	time.Sleep(180 * time.Millisecond)
	if mgr.Active() == nil {
		t.Fatalf("FORBIDDEN: idle reaper killed active external lease while user was reviewing Way-A approval card!")
	}

	// StopActiveTask immediately releases lease and cancels pending approval (<10ms).
	startStop := time.Now()
	mgr.StopActiveTask(lease.TaskID, "stopped_by_user")
	<-doneCh
	if elapsed := time.Since(startStop); elapsed > 100*time.Millisecond {
		t.Fatalf("StopActiveTask too slow: %v", elapsed)
	}
	if mgr.Active() != nil {
		t.Fatalf("expected nil active lease after StopActiveTask")
	}
}
