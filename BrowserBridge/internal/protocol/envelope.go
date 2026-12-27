package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	VersionV1 = "1.0"
	// MaxMessageBytes enforces the 800 KB safety ceiling below Chrome Native Messaging's 1 MB hard limit.
	MaxMessageBytes = 800 * 1024
	// MaxChunkCount caps chunk fan-out to prevent memory abuse.
	MaxChunkCount = 64
	// MaxReassembledBytes caps total reassembled payload size (8 MB).
	MaxReassembledBytes = 8 * 1024 * 1024
)

// MessageType identifies every valid Wire Protocol v1.0 message kind.
type MessageType string

const (
	TypeHello               MessageType = "hello"
	TypeHelloAck            MessageType = "hello.ack"
	TypePairChallenge       MessageType = "pair.challenge"
	TypePairConfirm         MessageType = "pair.confirm"
	TypePing                MessageType = "ping"
	TypePong                MessageType = "pong"
	TypeServiceStatus       MessageType = "service.status"
	TypeTaskStart           MessageType = "task.start"
	TypeTaskExternalRequest MessageType = "task.external_request"
	TypeTaskExternalAccept  MessageType = "task.external_accept"
	TypeTaskExternalReject  MessageType = "task.external_reject"
	TypeTaskCancel          MessageType = "task.cancel"
	TypeTaskResume          MessageType = "task.resume"
	TypeTaskDiscard         MessageType = "task.discard"
	TypeTaskScopeUpdate     MessageType = "task.scope_update"
	TypeTaskEvent           MessageType = "task.event"
	TypeCommandExec         MessageType = "command.exec"
	TypeCommandResult       MessageType = "command.result"
	TypeCommandAbort        MessageType = "command.abort"
	TypeCommandQueryCache   MessageType = "command.query_cache"
	TypeApprovalRequest     MessageType = "approval.request"
	TypeApprovalRespond     MessageType = "approval.respond"
	TypeApprovalExpired     MessageType = "approval.expired"
	TypeTakeoverRequest     MessageType = "takeover.request"
	TypeTakeoverResume      MessageType = "takeover.resume"
	TypeVoiceStart          MessageType = "voice.start"
	TypeVoiceStop           MessageType = "voice.stop"
	TypeVoiceCancel         MessageType = "voice.cancel"
	TypeVoiceTranscript     MessageType = "voice.transcript"
	TypeVoiceStatus         MessageType = "voice.status"
)

var validMessageTypes = map[MessageType]struct{}{
	TypeHello:               {},
	TypeHelloAck:            {},
	TypePairChallenge:       {},
	TypePairConfirm:         {},
	TypePing:                {},
	TypePong:                {},
	TypeServiceStatus:       {},
	TypeTaskStart:           {},
	TypeTaskExternalRequest: {},
	TypeTaskExternalAccept:  {},
	TypeTaskExternalReject:  {},
	TypeTaskCancel:          {},
	TypeTaskResume:          {},
	TypeTaskDiscard:         {},
	TypeTaskScopeUpdate:     {},
	TypeTaskEvent:           {},
	TypeCommandExec:         {},
	TypeCommandResult:       {},
	TypeCommandAbort:        {},
	TypeCommandQueryCache:   {},
	TypeApprovalRequest:     {},
	TypeApprovalRespond:     {},
	TypeApprovalExpired:     {},
	TypeTakeoverRequest:     {},
	TypeTakeoverResume:      {},
	TypeVoiceStart:          {},
	TypeVoiceStop:           {},
	TypeVoiceCancel:         {},
	TypeVoiceTranscript:     {},
	TypeVoiceStatus:         {},
}

// ChunkHeader enables standard reassembly for oversized payloads (e.g., high-DPI screenshots >750 KB).
type ChunkHeader struct {
	ChunkGroupID string `json:"chunkGroupId"`
	ChunkIndex   int    `json:"chunkIndex"`
	ChunkTotal   int    `json:"chunkTotal"`
}

// Envelope is the canonical Wire Protocol v1.0 JSON frame.
type Envelope struct {
	ProtocolVersion string          `json:"protocolVersion"`
	MsgID           string          `json:"msgId"`
	Timestamp       int64           `json:"timestamp"`
	Type            MessageType     `json:"type"`
	Payload         json.RawMessage `json:"payload"`
	Chunk           *ChunkHeader    `json:"chunk,omitempty"`
}

// NewID generates a monotonically ordered UUIDv7 identifier with an optional prefix.
func NewID(prefix string) string {
	id, err := uuid.NewV7()
	if err != nil {
		id = uuid.New()
	}
	if prefix == "" {
		return id.String()
	}
	return prefix + "_" + id.String()
}

