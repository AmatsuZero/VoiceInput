package voice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// Provider abstracts local VoiceInput dictation (real IPC client or standalone MockVoiceClient).
type Provider interface {
	Start(ctx context.Context)
	Close() error
	Available() bool
	SetStatusCallback(fn func(available bool, reason protocol.ErrorCode))
	StartDictation(ctx context.Context, req protocol.VoiceControlPayload, onEvent func(protocol.VoiceTranscriptPayload)) error
	StopDictation(requestID string) error
	CancelDictation(requestID string) error
}

type voiceRPCMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *voiceRPCError  `json:"error,omitempty"`
}

type voiceRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// IPCClient connects to VoiceInput main app's reserved voice.sock / Named Pipe with rotating 0600 voice.token (§9).
// Strictly loose-coupled (§4.3): if VoiceInput is offline or crashes, daemon and browser tasks keep running undisturbed.
type IPCClient struct {
	socketPath string
	tokenPath  string

	mu              sync.Mutex
	conn            net.Conn
	available       bool
	activeReqID     string
	activeOnEvent   func(protocol.VoiceTranscriptPayload)
	onStatusChange  func(available bool, reason protocol.ErrorCode)
	cancel          context.CancelFunc
	closed          bool
}

// NewIPCClient creates a loose-coupled VoiceInput IPC client.
func NewIPCClient(socketPath, tokenPath string) *IPCClient {
	return &IPCClient{
		socketPath: socketPath,
		tokenPath:  tokenPath,
	}
}

func (c *IPCClient) SetStatusCallback(fn func(available bool, reason protocol.ErrorCode)) {
	c.mu.Lock()
	c.onStatusChange = fn
	c.mu.Unlock()
}

func (c *IPCClient) Available() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.available
}

// Start launches the non-blocking background monitor with bounded reconnect backoff (2s -> 5s -> 10s).
func (c *IPCClient) Start(ctx context.Context) {
	loopCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()

	go c.runLoop(loopCtx)
}

func (c *IPCClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	cancel := c.cancel
	conn := c.conn
	c.conn = nil
	c.available = false
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (c *IPCClient) runLoop(ctx context.Context) {
	backoffs := []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}
	attempt := 0

	for {
		if ctx.Err() != nil {
			return
		}
		if err := c.connectAndServe(ctx); err != nil {
			// VoiceInput main app offline or exited; stay alive without affecting text browser tasks.
			c.handleDisconnect()
			wait := backoffs[attempt]
			if attempt < len(backoffs)-1 {
				attempt++
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		} else {
			attempt = 0
		}
	}
}

func (c *IPCClient) connectAndServe(ctx context.Context) error {
	tokenBytes, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(tokenBytes))
	if token == "" {
		return errors.New("empty voice.token")
	}

	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := control.DialRaw(dialCtx, c.socketPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	// Authenticate using rotating 0600 voice.token.
	authParams, _ := json.Marshal(map[string]string{"token": token})
	if err := writeNDJSON(conn, voiceRPCMessage{
		JSONRPC: "2.0",
		ID:      "auth",
		Method:  "voice.auth",
		Params:  authParams,
	}); err != nil {
		return err
	}

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
		return errors.New("voice auth eof")
	}
	var authResp voiceRPCMessage
	if err := json.Unmarshal(sc.Bytes(), &authResp); err != nil || authResp.Error != nil {
		return errors.New("voice auth rejected")
	}

	c.mu.Lock()
	c.conn = conn
	wasAvail := c.available
	c.available = true
	cb := c.onStatusChange
	c.mu.Unlock()

	if !wasAvail && cb != nil {
		cb(true, "")
	}

	for sc.Scan() {
		var msg voiceRPCMessage
		if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Method == "voice.event" && len(msg.Params) > 0 {
			var ev protocol.VoiceTranscriptPayload
			if err := json.Unmarshal(msg.Params, &ev); err == nil {
				c.dispatchTranscript(ev)
			}
		}
	}
	return errors.New("voice IPC disconnected")
}

