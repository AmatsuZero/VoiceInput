package safety

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const MaxCompactSnapshotChars = 12000 // ~3,500 tokens ceiling (§6.3)

// RefMeta holds deterministic DOM risk attributes kept strictly in daemon memory (not echoed raw to LLM).
type RefMeta struct {
	Ref            int    `json:"ref"`
	Tag            string `json:"tag"`
	Role           string `json:"role,omitempty"`
	InputType      string `json:"inputType,omitempty"`
	AriaLabel      string `json:"ariaLabel,omitempty"`
	Text           string `json:"text,omitempty"`
	Value          string `json:"value,omitempty"`
	Selected       bool   `json:"selected,omitempty"`
	InForm         bool   `json:"inForm,omitempty"`
	FormAction     string `json:"formAction,omitempty"`
	IsSubmit       bool   `json:"isSubmit,omitempty"`
	IsPassword     bool   `json:"isPassword,omitempty"`
	IsFileInput    bool   `json:"isFileInput,omitempty"`
	InChatComposer bool   `json:"inChatComposer,omitempty"`
}

// SnapshotSignals flags authentication walls or captchas detected by the extension DOM engine.
type SnapshotSignals struct {
	LoginWall bool `json:"loginWall"`
	Captcha   bool `json:"captcha"`
}

// SnapshotData is the structured result returned by the extension's snapshot atomic action.
type SnapshotData struct {
	SnapshotID  string          `json:"snapshotId"`
	Generation  int             `json:"generation,omitempty"`
	URL         string          `json:"url"`
	Title       string          `json:"title"`
	ScrollPct   int             `json:"scrollPct"`
	Signals     SnapshotSignals `json:"signals"`
	Elements    []RefMeta       `json:"elements"`
	Compact     string          `json:"compactText,omitempty"`
	TextExcerpt string          `json:"textExcerpt,omitempty"`
}

type storedSnapshot struct {
	snapshotID string
	tabID      int
	url        string
	domain     string
	signals    SnapshotSignals
	refs       map[int]RefMeta
}

// SnapshotStore holds only the latest snapshot metadata per tab strictly in memory (§4.4 / §6.3).
type SnapshotStore struct {
	mu    sync.RWMutex
	byTab map[int]*storedSnapshot
}

// NewSnapshotStore creates an in-memory SnapshotStore.
func NewSnapshotStore() *SnapshotStore {
	return &SnapshotStore{
		byTab: make(map[int]*storedSnapshot),
	}
}

// Save replaces the previous snapshot for tabID and returns the compact LLM text view.
func (s *SnapshotStore) Save(tabID int, data SnapshotData) string {
	if data.SnapshotID == "" && data.Generation > 0 {
		data.SnapshotID = fmt.Sprintf("gen_%d", data.Generation)
	}
	domain := ""
	if u, err := url.Parse(data.URL); err == nil {
		domain = u.Hostname()
	}
	refs := make(map[int]RefMeta, len(data.Elements))
	for _, el := range data.Elements {
		refs[el.Ref] = el
	}
	s.mu.Lock()
	s.byTab[tabID] = &storedSnapshot{
		snapshotID: data.SnapshotID,
		tabID:      tabID,
		url:        data.URL,
		domain:     domain,
		signals:    data.Signals,
		refs:       refs,
	}
	s.mu.Unlock()

	return FormatCompactSnapshot(data)
}

// Lookup verifies snapshotID matches the latest snapshot for tabID and returns RefMeta + domain.
// Returns STALE_REF when snapshotID is outdated or ref does not exist (§6.3).
func (s *SnapshotStore) Lookup(tabID int, snapshotID string, ref int) (RefMeta, string, error) {
	s.mu.RLock()
	cur, ok := s.byTab[tabID]
	s.mu.RUnlock()
	if !ok || cur.snapshotID == "" || (snapshotID != "" && cur.snapshotID != snapshotID) {
		return RefMeta{}, "", protocol.NewCodedError(protocol.ErrStaleRef,
			"snapshot_id is stale or missing; call browser_snapshot again before interacting")
	}
	meta, exists := cur.refs[ref]
	if !exists {
		return RefMeta{}, cur.domain, protocol.NewCodedError(protocol.ErrStaleRef,
			fmt.Sprintf("ref %d not found in snapshot %s; call browser_snapshot again", ref, cur.snapshotID))
	}
	return meta, cur.domain, nil
}

// LatestDomain returns the last known hostname for tabID (empty if no snapshot yet).
func (s *SnapshotStore) LatestDomain(tabID int) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if cur, ok := s.byTab[tabID]; ok {
		return cur.domain
	}
	return ""
}

// Clear drops all in-memory snapshot metadata (called on task end / Stop).
func (s *SnapshotStore) Clear() {
	s.mu.Lock()
	s.byTab = make(map[int]*storedSnapshot)
	s.mu.Unlock()
}

// FormatCompactSnapshot formats a high-signal-to-noise LLM text view capped at MaxCompactSnapshotChars.
func FormatCompactSnapshot(data SnapshotData) string {
	if data.Compact != "" {
		if len(data.Compact) <= MaxCompactSnapshotChars {
			return data.Compact
		}
		return data.Compact[:MaxCompactSnapshotChars-64] + "\n...[truncated; use browser_scroll to inspect more elements]"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Page] snapshot_id=%s url=%s title=%q scroll=%d%%\n",
		data.SnapshotID, data.URL, data.Title, data.ScrollPct)
	fmt.Fprintf(&b, "[Signals] loginWall=%v captcha=%v\n",
		data.Signals.LoginWall, data.Signals.Captcha)
	b.WriteString("[Elements]\n")

	truncated := false
	for _, el := range data.Elements {
		role := el.Role
		if role == "" {
			role = el.Tag
		}
		label := el.Text
		if label == "" {
			label = el.AriaLabel
		}
		line := fmt.Sprintf("[%d] %s %q", el.Ref, role, label)
		if el.Value != "" {
			line += fmt.Sprintf(" (value=%q)", el.Value)
		}
		if el.Selected {
			line += " (selected=true)"
		}
		line += "\n"
		if b.Len()+len(line) > MaxCompactSnapshotChars-80 {
			truncated = true
			break
		}
		b.WriteString(line)
	}
	if truncated {
		b.WriteString("...[truncated to 3500-token budget; call browser_scroll to view further elements]\n")
	}
	if data.TextExcerpt != "" && b.Len()+len(data.TextExcerpt)+24 < MaxCompactSnapshotChars {
		b.WriteString("[TextExcerpt]\n")
		b.WriteString(data.TextExcerpt)
		b.WriteByte('\n')
	}
	return b.String()
}
