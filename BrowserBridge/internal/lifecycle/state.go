package lifecycle

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const (
	DesiredRunning       = "running"
	DesiredStoppedByUser = "stopped_by_user"
	DesiredDisabled      = "disabled"

	ExitRunning          = "running"
	ExitCleanShutdown    = "clean_shutdown"
	ExitUserStopped      = "user_stopped"
	ExitDisabled         = "disabled"
	ExitAppUpdate        = "app_update"
	ExitCrashLoopTripped = "crash_loop_tripped"

	BreakerClosed = "closed"
	BreakerOpen   = "open"

	CrashWindowSeconds   = 60
	CrashLoopThreshold   = 3
	CrashLoopReasonCode  = "crash_loop_3_in_60s"
)

// CircuitBreaker tracks repeated-crash throttling state.
type CircuitBreaker struct {
	State    string `json:"state"`              // "closed" | "open"
	OpenedAt *int64 `json:"openedAt,omitempty"` // Unix seconds
	Reason   string `json:"reason,omitempty"`
}

// State is atomically persisted to 0600 lifecycle.json (§4.3).
type State struct {
	DesiredState          string         `json:"desiredState"`
	LastExitReason        string         `json:"lastExitReason"`
	CrashWindowTimestamps []int64        `json:"crashWindowTimestamps"`
	CircuitBreaker        CircuitBreaker `json:"circuitBreaker"`
	UpdatedAt             int64          `json:"updatedAt"`
}

// StartupDecision tells daemon startup whether to proceed or exit cleanly (exit 0).
type StartupDecision struct {
	AllowStart         bool
	RecoveredFromCrash bool
	TrippedNow         bool
	Code               protocol.ErrorCode
	Message            string
	State              State
}

// Store manages atomic persistence of lifecycle.json.
type Store struct {
	path string
	now  func() time.Time
}

// NewStore creates a lifecycle State store.
func NewStore(path string, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{path: path, now: now}
}

func defaultState(nowUnix int64) State {
	return State{
		DesiredState:          DesiredRunning,
		LastExitReason:        ExitCleanShutdown,
		CrashWindowTimestamps: []int64{},
		CircuitBreaker: CircuitBreaker{
			State: BreakerClosed,
		},
		UpdatedAt: nowUnix,
	}
}

// Load reads lifecycle.json, returning a fresh default state if not yet created.
func (s *Store) Load() (State, error) {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultState(s.now().Unix()), nil
		}
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return defaultState(s.now().Unix()), nil
	}
	if st.DesiredState == "" {
		st.DesiredState = DesiredRunning
	}
	if st.CircuitBreaker.State == "" {
		st.CircuitBreaker.State = BreakerClosed
	}
	if st.CrashWindowTimestamps == nil {
		st.CrashWindowTimestamps = []int64{}
	}
	return st, nil
}

// Save atomically persists lifecycle.json with 0600 permissions.
func (s *Store) Save(st State) error {
	st.UpdatedAt = s.now().Unix()
	if st.CrashWindowTimestamps == nil {
		st.CrashWindowTimestamps = []int64{}
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(s.path, append(b, '\n'))
}

// CanShimWakeUp checks whether a thin shim (native-host / mcp-stdio / Safari .appex)
// is permitted to wake up the daemon. Never resurrects user-stopped or breaker-open states.
func (s *Store) CanShimWakeUp() (bool, protocol.ErrorCode, State, error) {
	st, err := s.Load()
	if err != nil {
		return false, "", State{}, err
	}
	if st.CircuitBreaker.State == BreakerOpen {
		return false, protocol.ErrServiceCrashLoop, st, nil
	}
	if st.DesiredState != DesiredRunning {
		return false, protocol.ErrServiceStoppedByUser, st, nil
	}
	return true, "", st, nil
}

// RecordStartup enforces the §4.3 lifecycle state machine at daemon boot.
func (s *Store) RecordStartup(manualRestart bool) (StartupDecision, error) {
	st, err := s.Load()
	if err != nil {
		return StartupDecision{}, err
	}
	nowSec := s.now().Unix()

	if manualRestart {
		st.DesiredState = DesiredRunning
		st.LastExitReason = ExitRunning
		st.CrashWindowTimestamps = []int64{}
		st.CircuitBreaker = CircuitBreaker{State: BreakerClosed}
		if err := s.Save(st); err != nil {
			return StartupDecision{}, err
		}
		return StartupDecision{
			AllowStart: true,
			State:      st,
		}, nil
	}

	if st.CircuitBreaker.State == BreakerOpen {
		return StartupDecision{
			AllowStart: false,
			Code:       protocol.ErrServiceCrashLoop,
			Message:    "voiceinput-bridge circuit breaker is open after repeated crashes; manual restart required",
			State:      st,
		}, nil
	}

	if st.DesiredState != DesiredRunning {
		return StartupDecision{
			AllowStart: false,
			Code:       protocol.ErrServiceStoppedByUser,
			Message:    "voiceinput-bridge was stopped or disabled by user",
			State:      st,
		}, nil
	}

	recoveredFromCrash := st.LastExitReason == ExitRunning
	if recoveredFromCrash {
		cutoff := nowSec - CrashWindowSeconds
		pruned := make([]int64, 0, len(st.CrashWindowTimestamps)+1)
		for _, ts := range st.CrashWindowTimestamps {
			if ts >= cutoff {
				pruned = append(pruned, ts)
			}
		}
		pruned = append(pruned, nowSec)
		st.CrashWindowTimestamps = pruned

		if len(st.CrashWindowTimestamps) >= CrashLoopThreshold {
			openedAt := nowSec
			st.CircuitBreaker = CircuitBreaker{
				State:    BreakerOpen,
				OpenedAt: &openedAt,
				Reason:   CrashLoopReasonCode,
			}
			st.LastExitReason = ExitCrashLoopTripped
			if err := s.Save(st); err != nil {
				return StartupDecision{}, err
			}
			return StartupDecision{
				AllowStart:         false,
				RecoveredFromCrash: true,
				TrippedNow:         true,
				Code:               protocol.ErrServiceCrashLoop,
				Message:            "voiceinput-bridge crashed 3 times within 60s; circuit breaker opened",
				State:              st,
			}, nil
		}
	}

	st.DesiredState = DesiredRunning
	st.LastExitReason = ExitRunning
	if err := s.Save(st); err != nil {
		return StartupDecision{}, err
	}
	return StartupDecision{
		AllowStart:         true,
		RecoveredFromCrash: recoveredFromCrash,
		State:              st,
	}, nil
}

// RecordShutdown atomically records a clean shutdown or explicit user stop.
func (s *Store) RecordShutdown(reason string) (State, error) {
	st, err := s.Load()
	if err != nil {
		return State{}, err
	}
	switch reason {
	case ExitUserStopped:
		st.DesiredState = DesiredStoppedByUser
		st.LastExitReason = ExitUserStopped
	case ExitDisabled:
		st.DesiredState = DesiredDisabled
		st.LastExitReason = ExitDisabled
	case ExitAppUpdate:
		st.DesiredState = DesiredRunning
		st.LastExitReason = ExitAppUpdate
	default:
		st.DesiredState = DesiredRunning
		st.LastExitReason = ExitCleanShutdown
	}
	if err := s.Save(st); err != nil {
		return State{}, err
	}
	return st, nil
}