func (c *IPCClient) handleDisconnect() {
	c.mu.Lock()
	wasAvail := c.available
	c.available = false
	c.conn = nil
	reqID := c.activeReqID
	onEv := c.activeOnEvent
	c.activeReqID = ""
	c.activeOnEvent = nil
	statusCb := c.onStatusChange
	c.mu.Unlock()

	if reqID != "" && onEv != nil {
		onEv(protocol.VoiceTranscriptPayload{
			RequestID: reqID,
			Kind:      "error",
			Code:      protocol.ErrVoiceInterrupted,
			Message:   "VoiceInput 语音服务已断开，请先打字输入或重新打开 VoiceInput 客户端。",
		})
	}
	if wasAvail && statusCb != nil {
		statusCb(false, protocol.ErrVoiceUnavailable)
	}
}

func (c *IPCClient) dispatchTranscript(ev protocol.VoiceTranscriptPayload) {
	c.mu.Lock()
	onEv := c.activeOnEvent
	if ev.Kind == "final" || ev.Kind == "error" {
		if ev.RequestID == "" || ev.RequestID == c.activeReqID {
			c.activeReqID = ""
			c.activeOnEvent = nil
		}
	}
	c.mu.Unlock()

	if onEv != nil {
		onEv(ev)
	}
}

func (c *IPCClient) StartDictation(_ context.Context, req protocol.VoiceControlPayload, onEvent func(protocol.VoiceTranscriptPayload)) error {
	if req.RequestID == "" {
		req.RequestID = protocol.NewID("voice")
	}
	c.mu.Lock()
	if !c.available || c.conn == nil {
		c.mu.Unlock()
		return protocol.NewCodedError(protocol.ErrVoiceUnavailable,
			"VoiceInput 主客户端未运行，暂不可使用语音输入，请直接打字或启动 VoiceInput。")
	}
	if c.activeReqID != "" {
		c.mu.Unlock()
		return protocol.NewCodedError(protocol.ErrVoiceBusy,
			"当前已有另一窗口正在语音录入，请等待结束。")
	}
	conn := c.conn
	c.activeReqID = req.RequestID
	c.activeOnEvent = onEvent
	c.mu.Unlock()

	params, _ := json.Marshal(req)
	if err := writeNDJSON(conn, voiceRPCMessage{
		JSONRPC: "2.0",
		ID:      req.RequestID,
		Method:  "voice.start",
		Params:  params,
	}); err != nil {
		c.handleDisconnect()
		return protocol.NewCodedError(protocol.ErrVoiceUnavailable, err.Error())
	}
	return nil
}

func (c *IPCClient) StopDictation(requestID string) error {
	c.mu.Lock()
	conn := c.conn
	if requestID == "" {
		requestID = c.activeReqID
	}
	c.mu.Unlock()
	if conn == nil {
		return nil
	}
	params, _ := json.Marshal(map[string]string{"requestId": requestID})
	return writeNDJSON(conn, voiceRPCMessage{
		JSONRPC: "2.0",
		ID:      "stop_" + requestID,
		Method:  "voice.stop",
		Params:  params,
	})
}

func (c *IPCClient) CancelDictation(requestID string) error {
	c.mu.Lock()
	conn := c.conn
	if requestID == "" {
		requestID = c.activeReqID
	}
	if c.activeReqID == requestID {
		c.activeReqID = ""
		c.activeOnEvent = nil
	}
	c.mu.Unlock()
	if conn == nil {
		return nil
	}
	params, _ := json.Marshal(map[string]string{"requestId": requestID})
	return writeNDJSON(conn, voiceRPCMessage{
		JSONRPC: "2.0",
		ID:      "cancel_" + requestID,
		Method:  "voice.cancel",
		Params:  params,
	})
}

func writeNDJSON(conn net.Conn, msg voiceRPCMessage) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = conn.Write(append(b, '\n'))
	return err
}
