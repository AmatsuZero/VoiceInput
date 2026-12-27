package safety

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// TaskScope enforces Way-A tab isolation and URL scheme restrictions (§10.1).
type TaskScope struct {
	mu          sync.RWMutex
	allowed     map[int]struct{}
	agentOpened map[int]struct{}
	activeTabID int
}

// NewTaskScope initializes a session tab scope from the user's starting allowedTabIDs.
func NewTaskScope(allowedTabIDs []int) *TaskScope {
	s := &TaskScope{
		allowed:     make(map[int]struct{}, len(allowedTabIDs)),
		agentOpened: make(map[int]struct{}),
	}
	for i, id := range allowedTabIDs {
		if id > 0 {
			s.allowed[id] = struct{}{}
			if i == 0 {
				s.activeTabID = id
			}
		}
	}
	return s
}

// ActiveTabID returns the current target tab inside this task's scope.
func (s *TaskScope) ActiveTabID() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.activeTabID
}

// SetActiveTab updates the active tab after verifying it belongs to the scope.
func (s *TaskScope) SetActiveTab(tabID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.allowed[tabID]; !ok {
		return protocol.NewCodedError(protocol.ErrTabOutOfScope,
			fmt.Sprintf("tab %d is outside Way-A task scope", tabID))
	}
	s.activeTabID = tabID
	return nil
}

// ResolveTab validates requestedTabID (or defaults to ActiveTabID when <= 0).
func (s *TaskScope) ResolveTab(requestedTabID int) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tid := requestedTabID
	if tid <= 0 {
		tid = s.activeTabID
	}
	if tid <= 0 {
		return 0, protocol.NewCodedError(protocol.ErrTabOutOfScope, "no active tab in task scope")
	}
	if _, ok := s.allowed[tid]; !ok {
		return 0, protocol.NewCodedError(protocol.ErrTabOutOfScope,
			fmt.Sprintf("tab %d is outside Way-A task scope; use browser_tabs(open) or ask user to add tab", tid))
	}
	return tid, nil
}

// CheckCloseTab ensures the Agent can ONLY close tabs opened by itself during this task.
func (s *TaskScope) CheckCloseTab(tabID int) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.allowed[tabID]; !ok {
		return protocol.NewCodedError(protocol.ErrTabOutOfScope,
			fmt.Sprintf("tab %d is outside Way-A task scope", tabID))
	}
	if _, ok := s.agentOpened[tabID]; !ok {
		return protocol.NewCodedError(protocol.ErrTabOutOfScope,
			fmt.Sprintf("refusing to close user pre-existing tab %d; only agent-opened tabs may be closed", tabID))
	}
	return nil
}

// AddOpenedTab registers a new tab created via browser_tabs(action="open").
func (s *TaskScope) AddOpenedTab(tabID int) {
	if tabID <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allowed[tabID] = struct{}{}
	s.agentOpened[tabID] = struct{}{}
	s.activeTabID = tabID
}

// RemoveClosedTab drops a closed agent-opened tab and falls back activeTabID to another allowed tab.
func (s *TaskScope) RemoveClosedTab(tabID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.allowed, tabID)
	delete(s.agentOpened, tabID)
	if s.activeTabID == tabID {
		s.activeTabID = 0
		for id := range s.allowed {
			s.activeTabID = id
			break
		}
	}
}

// MergeUserApprovedTabs merges tabs explicitly added by the user via task.scope_update.
func (s *TaskScope) MergeUserApprovedTabs(tabIDs []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range tabIDs {
		if id > 0 {
			s.allowed[id] = struct{}{}
			if s.activeTabID == 0 {
				s.activeTabID = id
			}
		}
	}
}

// AllowedTabIDs returns a snapshot slice of all permitted tab IDs.
func (s *TaskScope) AllowedTabIDs() []int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]int, 0, len(s.allowed))
	for id := range s.allowed {
		out = append(out, id)
	}
	return out
}

// CheckNavigateURL strictly permits only http:// and https:// URLs (§10.1).
func CheckNavigateURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", protocol.NewCodedError(protocol.ErrInvalidMessage, "url is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" {
		return "", protocol.NewCodedError(protocol.ErrDomainBlocked, fmt.Sprintf("invalid url %q", trimmed))
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", protocol.NewCodedError(protocol.ErrDomainBlocked,
			fmt.Sprintf("URL scheme %q is forbidden; only http:// and https:// are permitted", scheme))
	}
	if u.Host == "" {
		return "", protocol.NewCodedError(protocol.ErrDomainBlocked, "URL host is required")
	}
	return u.Hostname(), nil
}
