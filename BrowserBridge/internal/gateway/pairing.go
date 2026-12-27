package gateway

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const (
	PairingCodeTTL          = 120 * time.Second
	PairingMaxFailedAttempt = 5
	PairingLockoutDuration  = 60 * time.Second
)

// PairedClientRecord is persisted to 0600 paired-clients.json.
type PairedClientRecord struct {
	ClientInstanceID string `json:"clientInstanceId"`
	BrowserType      string `json:"browserType"`
	DeviceToken      string `json:"deviceToken"`
	PairedAt         int64  `json:"pairedAt"`
}

// SafariRuntimeDiscovery is written to App Group container for sandboxed Safari .appex.
type SafariRuntimeDiscovery struct {
	WSPort          int    `json:"wsPort"`
	SafariToken     string `json:"safariToken"`
	ProtocolVersion string `json:"protocolVersion"`
	PID             int    `json:"pid"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// PairingManager manages Chrome WS 6-digit pairing, Safari per-boot token rotation,
// and external HTTP MCP client bearer token persistence.
type PairingManager struct {
	mu                sync.Mutex
	pairedPath        string
	externalTokenPath string
	appGroupDir       string
	now               func() time.Time

	clients       map[string]PairedClientRecord
	safariToken   string
	externalToken string

	activeCode      string
	codeExpiresAt   time.Time
	failedAttempts  int
	lockedUntil     time.Time
}

// NewPairingManager loads persisted pairings and generates a fresh per-boot Safari token.
func NewPairingManager(pairedPath, externalTokenPath, appGroupDir string, now func() time.Time) (*PairingManager, error) {
	if now == nil {
		now = time.Now
	}
	safariTok, err := randomHexToken(32)
	if err != nil {
		return nil, err
	}
	pm := &PairingManager{
		pairedPath:        pairedPath,
		externalTokenPath: externalTokenPath,
		appGroupDir:       appGroupDir,
		now:               now,
		clients:           make(map[string]PairedClientRecord),
		safariToken:       safariTok,
	}
	if err := pm.loadPairedClients(); err != nil {
		return nil, err
	}
	if err := pm.loadOrCreateExternalToken(); err != nil {
		return nil, err
	}
	return pm, nil
}

// SafariToken returns the current per-boot 256-bit Safari App Group token.
func (pm *PairingManager) SafariToken() string {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return pm.safariToken
}

// ValidateSafariToken checks a Safari .appex token in constant time.
func (pm *PairingManager) ValidateSafariToken(candidate string) bool {
	pm.mu.Lock()
	expected := pm.safariToken
	pm.mu.Unlock()
	if candidate == "" || len(candidate) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
}

// PublishSafariRuntime atomically writes safari-runtime.json inside the App Group directory if configured.
func (pm *PairingManager) PublishSafariRuntime(wsPort int) error {
	pm.mu.Lock()
	dir := pm.appGroupDir
	tok := pm.safariToken
	nowUnix := pm.now().Unix()
	pm.mu.Unlock()

	if dir == "" {
		return nil
	}
	rec := SafariRuntimeDiscovery{
		WSPort:          wsPort,
		SafariToken:     tok,
		ProtocolVersion: config.ProtocolVersion,
		PID:             os.Getpid(),
		UpdatedAt:       nowUnix,
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(filepath.Join(dir, "safari-runtime.json"), append(b, '\n'))
}

// ExternalMCPToken returns the persistent rotatable Bearer token for external HTTP MCP clients.
func (pm *PairingManager) ExternalMCPToken() string {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return pm.externalToken
}

// ValidateExternalMCPToken checks an external HTTP MCP Bearer token in constant time.
func (pm *PairingManager) ValidateExternalMCPToken(candidate string) bool {
	pm.mu.Lock()
	expected := pm.externalToken
	pm.mu.Unlock()
	if candidate == "" || len(candidate) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
}

// ValidateDeviceToken verifies a Chrome WS client's persisted deviceToken.
func (pm *PairingManager) ValidateDeviceToken(clientInstanceID, token string) bool {
	if clientInstanceID == "" || token == "" {
		return false
	}
	pm.mu.Lock()
	rec, ok := pm.clients[clientInstanceID]
	pm.mu.Unlock()
	if !ok || len(rec.DeviceToken) != len(token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(rec.DeviceToken), []byte(token)) == 1
}

// EnsureActiveCode returns an unexpired 6-digit pairing code or generates a fresh one.
func (pm *PairingManager) EnsureActiveCode() (string, int, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	now := pm.now()
	if now.Before(pm.lockedUntil) {
		rem := int(pm.lockedUntil.Sub(now).Seconds())
		if rem < 1 {
			rem = 1
		}
		return "", rem, protocol.NewCodedError(protocol.ErrPairingLocked,
			fmt.Sprintf("pairing locked for %ds due to too many failed attempts", rem))
	}

	if pm.activeCode == "" || !now.Before(pm.codeExpiresAt) {
		code, err := randomSixDigitCode()
		if err != nil {
			return "", 0, err
		}
		pm.activeCode = code
		pm.codeExpiresAt = now.Add(PairingCodeTTL)
		pm.failedAttempts = 0
	}
	rem := int(pm.codeExpiresAt.Sub(now).Seconds())
	if rem < 1 {
		rem = 1
	}
	return pm.activeCode, rem, nil
}

// CurrentCode returns the currently active pairing code (for VoiceInput tray / settings display).
func (pm *PairingManager) CurrentCode() (active bool, code string, expiresIn int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := pm.now()
	if pm.activeCode == "" || !now.Before(pm.codeExpiresAt) {
		return false, "", 0
	}
	rem := int(pm.codeExpiresAt.Sub(now).Seconds())
	if rem < 1 {
		rem = 1
	}
	return true, pm.activeCode, rem
}

// ConfirmCode validates the 6-digit pairing code; locks for 60s on the 5th consecutive failure.
func (pm *PairingManager) ConfirmCode(code, clientInstanceID, browserType string) (string, error) {
	if clientInstanceID == "" {
		return "", protocol.NewCodedError(protocol.ErrInvalidMessage, "clientInstanceId is required")
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()

	now := pm.now()
	if now.Before(pm.lockedUntil) {
		return "", protocol.NewCodedError(protocol.ErrPairingLocked, "pairing temporarily locked after 5 failed attempts")
	}
	if pm.activeCode == "" || !now.Before(pm.codeExpiresAt) {
		return "", protocol.NewCodedError(protocol.ErrPairingRequired, "pairing code expired; request a new challenge")
	}
	if len(code) != len(pm.activeCode) || subtle.ConstantTimeCompare([]byte(code), []byte(pm.activeCode)) != 1 {
		pm.failedAttempts++
		if pm.failedAttempts >= PairingMaxFailedAttempt {
			pm.lockedUntil = now.Add(PairingLockoutDuration)
			pm.activeCode = ""
			pm.failedAttempts = 0
			return "", protocol.NewCodedError(protocol.ErrPairingLocked, "pairing locked for 60s after 5 failed attempts")
		}
		return "", protocol.NewCodedError(protocol.ErrPairingRequired,
			fmt.Sprintf("invalid pairing code (%d/%d attempts)", pm.failedAttempts, PairingMaxFailedAttempt))
	}

	tok, err := randomHexToken(32)
	if err != nil {
		return "", err
	}
	if browserType == "" {
		browserType = "chrome"
	}
	pm.clients[clientInstanceID] = PairedClientRecord{
		ClientInstanceID: clientInstanceID,
		BrowserType:      browserType,
		DeviceToken:      tok,
		PairedAt:         now.Unix(),
	}
	pm.activeCode = ""
	pm.failedAttempts = 0

	if err := pm.savePairedClientsLocked(); err != nil {
		return "", err
	}
	return tok, nil
}

// ResetPairings wipes all persisted Chrome WS device tokens.
func (pm *PairingManager) ResetPairings() error {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.clients = make(map[string]PairedClientRecord)
	pm.activeCode = ""
	pm.failedAttempts = 0
	pm.lockedUntil = time.Time{}
	return pm.savePairedClientsLocked()
}

func (pm *PairingManager) loadPairedClients() error {
	if pm.pairedPath == "" {
		return nil
	}
	b, err := os.ReadFile(pm.pairedPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var list []PairedClientRecord
	if err := json.Unmarshal(b, &list); err != nil {
		return nil
	}
	for _, rec := range list {
		if rec.ClientInstanceID != "" && rec.DeviceToken != "" {
			pm.clients[rec.ClientInstanceID] = rec
		}
	}
	return nil
}

func (pm *PairingManager) savePairedClientsLocked() error {
	if pm.pairedPath == "" {
		return nil
	}
	list := make([]PairedClientRecord, 0, len(pm.clients))
	for _, rec := range pm.clients {
		list = append(list, rec)
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(pm.pairedPath, append(b, '\n'))
}

func (pm *PairingManager) loadOrCreateExternalToken() error {
	if pm.externalTokenPath != "" {
		if b, err := os.ReadFile(pm.externalTokenPath); err == nil {
			tok := string(b)
			if len(tok) >= 32 {
				pm.externalToken = trimSpaceString(tok)
				return nil
			}
		}
	}
	tok, err := randomHexToken(32)
	if err != nil {
		return err
	}
	pm.externalToken = tok
	if pm.externalTokenPath != "" {
		return config.AtomicWriteFile(pm.externalTokenPath, []byte(tok+"\n"))
	}
	return nil
}

func trimSpaceString(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

func randomHexToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func randomSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
