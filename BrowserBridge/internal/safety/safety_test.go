package safety

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

type stubSender struct {
	mu   sync.Mutex
	sent []protocol.Envelope
	hook func(env protocol.Envelope)
}

func (s *stubSender) SendTo(_ string, env protocol.Envelope) error {
	s.mu.Lock()
	s.sent = append(s.sent, env)
	h := s.hook
	s.mu.Unlock()
	if h != nil {
		h(env)
	}
	return nil
}

func TestTaskScopeAndSchemeEnforcement(t *testing.T) {
	scope := NewTaskScope([]int{101})
	if id, err := scope.ResolveTab(0); err != nil || id != 101 {
		t.Fatalf("expected active tab 101, got %d err=%v", id, err)
	}
	if _, err := scope.ResolveTab(999); err == nil {
		t.Fatalf("expected TAB_OUT_OF_SCOPE for tab 999")
	}
	// User's pre-existing tab 101 cannot be closed by agent!
	if err := scope.CheckCloseTab(101); err == nil {
		t.Fatalf("expected refusal to close user pre-existing tab 101")
	}
	scope.AddOpenedTab(202)
	if err := scope.CheckCloseTab(202); err != nil {
		t.Fatalf("expected agent-opened tab 202 to be closable, got %v", err)
	}
	for _, bad := range []string{"file:///etc/passwd", "chrome://settings", "javascript:alert(1)", "about:blank"} {
		if _, err := CheckNavigateURL(bad); err == nil {
			t.Fatalf("expected scheme %q to be blocked", bad)
		}
	}
	if host, err := CheckNavigateURL("https://www.douyin.com/search/mrbeast"); err != nil || host != "www.douyin.com" {
		t.Fatalf("expected valid https host, got %q err=%v", host, err)
	}
}

func TestRiskEngineDualLayerClassification(t *testing.T) {
	eng, err := NewRiskEngine("")
	if err != nil {
		t.Fatal(err)
	}

	// Normal video link click => low risk
	d1 := eng.Evaluate(protocol.ActionClick, &RefMeta{Ref: 31, Tag: "a", Text: "100人挑战荒岛生存 播放 2.3亿"}, false, "", "打开视频查看播放量")
	if d1.Level != RiskLow {
		t.Fatalf("expected low risk for video click, got %+v", d1)
	}

	// Payment button => high risk (Layer 1)
	d2 := eng.Evaluate(protocol.ActionClick, &RefMeta{Ref: 40, Tag: "button", Text: "确认支付下单", IsSubmit: true}, false, "", "点击按钮")
	if d2.Level != RiskHigh {
		t.Fatalf("expected high risk for submit/pay button, got %+v", d2)
	}

	// Generic button with high-risk Agent intent => high risk (Layer 2)
	d3 := eng.Evaluate(protocol.ActionClick, &RefMeta{Ref: 41, Tag: "div", Text: "OK"}, false, "", "confirm and delete all items")
	if d3.Level != RiskHigh {
		t.Fatalf("expected Layer-2 intent catch for delete, got %+v", d3)
	}

	// File upload => takeover
	d4 := eng.Evaluate(protocol.ActionClick, &RefMeta{Ref: 42, Tag: "input", IsFileInput: true}, false, "", "upload file")
	if d4.Level != RiskTakeover {
		t.Fatalf("expected takeover for file input, got %+v", d4)
	}
}

func TestSafetyGateOneShotGrantKeepAliveAndDisconnectInvalidation(t *testing.T) {
	sender := &stubSender{}
	gate := NewGate(sender, 2*time.Second, 25*time.Millisecond)

	var keepAlives atomic.Int32
	sender.hook = func(env protocol.Envelope) {
		if env.Type == protocol.TypeApprovalRequest {
			var req protocol.ApprovalRequestPayload
			_ = env.DecodePayload(&req)
			go func() {
				time.Sleep(80 * time.Millisecond)
				gate.HandleApprovalRespond(protocol.ApprovalRespondPayload{
					RequestID: req.RequestID,
					TaskID:    req.TaskID,
					Decision:  "approve",
				})
			}()
		}
	}

	out, err := gate.RequestApproval(context.Background(), "chrome_1", protocol.ApprovalRequestPayload{
		TaskID: "task_1",
		CmdID:  "cmd_1",
		TabID:  101,
		Action: protocol.ActionClick,
		Domain: "www.feishu.cn",
	}, 40, func() {
		keepAlives.Add(1)
	})
	if err != nil || out.Decision != "approve" || out.ApprovedRequestID == "" {
		t.Fatalf("expected approved outcome, got out=%+v err=%v", out, err)
	}
	if keepAlives.Load() < 2 {
		t.Fatalf("expected keepalive ticks during hold, got %d", keepAlives.Load())
	}

	// First consumption succeeds; second replay MUST fail!
	if err := gate.ConsumeApprovedRequestID(out.ApprovedRequestID, "task_1", "cmd_1", 40, "www.feishu.cn", protocol.ActionClick); err != nil {
		t.Fatalf("first consume failed: %v", err)
	}
	if err := gate.ConsumeApprovedRequestID(out.ApprovedRequestID, "task_1", "cmd_1", 40, "www.feishu.cn", protocol.ActionClick); err == nil {
		t.Fatalf("FORBIDDEN: one-shot approvedRequestId must not be reusable!")
	}

	// Disconnect during pending approval must invalidate stale requestId!
	sender.hook = func(env protocol.Envelope) {
		if env.Type == protocol.TypeApprovalRequest {
			go func() {
				time.Sleep(20 * time.Millisecond)
				gate.InvalidateClientRequests("chrome_1")
			}()
		}
	}
	_, err = gate.RequestApproval(context.Background(), "chrome_1", protocol.ApprovalRequestPayload{
		TaskID: "task_1",
		CmdID:  "cmd_2",
		TabID:  101,
		Action: protocol.ActionClick,
		Domain: "www.feishu.cn",
	}, 40, nil)
	var ce *protocol.CodedError
	if !errors.As(err, &ce) || ce.Code != protocol.ErrExtensionDisconnected {
		t.Fatalf("expected EXTENSION_DISCONNECTED on disconnect invalidation, got %v", err)
	}
}
