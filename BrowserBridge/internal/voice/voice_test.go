package voice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func TestMockVoiceClientStreamAndBusyGuard(t *testing.T) {
	mc := NewMockClient()
	var mu sync.Mutex
	var kinds []string
	done := make(chan struct{})

	err := mc.StartDictation(context.Background(), protocol.VoiceControlPayload{RequestID: "v1"}, func(ev protocol.VoiceTranscriptPayload) {
		mu.Lock()
		kinds = append(kinds, ev.Kind)
		mu.Unlock()
		if ev.Kind == "final" {
			close(done)
		}
	})
	if err != nil {
		t.Fatalf("StartDictation: %v", err)
	}
	// Second concurrent request must get VOICE_BUSY!
	err = mc.StartDictation(context.Background(), protocol.VoiceControlPayload{RequestID: "v2"}, nil)
	var ce *protocol.CodedError
	if !errors.As(err, &ce) || ce.Code != protocol.ErrVoiceBusy {
		t.Fatalf("expected VOICE_BUSY, got %v", err)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mock final transcript")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(kinds) != 4 || kinds[0] != "level" || kinds[3] != "final" {
		t.Fatalf("unexpected mock transcript sequence: %v", kinds)
	}
}

func TestIPCClientLooseCouplingCrashRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test")
	}
	dir, err := os.MkdirTemp("/tmp", "vib-voice-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	sockPath := filepath.Join(dir, "voice.sock")
	tokPath := filepath.Join(dir, "voice.token")
	if err := os.WriteFile(tokPath, []byte("secret-voice-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Simulated VoiceInput main app server that authenticates, streams 1 partial, then crashes!
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			var req voiceRPCMessage
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				continue
			}
			switch req.Method {
			case "voice.auth":
				_ = writeNDJSON(conn, voiceRPCMessage{JSONRPC: "2.0", ID: req.ID, Result: json.RawMessage(`{"ok":true}`)})
			case "voice.start":
				evRaw, _ := json.Marshal(protocol.VoiceTranscriptPayload{
					RequestID: req.ID,
					Kind:      "partial",
					Text:      "帮我打开",
				})
				_ = writeNDJSON(conn, voiceRPCMessage{JSONRPC: "2.0", Method: "voice.event", Params: evRaw})
				time.Sleep(30 * time.Millisecond)
				// Simulate sudden main-app crash!
				_ = conn.Close()
				return
			}
		}
	}()

	cli := NewIPCClient(sockPath, tokPath)
	statusCh := make(chan bool, 4)
	cli.SetStatusCallback(func(avail bool, _ protocol.ErrorCode) {
		statusCh <- avail
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cli.Start(ctx)
	defer cli.Close()

	// Wait for available=true.
	select {
	case avail := <-statusCh:
		if !avail {
			t.Fatal("expected initial voiceAvailable=true")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for voice IPC connect")
	}

	interruptedCh := make(chan protocol.ErrorCode, 1)
	err = cli.StartDictation(ctx, protocol.VoiceControlPayload{RequestID: "v_crash"}, func(ev protocol.VoiceTranscriptPayload) {
		if ev.Kind == "error" {
			interruptedCh <- ev.Code
		}
	})
	if err != nil {
		t.Fatalf("StartDictation: %v", err)
	}

	// Main app crashes -> client MUST emit VOICE_INTERRUPTED and push voiceAvailable=false!
	select {
	case code := <-interruptedCh:
		if code != protocol.ErrVoiceInterrupted {
			t.Fatalf("expected VOICE_INTERRUPTED, got %s", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for VOICE_INTERRUPTED")
	}

	select {
	case avail := <-statusCh:
		if avail {
			t.Fatal("expected voiceAvailable=false after main app disconnect")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for voiceAvailable=false")
	}
}
