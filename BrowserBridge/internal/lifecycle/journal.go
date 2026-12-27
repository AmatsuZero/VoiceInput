package lifecycle

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

// TaskJournalEntry stores strictly redacted task checkpoint metadata (design §4.5).
// Prompts, transcripts, DOM contents, form inputs, and screenshots are NEVER stored here.
type TaskJournalEntry struct {
	TaskID                string `json:"taskId"`
	SessionID             string `json:"sessionId"`
	Origin                string `json:"origin"` // "sidepanel" | "external_mcp"
	ExternalClientName    string `json:"externalClientName,omitempty"`
	AgentID               string `json:"agentId,omitempty"`
	AgentSessionID        string `json:"agentSessionId,omitempty"`
	AgentPGID             int    `json:"agentPgid,omitempty"`
	AgentStartTime        int64  `json:"agentStartTime,omitempty"`
	ClientInstanceID      string `json:"clientInstanceId"`
	BrowserType           string `json:"browserType,omitempty"`
	WindowID              int    `json:"windowId"`
	AllowedTabIDs         []int  `json:"allowedTabIds"`
	PendingSideEffectCmd  string `json:"pendingSideEffectCmdId,omitempty"`
	State                 string `json:"state"` // "running" | "awaiting_approval" | "awaiting_takeover" | "interrupted"
	UpdatedAt             int64  `json:"updatedAt"`
}

// JournalStore atomically manages 0600 active-task-journal.json.
type JournalStore struct {
	path string
	now  func() time.Time
}

// NewJournalStore creates a JournalStore at path.
func NewJournalStore(path string, now func() time.Time) *JournalStore {
	if now == nil {
		now = time.Now
	}
	return &JournalStore{path: path, now: now}
}

// Save atomically persists the redacted checkpoint entry.
func (j *JournalStore) Save(entry TaskJournalEntry) error {
	entry.UpdatedAt = j.now().Unix()
	if entry.AllowedTabIDs == nil {
		entry.AllowedTabIDs = []int{}
	}
	b, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(j.path, append(b, '\n'))
}

// Load reads active-task-journal.json. Returns (nil, nil) if no active checkpoint exists.
func (j *JournalStore) Load() (*TaskJournalEntry, error) {
	b, err := os.ReadFile(j.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var entry TaskJournalEntry
	if err := json.Unmarshal(b, &entry); err != nil {
		return nil, err
	}
	return &entry, nil
}

// Clear removes active-task-journal.json after normal completion, cancellation, or user discard.
func (j *JournalStore) Clear() error {
	err := os.Remove(j.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// RecoverOrphan inspects a leftover checkpoint after daemon restart, kills any verified
// orphan Agent process group (matching pgid + startTime to prevent PID reuse), and marks
// the entry as "interrupted" so the extension receives task.event(interrupted) on reconnect.
func (j *JournalStore) RecoverOrphan() (*TaskJournalEntry, bool, error) {
	entry, err := j.Load()
	if err != nil || entry == nil {
		return nil, false, err
	}
	killed := false
	if entry.AgentPGID > 0 {
		killed = KillOrphanProcessGroup(entry.AgentPGID, entry.AgentStartTime)
		entry.AgentPGID = 0
		entry.AgentStartTime = 0
	}
	entry.State = "interrupted"
	if err := j.Save(*entry); err != nil {
		return entry, killed, err
	}
	return entry, killed, nil
}