// NewEnvelope marshals payload into a validated Wire v1.0 Envelope.
func NewEnvelope(msgType MessageType, payload any) (Envelope, error) {
	if _, ok := validMessageTypes[msgType]; !ok {
		return Envelope{}, NewCodedError(ErrInvalidMessage, fmt.Sprintf("unsupported message type %q", msgType))
	}
	var raw json.RawMessage
	if payload == nil {
		raw = json.RawMessage(`{}`)
	} else {
		b, err := json.Marshal(payload)
		if err != nil {
			return Envelope{}, fmt.Errorf("marshal payload for %s: %w", msgType, err)
		}
		if len(b) == 0 || b[0] != '{' {
			return Envelope{}, NewCodedError(ErrInvalidMessage, "payload must serialize to a JSON object")
		}
		raw = b
	}
	return Envelope{
		ProtocolVersion: VersionV1,
		MsgID:           NewID("msg"),
		Timestamp:       time.Now().UnixMilli(),
		Type:            msgType,
		Payload:         raw,
	}, nil
}

// Encode validates and marshals the envelope, enforcing the strict <=800 KB ceiling.
func (e Envelope) Encode() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("marshal envelope: %w", err)
	}
	if len(b) > MaxMessageBytes {
		return nil, NewCodedError(ErrPayloadTooLarge,
			fmt.Sprintf("serialized envelope size %d exceeds %d byte ceiling", len(b), MaxMessageBytes))
	}
	return b, nil
}

// DecodeEnvelope parses and validates a Wire v1.0 frame, enforcing the <=800 KB ceiling.
func DecodeEnvelope(raw []byte) (Envelope, error) {
	if len(raw) > MaxMessageBytes {
		return Envelope{}, NewCodedError(ErrPayloadTooLarge,
			fmt.Sprintf("inbound envelope size %d exceeds %d byte ceiling", len(raw), MaxMessageBytes))
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Envelope{}, NewCodedError(ErrInvalidMessage, fmt.Sprintf("invalid JSON envelope: %v", err))
	}
	if err := env.Validate(); err != nil {
		return Envelope{}, err
	}
	return env, nil
}

// Validate checks required Wire v1.0 fields.
func (e Envelope) Validate() error {
	if e.ProtocolVersion != VersionV1 {
		return NewCodedError(ErrInvalidMessage, fmt.Sprintf("unsupported protocolVersion %q", e.ProtocolVersion))
	}
	if e.MsgID == "" || len(e.MsgID) > 128 {
		return NewCodedError(ErrInvalidMessage, "msgId must be 1..128 chars")
	}
	if e.Timestamp < 0 {
		return NewCodedError(ErrInvalidMessage, "timestamp must be non-negative")
	}
	if _, ok := validMessageTypes[e.Type]; !ok {
		return NewCodedError(ErrInvalidMessage, fmt.Sprintf("unknown message type %q", e.Type))
	}
	trimmed := bytes.TrimSpace(e.Payload)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return NewCodedError(ErrInvalidMessage, "payload must be a JSON object")
	}
	if e.Chunk != nil {
		if e.Chunk.ChunkGroupID == "" {
			return NewCodedError(ErrInvalidMessage, "chunkGroupId is required")
		}
		if e.Chunk.ChunkTotal < 1 || e.Chunk.ChunkTotal > MaxChunkCount {
			return NewCodedError(ErrInvalidMessage, fmt.Sprintf("chunkTotal %d out of bounds", e.Chunk.ChunkTotal))
		}
		if e.Chunk.ChunkIndex < 0 || e.Chunk.ChunkIndex >= e.Chunk.ChunkTotal {
			return NewCodedError(ErrInvalidMessage, fmt.Sprintf("chunkIndex %d out of bounds", e.Chunk.ChunkIndex))
		}
	}
	return nil
}

// DecodePayload unmarshals the envelope's payload into dst.
func (e Envelope) DecodePayload(dst any) error {
	if err := json.Unmarshal(e.Payload, dst); err != nil {
		return NewCodedError(ErrInvalidMessage, fmt.Sprintf("decode %s payload: %v", e.Type, err))
	}
	return nil
}

// ChunkPayload wraps one base64 slice of an oversized payload.
type ChunkPayload struct {
	DataBase64 string `json:"dataBase64"`
}

