package driver

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

type fakeClientTransport struct {
	mu     sync.Mutex
	onSend func(env protocol.Envelope) error
	sent   []protocol.Envelope
	closed bool
}

func (f *fakeClientTransport) Send(env protocol.Envelope) error {
	f.mu.Lock()
	f.sent = append(f.sent, env)
	cb := f.onSend
	f.mu.Unlock()
	if cb != nil {
		return cb(env)
	}
	return nil
}

func (f *fakeClientTransport) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeClientTransport) Sent() []protocol.Envelope {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]protocol.Envelope, len(f.sent))
	copy(out, f.sent)
	return out
}

func TestWebExtensionDriverSideEffectNeverReplaysWithNewCmdID(t *testing.T) {
	reg := gateway.NewClientRegistry()
	drv := NewWebExtensionDriver(reg)
	drv.SetTimings(2*time.Second, 10*time.Millisecond)
	reg.SetLifecycleHooks(
		func(info gateway.ClientInfo, _ protocol.HelloPayload) {
			drv.NotifyClientConnected(info.ClientInstanceID)
		},
		func(clientID string) {
			drv.NotifyClientDisconnected(clientID)
		},
	)

	var seenExecCmdID string
	var seenQueryCmdID string
	var execCount int

	tr1 := &fakeClientTransport{}
	tr1.onSend = func(env protocol.Envelope) error {
		if env.Type == protocol.TypeCommandExec {
			var p protocol.CommandExecPayload
			_ = env.DecodePayload(&p)
			seenExecCmdID = p.CmdID
			execCount++
			// Simulate MV3 Service Worker dropping mid-click!
			go func() {
				time.Sleep(15 * time.Millisecond)
				reg.Unregister("chrome_1", tr1)
			}()
		}
		return nil
	}

	reg.Register(protocol.HelloPayload{ClientInstanceID: "chrome_1", BrowserType: "chrome"}, tr1)

	// Reconnect with a fresh transport that responds to command.query_cache with cached result.
	tr2 := &fakeClientTransport{}
	tr2.onSend = func(env protocol.Envelope) error {
		if env.Type == protocol.TypeCommandExec {
			execCount++
			t.Errorf("FORBIDDEN: side-effect action must NEVER be re-executed after reconnect!")
		}
		if env.Type == protocol.TypeCommandQueryCache {
			var q protocol.CommandQueryCachePayload
			_ = env.DecodePayload(&q)
			seenQueryCmdID = q.CmdID
			go drv.HandleCommandResult(protocol.CommandResultPayload{
				CmdID:  q.CmdID,
				TaskID: q.TaskID,
				OK:     true,
				Data:   json.RawMessage(`{"clicked":true,"fromCache":true}`),
			})
		}
		return nil
	}

	go func() {
		time.Sleep(60 * time.Millisecond)
		reg.Register(protocol.HelloPayload{ClientInstanceID: "chrome_1", BrowserType: "chrome"}, tr2)
	}()

	res, err := drv.Execute(context.Background(), DriverCommand{
		TaskID:           "task_1",
		ClientInstanceID: "chrome_1",
		TabID:            10,
		Action:           protocol.ActionClick,
		Params:           json.RawMessage(`{"ref":12}`),
		TimeoutMs:        3000,
	})
	if err != nil || !res.OK {
		t.Fatalf("expected cached side-effect result, got res=%+v err=%v", res, err)
	}
	if execCount != 1 {
		t.Fatalf("expected exactly 1 command.exec, got %d", execCount)
	}
	if seenExecCmdID == "" || seenQueryCmdID != seenExecCmdID {
		t.Fatalf("expected query_cache with EXACT original cmdId=%s, got %s", seenExecCmdID, seenQueryCmdID)
	}
}

