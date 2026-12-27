package gateway

import (
	"fmt"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// ClientTransport abstracts an authenticated outbound channel to a connected browser extension.
type ClientTransport interface {
	Send(env protocol.Envelope) error
	Close() error
}

// ClientInfo holds live metadata for one connected browser extension instance.
type ClientInfo struct {
	ClientInstanceID string                   `json:"clientInstanceId"`
	BrowserType      string                   `json:"browserType"` // "chrome" | "safari"
	ExtensionVersion string                   `json:"extensionVersion"`
	Transport        string                   `json:"transport"` // "native_messaging" | "websocket"
	Windows          []protocol.WindowSummary `json:"windows"`
	ConnectedAt      int64                    `json:"connectedAt"`
	LastPongAt       int64                    `json:"lastPongAt"`
}

type clientEntry struct {
	info      ClientInfo
	transport ClientTransport
}

// ClientRegistry tracks all online Chrome/Safari extension connections converging on the sole daemon.
type ClientRegistry struct {
	mu           sync.RWMutex
	clients      map[string]*clientEntry
	onConnect    func(info ClientInfo, hello protocol.HelloPayload)
	onDisconnect func(clientInstanceID string)
}

// NewClientRegistry constructs a ClientRegistry.
func NewClientRegistry() *ClientRegistry {
	return &ClientRegistry{
		clients: make(map[string]*clientEntry),
	}
}

// SetLifecycleHooks registers callbacks invoked on client connect / disconnect for MV3 reconciliation.
func (r *ClientRegistry) SetLifecycleHooks(
	onConnect func(info ClientInfo, hello protocol.HelloPayload),
	onDisconnect func(clientInstanceID string),
) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onConnect = onConnect
	r.onDisconnect = onDisconnect
}

// Register adds or replaces an extension connection for clientInstanceID.
func (r *ClientRegistry) Register(hello protocol.HelloPayload, tr ClientTransport) ClientInfo {
	now := time.Now().UnixMilli()
	info := ClientInfo{
		ClientInstanceID: hello.ClientInstanceID,
		BrowserType:      hello.BrowserType,
		ExtensionVersion: hello.ExtensionVersion,
		Transport:        hello.Transport,
		Windows:          hello.Windows,
		ConnectedAt:      now,
		LastPongAt:       now,
	}

	r.mu.Lock()
	old := r.clients[hello.ClientInstanceID]
	r.clients[hello.ClientInstanceID] = &clientEntry{info: info, transport: tr}
	cb := r.onConnect
	r.mu.Unlock()

	if old != nil && old.transport != tr {
		_ = old.transport.Close()
	}
	if cb != nil {
		cb(info, hello)
	}
	return info
}

// Unregister removes the client only if tr matches the currently registered transport.
func (r *ClientRegistry) Unregister(clientInstanceID string, tr ClientTransport) {
	r.mu.Lock()
	cur, ok := r.clients[clientInstanceID]
	removed := false
	if ok && (tr == nil || cur.transport == tr) {
		delete(r.clients, clientInstanceID)
		removed = true
	}
	cb := r.onDisconnect
	r.mu.Unlock()

	if removed && cb != nil {
		cb(clientInstanceID)
	}
}

// TouchPong updates the client's last heartbeat timestamp.
func (r *ClientRegistry) TouchPong(clientInstanceID string) {
	r.mu.Lock()
	if cur, ok := r.clients[clientInstanceID]; ok {
		cur.info.LastPongAt = time.Now().UnixMilli()
	}
	r.mu.Unlock()
}

// Get returns ClientInfo for a specific connected clientInstanceID.
func (r *ClientRegistry) Get(clientInstanceID string) (ClientInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.clients[clientInstanceID]
	if !ok {
		return ClientInfo{}, false
	}
	return entry.info, true
}

// Count returns the number of connected browser extension instances.
func (r *ClientRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.clients)
}

// List returns a snapshot of all connected browser clients.
func (r *ClientRegistry) List() []ClientInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ClientInfo, 0, len(r.clients))
	for _, e := range r.clients {
		out = append(out, e.info)
	}
	return out
}

// SelectPreferred picks an online client matching preferredBrowser ("chrome"|"safari"|"firefox"),
// or falls back to the most recently focused/connected client when preferredBrowser is empty.
func (r *ClientRegistry) SelectPreferred(preferredBrowser string) (ClientInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best *ClientInfo
	for _, e := range r.clients {
		if preferredBrowser != "" && e.info.BrowserType != preferredBrowser {
			continue
		}
		if best == nil || e.info.LastPongAt > best.LastPongAt {
			cp := e.info
			best = &cp
		}
	}
	if best == nil {
		return ClientInfo{}, false
	}
	return *best, true
}

// SendTo dispatches an envelope to one specific clientInstanceID.
func (r *ClientRegistry) SendTo(clientInstanceID string, env protocol.Envelope) error {
	r.mu.RLock()
	entry, ok := r.clients[clientInstanceID]
	r.mu.RUnlock()
	if !ok {
		return protocol.NewCodedError(protocol.ErrExtensionDisconnected,
			fmt.Sprintf("browser client %q is disconnected", clientInstanceID))
	}
	return entry.transport.Send(env)
}

// Broadcast sends an envelope to all currently connected browser extension instances.
func (r *ClientRegistry) Broadcast(env protocol.Envelope) {
	r.mu.RLock()
	targets := make([]ClientTransport, 0, len(r.clients))
	for _, e := range r.clients {
		targets = append(targets, e.transport)
	}
	r.mu.RUnlock()

	for _, tr := range targets {
		_ = tr.Send(env)
	}
}