// SplitToChunks splits a serialized JSON payload into <= maxChunkBytes envelopes sharing a chunkGroupId.
func SplitToChunks(msgType MessageType, fullPayload []byte, rawChunkSize int) ([]Envelope, error) {
	if rawChunkSize <= 0 || rawChunkSize > 500*1024 {
		rawChunkSize = 500 * 1024 // ~667 KB in base64, comfortably <= 800 KB envelope
	}
	if len(fullPayload) > MaxReassembledBytes {
		return nil, NewCodedError(ErrPayloadTooLarge, "payload exceeds max reassembled limit")
	}
	groupID := NewID("chk")
	total := (len(fullPayload) + rawChunkSize - 1) / rawChunkSize
	if total == 0 {
		total = 1
	}
	if total > MaxChunkCount {
		return nil, NewCodedError(ErrPayloadTooLarge, fmt.Sprintf("requires %d chunks, max is %d", total, MaxChunkCount))
	}
	out := make([]Envelope, 0, total)
	for i := 0; i < total; i++ {
		start := i * rawChunkSize
		end := start + rawChunkSize
		if end > len(fullPayload) {
			end = len(fullPayload)
		}
		env, err := NewEnvelope(msgType, ChunkPayload{
			DataBase64: base64.StdEncoding.EncodeToString(fullPayload[start:end]),
		})
		if err != nil {
			return nil, err
		}
		env.Chunk = &ChunkHeader{
			ChunkGroupID: groupID,
			ChunkIndex:   i,
			ChunkTotal:   total,
		}
		out = append(out, env)
	}
	return out, nil
}

type chunkGroup struct {
	msgType   MessageType
	total     int
	parts     map[int][]byte
	totalSize int
	createdAt time.Time
}

// ChunkAssembler reassembles chunked Wire v1.0 frames with TTL eviction and size caps.
type ChunkAssembler struct {
	mu     sync.Mutex
	groups map[string]*chunkGroup
	ttl    time.Duration
	now    func() time.Time
}

// NewChunkAssembler constructs a bounded ChunkAssembler.
func NewChunkAssembler(ttl time.Duration, now func() time.Time) *ChunkAssembler {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	if now == nil {
		now = time.Now
	}
	return &ChunkAssembler{
		groups: make(map[string]*chunkGroup),
		ttl:    ttl,
		now:    now,
	}
}

// Feed ingests an envelope. For non-chunked envelopes, it returns (env, true, nil).
// For chunked envelopes, it returns (assembled, true, nil) once all parts arrive, or (zero, false, nil) while waiting.
func (a *ChunkAssembler) Feed(env Envelope) (Envelope, bool, error) {
	if env.Chunk == nil {
		return env, true, nil
	}
	var part ChunkPayload
	if err := env.DecodePayload(&part); err != nil {
		return Envelope{}, false, err
	}
	decoded, err := base64.StdEncoding.DecodeString(part.DataBase64)
	if err != nil {
		return Envelope{}, false, NewCodedError(ErrInvalidMessage, "invalid chunk base64 data")
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.now()
	for id, g := range a.groups {
		if now.Sub(g.createdAt) > a.ttl {
			delete(a.groups, id)
		}
	}

	ch := env.Chunk
	g, ok := a.groups[ch.ChunkGroupID]
	if !ok {
		g = &chunkGroup{
			msgType:   env.Type,
			total:     ch.ChunkTotal,
			parts:     make(map[int][]byte, ch.ChunkTotal),
			createdAt: now,
		}
		a.groups[ch.ChunkGroupID] = g
	}
	if g.total != ch.ChunkTotal || g.msgType != env.Type {
		delete(a.groups, ch.ChunkGroupID)
		return Envelope{}, false, NewCodedError(ErrInvalidMessage, "inconsistent chunk metadata")
	}
	if _, exists := g.parts[ch.ChunkIndex]; !exists {
		if g.totalSize+len(decoded) > MaxReassembledBytes {
			delete(a.groups, ch.ChunkGroupID)
			return Envelope{}, false, NewCodedError(ErrPayloadTooLarge, "reassembled payload exceeds max limit")
		}
		g.parts[ch.ChunkIndex] = decoded
		g.totalSize += len(decoded)
	}

	if len(g.parts) < g.total {
		return Envelope{}, false, nil
	}

	buf := make([]byte, 0, g.totalSize)
	for i := 0; i < g.total; i++ {
		buf = append(buf, g.parts[i]...)
	}
	delete(a.groups, ch.ChunkGroupID)

	assembled := Envelope{
		ProtocolVersion: env.ProtocolVersion,
		MsgID:           env.MsgID,
		Timestamp:       env.Timestamp,
		Type:            env.Type,
		Payload:         json.RawMessage(buf),
	}
	if err := assembled.Validate(); err != nil {
		return Envelope{}, false, err
	}
	return assembled, true, nil
}
