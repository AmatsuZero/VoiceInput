package gateway

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// ReadNativeFrame reads a Chrome Native Messaging 4-byte little-endian length-prefixed JSON frame,
// strictly rejecting payloads larger than protocol.MaxMessageBytes (800 KB).
func ReadNativeFrame(r io.Reader) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint32(lenBuf[:])
	if size == 0 {
		return nil, protocol.NewCodedError(protocol.ErrInvalidMessage, "empty native messaging frame")
	}
	if int(size) > protocol.MaxMessageBytes {
		return nil, protocol.NewCodedError(protocol.ErrPayloadTooLarge,
			fmt.Sprintf("native messaging frame size %d exceeds %d byte ceiling", size, protocol.MaxMessageBytes))
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// WriteNativeFrame writes a Chrome Native Messaging 4-byte little-endian length-prefixed JSON frame,
// strictly rejecting payloads larger than protocol.MaxMessageBytes (800 KB).
func WriteNativeFrame(w io.Writer, payload []byte) error {
	if len(payload) > protocol.MaxMessageBytes {
		return protocol.NewCodedError(protocol.ErrPayloadTooLarge,
			fmt.Sprintf("outbound native messaging frame size %d exceeds %d byte ceiling", len(payload), protocol.MaxMessageBytes))
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}
