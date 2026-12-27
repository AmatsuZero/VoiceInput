package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEnvelopeRoundTripAndSizeLimit(t *testing.T) {
	env, err := NewEnvelope(TypeHelloAck, HelloAckPayload{
		ProtocolVersion: VersionV1,
		DaemonVersion:   "0.1.0",
		VoiceAvailable:  true,
		AvailableAgents: []AgentAvailability{
			{ID: "claude-code", Status: "ready", Version: "2.1.352"},
		},
	})
	if err != nil {
		t.Fatalf("NewEnvelope failed: %v", err)
	}
	raw, err := env.Encode()
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	decoded, err := DecodeEnvelope(raw)
	if err != nil {
		t.Fatalf("DecodeEnvelope failed: %v", err)
	}
	var ack HelloAckPayload
	if err := decoded.DecodePayload(&ack); err != nil {
		t.Fatalf("DecodePayload failed: %v", err)
	}
	if !ack.VoiceAvailable || len(ack.AvailableAgents) != 1 {
		t.Fatalf("unexpected ack: %+v", ack)
	}

	// Enforce strict 800 KB ceiling.
	oversized, err := NewEnvelope(TypeCommandResult, map[string]string{
		"blob": strings.Repeat("a", MaxMessageBytes),
	})
	if err != nil {
		t.Fatalf("NewEnvelope oversized failed: %v", err)
	}
	_, err = oversized.Encode()
	var ce *CodedError
	if !errors.As(err, &ce) || ce.Code != ErrPayloadTooLarge {
		t.Fatalf("expected PAYLOAD_TOO_LARGE, got %v", err)
	}
}

func TestChunkSplitAndReassembly(t *testing.T) {
	bigObj := map[string]string{
		"cmdId":  NewID("cmd"),
		"image":  strings.Repeat("0123456789abcdef", 60*1024), // ~960 KB JSON > 800 KB
	}
	full, err := json.Marshal(bigObj)
	if err != nil {
		t.Fatal(err)
	}
	chunks, err := SplitToChunks(TypeCommandResult, full, 300*1024)
	if err != nil {
		t.Fatalf("SplitToChunks failed: %v", err)
	}
	if len(chunks) < 3 {
		t.Fatalf("expected >=3 chunks, got %d", len(chunks))
	}
	assembler := NewChunkAssembler(30*time.Second, time.Now)
	var finalEnv Envelope
	var done bool
	for idx, ch := range chunks {
		encoded, err := ch.Encode()
		if err != nil {
			t.Fatalf("chunk %d exceeds 800KB limit: %v", idx, err)
		}
		if len(encoded) > MaxMessageBytes {
			t.Fatalf("chunk %d size %d > %d", idx, len(encoded), MaxMessageBytes)
		}
		in, err := DecodeEnvelope(encoded)
		if err != nil {
			t.Fatalf("decode chunk %d: %v", idx, err)
		}
		finalEnv, done, err = assembler.Feed(in)
		if err != nil {
			t.Fatalf("feed chunk %d: %v", idx, err)
		}
		if idx < len(chunks)-1 && done {
			t.Fatalf("assembled prematurely at chunk %d", idx)
		}
	}
	if !done {
		t.Fatalf("expected reassembly completion")
	}
	if !bytes.Equal(bytes.TrimSpace(finalEnv.Payload), bytes.TrimSpace(full)) {
		t.Fatalf("reassembled payload mismatch")
	}
}

func TestActionClassifications(t *testing.T) {
	if !IsValidAction(ActionClick) || IsValidAction("eval_js") {
		t.Fatalf("action allowlist check failed")
	}
	if !IsReadOnlyAction(ActionSnapshot) || IsReadOnlyAction(ActionClick) {
		t.Fatalf("readonly check failed")
	}
	if !IsSideEffectAction(ActionClick) || !IsSideEffectAction(ActionType) || IsSideEffectAction(ActionScroll) {
		t.Fatalf("side-effect classification failed")
	}
}