func TestWebExtensionDriverSideEffectCacheMissReturnsUncertain(t *testing.T) {
	reg := gateway.NewClientRegistry()
	drv := NewWebExtensionDriver(reg)
	drv.SetTimings(2*time.Second, 10*time.Millisecond)
	reg.SetLifecycleHooks(
		func(info gateway.ClientInfo, _ protocol.HelloPayload) {
			drv.NotifyClientConnected(info.ClientInstanceID)
		},
		func(clientID string) { drv.NotifyClientDisconnected(clientID) },
	)

	tr1 := &fakeClientTransport{}
	tr1.onSend = func(env protocol.Envelope) error {
		go func() {
			time.Sleep(10 * time.Millisecond)
			reg.Unregister("chrome_1", tr1)
		}()
		return nil
	}
	reg.Register(protocol.HelloPayload{ClientInstanceID: "chrome_1", BrowserType: "chrome"}, tr1)

	tr2 := &fakeClientTransport{}
	tr2.onSend = func(env protocol.Envelope) error {
		if env.Type == protocol.TypeCommandQueryCache {
			var q protocol.CommandQueryCachePayload
			_ = env.DecodePayload(&q)
			go drv.HandleCommandResult(protocol.CommandResultPayload{
				CmdID:     q.CmdID,
				TaskID:    q.TaskID,
				OK:        false,
				ErrorCode: protocol.ErrUncertainSideEffect,
			})
		}
		return nil
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		reg.Register(protocol.HelloPayload{ClientInstanceID: "chrome_1", BrowserType: "chrome"}, tr2)
	}()

	res, err := drv.Execute(context.Background(), DriverCommand{
		TaskID:           "task_2",
		ClientInstanceID: "chrome_1",
		TabID:            10,
		Action:           protocol.ActionType,
		Params:           json.RawMessage(`{"ref":12,"text":"hello"}`),
		TimeoutMs:        3000,
	})
	var ce *protocol.CodedError
	if !errors.As(err, &ce) || ce.Code != protocol.ErrUncertainSideEffect || res.ErrorCode != protocol.ErrUncertainSideEffect {
		t.Fatalf("expected UNCERTAIN_SIDE_EFFECT on cache miss, got res=%+v err=%v", res, err)
	}
}

func TestWebExtensionDriverReadOnlyRetriesOnceAfterReconnect(t *testing.T) {
	reg := gateway.NewClientRegistry()
	drv := NewWebExtensionDriver(reg)
	drv.SetTimings(2*time.Second, 10*time.Millisecond)
	reg.SetLifecycleHooks(
		func(info gateway.ClientInfo, _ protocol.HelloPayload) {
			drv.NotifyClientConnected(info.ClientInstanceID)
		},
		func(clientID string) { drv.NotifyClientDisconnected(clientID) },
	)

	tr1 := &fakeClientTransport{}
	tr1.onSend = func(env protocol.Envelope) error {
		go func() {
			time.Sleep(10 * time.Millisecond)
			reg.Unregister("chrome_1", tr1)
		}()
		return nil
	}
	reg.Register(protocol.HelloPayload{ClientInstanceID: "chrome_1", BrowserType: "chrome"}, tr1)

	tr2 := &fakeClientTransport{}
	tr2.onSend = func(env protocol.Envelope) error {
		if env.Type == protocol.TypeCommandExec {
			var p protocol.CommandExecPayload
			_ = env.DecodePayload(&p)
			go drv.HandleCommandResult(protocol.CommandResultPayload{
				CmdID:  p.CmdID,
				TaskID: p.TaskID,
				OK:     true,
				Data:   json.RawMessage(`{"snapshotId":"snap_1","url":"https://www.douyin.com"}`),
			})
		}
		return nil
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		reg.Register(protocol.HelloPayload{ClientInstanceID: "chrome_1", BrowserType: "chrome"}, tr2)
	}()

	res, err := drv.Execute(context.Background(), DriverCommand{
		TaskID:           "task_3",
		ClientInstanceID: "chrome_1",
		TabID:            10,
		Action:           protocol.ActionSnapshot,
		TimeoutMs:        3000,
	})
	if err != nil || !res.OK {
		t.Fatalf("expected readonly snapshot retry to succeed, got res=%+v err=%v", res, err)
	}
}
