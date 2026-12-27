package voice

import (
	"context"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// MockClient simulates VoiceInput's real-time level/partial/polishing/final dictation stream
// when running `voiceinput-bridge daemon --mock-voice` without the in-development main app (§9).
type MockClient struct {
	mu             sync.Mutex
	activeReqID    string
	cancelActive   context.CancelFunc
	onStatusChange func(available bool, reason protocol.ErrorCode)
	FinalText      string
}

// NewMockClient creates a MockClient with a realistic default Chinese browser task utterance.
func NewMockClient() *MockClient {
	return &MockClient{
		FinalText: "帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下",
	}
}

func (m *MockClient) Start(_ context.Context)                                            {}
func (m *MockClient) Close() error                                                       { return nil }
func (m *MockClient) Available() bool                                                    { return true }
func (m *MockClient) SetStatusCallback(fn func(available bool, reason protocol.ErrorCode)) { m.onStatusChange = fn }

func (m *MockClient) StartDictation(ctx context.Context, req protocol.VoiceControlPayload, onEvent func(protocol.VoiceTranscriptPayload)) error {
	if req.RequestID == "" {
		req.RequestID = protocol.NewID("voice")
	}
	m.mu.Lock()
	if m.activeReqID != "" {
		m.mu.Unlock()
		return protocol.NewCodedError(protocol.ErrVoiceBusy, "mock microphone busy")
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.activeReqID = req.RequestID
	m.cancelActive = cancel
	finalText := m.FinalText
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			if m.activeReqID == req.RequestID {
				m.activeReqID = ""
				m.cancelActive = nil
			}
			m.mu.Unlock()
		}()

		steps := []struct {
			delay time.Duration
			ev    protocol.VoiceTranscriptPayload
		}{
			{15 * time.Millisecond, protocol.VoiceTranscriptPayload{RequestID: req.RequestID, Kind: "level", RmsDb: -18.5, NormalizedLevel: 0.62}},
			{25 * time.Millisecond, protocol.VoiceTranscriptPayload{RequestID: req.RequestID, Kind: "partial", Text: "帮我打开抖音，找到 MrBeast"}},
			{25 * time.Millisecond, protocol.VoiceTranscriptPayload{RequestID: req.RequestID, Kind: "polishing", RawText: finalText}},
			{25 * time.Millisecond, protocol.VoiceTranscriptPayload{RequestID: req.RequestID, Kind: "final", Text: finalText, RawText: finalText, DurationMs: 1200}},
		}
		for _, st := range steps {
			select {
			case <-runCtx.Done():
				return
			case <-time.After(st.delay):
				if onEvent != nil {
					onEvent(st.ev)
				}
			}
		}
	}()
	return nil
}

func (m *MockClient) StopDictation(_ string) error {
	return nil
}

func (m *MockClient) CancelDictation(requestID string) error {
	m.mu.Lock()
	if m.activeReqID == requestID || requestID == "" {
		if m.cancelActive != nil {
			m.cancelActive()
		}
		m.activeReqID = ""
		m.cancelActive = nil
	}
	m.mu.Unlock()
	return nil
}
