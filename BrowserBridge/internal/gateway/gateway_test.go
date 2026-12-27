package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func TestPairingLockoutAfterFiveFailures(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	pm, err := NewPairingManager(
		filepath.Join(dir, "paired.json"),
		filepath.Join(dir, "ext.token"),
		filepath.Join(dir, "appgroup"),
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	code, exp, err := pm.EnsureActiveCode()
	if err != nil || len(code) != 6 || exp != 120 {
		t.Fatalf("unexpected pairing code: code=%q exp=%d err=%v", code, exp, err)
	}

	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for i := 1; i <= 4; i++ {
		_, err := pm.ConfirmCode(wrong, "chrome_1", "chrome")
		var ce *protocol.CodedError
		if !errors.As(err, &ce) || ce.Code != protocol.ErrPairingRequired {
			t.Fatalf("attempt %d: expected PAIRING_REQUIRED, got %v", i, err)
		}
	}
	// 5th failure triggers 60s lockout!
	_, err = pm.ConfirmCode(wrong, "chrome_1", "chrome")
	var ce *protocol.CodedError
	if !errors.As(err, &ce) || ce.Code != protocol.ErrPairingLocked {
		t.Fatalf("5th failure expected PAIRING_LOCKED, got %v", err)
	}
	// Locked during cooldown.
	if _, _, err := pm.EnsureActiveCode(); !errors.As(err, &ce) || ce.Code != protocol.ErrPairingLocked {
		t.Fatalf("expected locked during 60s cooldown, got %v", err)
	}

	// After 61s, fresh code succeeds and persists deviceToken.
	now = now.Add(61 * time.Second)
	code2, _, err := pm.EnsureActiveCode()
	if err != nil {
		t.Fatalf("EnsureActiveCode after cooldown: %v", err)
	}
	tok, err := pm.ConfirmCode(code2, "chrome_1", "chrome")
	if err != nil || tok == "" {
		t.Fatalf("ConfirmCode failed: tok=%q err=%v", tok, err)
	}
	if !pm.ValidateDeviceToken("chrome_1", tok) {
		t.Fatalf("expected persisted deviceToken to validate")
	}
}

func TestGatewayRejectsSpoofedOriginAndHostAndSupportsChromePairingAndSafari(t *testing.T) {
	dir := t.TempDir()
	pm, err := NewPairingManager(
		filepath.Join(dir, "paired.json"),
		filepath.Join(dir, "ext.token"),
		filepath.Join(dir, "appgroup"),
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Find a free ephemeral loopback port for isolated parallel test execution.
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()

	srv := NewServer(Options{
		Pairing:      pm,
		PingInterval: 100 * time.Millisecond,
		AckProvider: func() protocol.HelloAckPayload {
			return protocol.HelloAckPayload{
				ProtocolVersion: protocol.VersionV1,
				VoiceAvailable:  true,
				AvailableAgents: []protocol.AgentAvailability{{ID: "claude-code", Status: "ready"}},
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	port, err := srv.Start(ctx, freePort)
	if err != nil {
		t.Fatalf("Start gateway: %v", err)
	}
	defer srv.Close()

	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/ext/v1", port)

	// 1. Web page Origin must be rejected with HTTP 403.
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for web Origin, got resp=%v err=%v", resp, err)
	}

	// 2. DNS-rebinding spoofed Host must be rejected with HTTP 403.
	_, resp2, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Host:       fmt.Sprintf("evil.local:%d", port),
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://abcdef"}},
	})
	if err == nil || resp2 == nil || resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for spoofed Host, got resp=%v err=%v", resp2, err)
	}

	// 3. Unpaired Chrome extension receives pair.challenge -> confirms 6-digit code -> reconnects with deviceToken -> hello.ack!
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://voiceinputdev"}},
	})
	if err != nil {
		t.Fatalf("Chrome WS dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	helloEnv, _ := protocol.NewEnvelope(protocol.TypeHello, protocol.HelloPayload{
		ClientInstanceID: "chrome_profile_1",
		BrowserType:      "chrome",
		ExtensionVersion: "0.1.0",
		Transport:        "websocket",
	})
	helloBytes, _ := helloEnv.Encode()
	if err := conn.Write(ctx, websocket.MessageText, helloBytes); err != nil {
		t.Fatal(err)
	}

	_, msg, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	chEnv, err := protocol.DecodeEnvelope(msg)
	if err != nil || chEnv.Type != protocol.TypePairChallenge {
		t.Fatalf("expected pair.challenge, got %+v err=%v", chEnv, err)
	}

	active, code, _ := pm.CurrentCode()
	if !active || len(code) != 6 {
		t.Fatalf("expected active 6-digit code")
	}

	confirmEnv, _ := protocol.NewEnvelope(protocol.TypePairConfirm, protocol.PairConfirmPayload{
		Code:             code,
		ClientInstanceID: "chrome_profile_1",
		BrowserType:      "chrome",
	})
	confirmBytes, _ := confirmEnv.Encode()
	if err := conn.Write(ctx, websocket.MessageText, confirmBytes); err != nil {
		t.Fatal(err)
	}
	_, msg2, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resEnv, err := protocol.DecodeEnvelope(msg2)
	if err != nil || resEnv.Type != protocol.TypeHelloAck {
		t.Fatalf("expected hello.ack with pairToken after pair.confirm, got %+v err=%v", resEnv, err)
	}
	var pairedAck protocol.HelloAckPayload
	_ = json.Unmarshal(resEnv.Payload, &pairedAck)
	if pairedAck.PairToken == "" {
		t.Fatalf("expected valid pairToken in hello.ack, got %+v", pairedAck)
	}

	// Reconnect on /ws with pairToken -> immediate hello.ack without re-pairing!
	conn2, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://127.0.0.1:%d/ws", port), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}},
	})
	if err != nil {
		t.Fatalf("reconnect /ws failed: %v", err)
	}
	defer conn2.Close(websocket.StatusNormalClosure, "done")
	hello2, _ := protocol.NewEnvelope(protocol.TypeHello, protocol.HelloPayload{
		ClientInstanceID: "chrome_profile_1",
		BrowserType:      "chrome",
		ExtensionVersion: "0.1.0",
		Transport:        "websocket",
		PairToken:        pairedAck.PairToken,
	})
	b2, _ := hello2.Encode()
	if err := conn2.Write(ctx, websocket.MessageText, b2); err != nil {
		t.Fatal(err)
	}
	_, msg3, err := conn2.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ackEnv, err := protocol.DecodeEnvelope(msg3)
	if err != nil || ackEnv.Type != protocol.TypeHelloAck {
		t.Fatalf("expected hello.ack, got %+v err=%v", ackEnv, err)
	}

	// 4. Safari .appex connects with X-VoiceInput-Safari-Token (zero pairing needed!).
	sConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"X-VoiceInput-Safari-Token": []string{pm.SafariToken()}},
	})
	if err != nil {
		t.Fatalf("Safari WS dial failed: %v", err)
	}
	defer sConn.Close(websocket.StatusNormalClosure, "done")

	sHello, _ := protocol.NewEnvelope(protocol.TypeHello, protocol.HelloPayload{
		ClientInstanceID: "safari_main",
		BrowserType:      "safari",
		ExtensionVersion: "0.1.0",
		Transport:        "native_messaging",
	})
	sb, _ := sHello.Encode()
	_ = sConn.Write(ctx, websocket.MessageText, sb)
	_, smsg, err := sConn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sAck, err := protocol.DecodeEnvelope(smsg)
	if err != nil || sAck.Type != protocol.TypeHelloAck {
		t.Fatalf("Safari expected hello.ack, got %+v err=%v", sAck, err)
	}

	if srv.Registry().Count() != 2 {
		t.Fatalf("expected 2 connected browsers (Chrome + Safari), got %d", srv.Registry().Count())
	}

	// 5. Firefox extension connects with moz-extension:// Origin -> completes 6-digit pairing -> 3 browsers online!
	fConn, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://127.0.0.1:%d/ws", port), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"moz-extension://12345678-voiceinput-firefox"}},
	})
	if err != nil {
		t.Fatalf("Firefox WS dial failed: %v", err)
	}
	defer fConn.Close(websocket.StatusNormalClosure, "done")

	fHello, _ := protocol.NewEnvelope(protocol.TypeHello, protocol.HelloPayload{
		ClientInstanceID: "firefox_profile_1",
		BrowserType:      "firefox",
		ExtensionVersion: "0.1.0",
		Transport:        "websocket",
	})
	fb, _ := fHello.Encode()
	if err := fConn.Write(ctx, websocket.MessageText, fb); err != nil {
		t.Fatal(err)
	}
	_, fmsg, err := fConn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fCh, err := protocol.DecodeEnvelope(fmsg)
	if err != nil || fCh.Type != protocol.TypePairChallenge {
		t.Fatalf("Firefox expected pair.challenge, got %+v err=%v", fCh, err)
	}
	var fChPayload protocol.PairChallengePayload
	_ = fCh.DecodePayload(&fChPayload)
	fConfirm, _ := protocol.NewEnvelope(protocol.TypePairConfirm, protocol.PairConfirmPayload{
		Code:             fChPayload.Code,
		ClientInstanceID: "firefox_profile_1",
		BrowserType:      "firefox",
	})
	fcb, _ := fConfirm.Encode()
	if err := fConn.Write(ctx, websocket.MessageText, fcb); err != nil {
		t.Fatal(err)
	}
	_, fmsg2, err := fConn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fAck, err := protocol.DecodeEnvelope(fmsg2)
	if err != nil || fAck.Type != protocol.TypeHelloAck {
		t.Fatalf("Firefox expected hello.ack, got %+v err=%v", fAck, err)
	}

	if srv.Registry().Count() != 3 {
		t.Fatalf("expected 3 connected browsers (Chrome + Safari + Firefox), got %d", srv.Registry().Count())
	}
	for _, b := range []string{"chrome", "safari", "firefox"} {
		ci, ok := srv.Registry().SelectPreferred(b)
		if !ok || ci.BrowserType != b {
			t.Fatalf("SelectPreferred(%q) failed: got %+v ok=%v", b, ci, ok)
		}
	}
}
