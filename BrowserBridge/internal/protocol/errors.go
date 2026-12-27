package protocol

import "fmt"

// ErrorCode enumerates all structured error codes shared with BrowserExtension (§6.4 / §6.5).
type ErrorCode string

const (
	ErrTaskBusy                ErrorCode = "TASK_BUSY"
	ErrStaleRef                ErrorCode = "STALE_REF"
	ErrElementNotVisible       ErrorCode = "ELEMENT_NOT_VISIBLE"
	ErrDomainBlocked           ErrorCode = "DOMAIN_BLOCKED"
	ErrTabOutOfScope           ErrorCode = "TAB_OUT_OF_SCOPE"
	ErrApprovalRequired        ErrorCode = "APPROVAL_REQUIRED"
	ErrApprovalRejected        ErrorCode = "APPROVAL_REJECTED"
	ErrApprovalTimeout         ErrorCode = "APPROVAL_TIMEOUT"
	ErrTakeoverRequired        ErrorCode = "TAKEOVER_REQUIRED"
	ErrTakeoverTimeout         ErrorCode = "TAKEOVER_TIMEOUT"
	ErrRateLimited             ErrorCode = "RATE_LIMITED"
	ErrStopped                 ErrorCode = "STOPPED"
	ErrTaskCancelled           ErrorCode = "TASK_CANCELLED"
	ErrUnsolicitedTaskRejected ErrorCode = "UNSOLICITED_TASK_REJECTED"
	ErrExtensionDisconnected   ErrorCode = "EXTENSION_DISCONNECTED"
	ErrTransportTimeout        ErrorCode = "TRANSPORT_TIMEOUT"
	ErrUncertainSideEffect     ErrorCode = "UNCERTAIN_SIDE_EFFECT"
	ErrVoiceUnavailable        ErrorCode = "VOICE_UNAVAILABLE"
	ErrVoiceBusy               ErrorCode = "VOICE_BUSY"
	ErrVoiceInterrupted        ErrorCode = "VOICE_INTERRUPTED"
	ErrServiceCrashLoop        ErrorCode = "SERVICE_CRASH_LOOP"
	ErrServiceStoppedByUser    ErrorCode = "SERVICE_STOPPED_BY_USER"
	ErrPayloadTooLarge         ErrorCode = "PAYLOAD_TOO_LARGE"
	ErrPairingRequired         ErrorCode = "PAIRING_REQUIRED"
	ErrPairingLocked           ErrorCode = "PAIRING_LOCKED"
	ErrInvalidMessage          ErrorCode = "INVALID_MESSAGE"
	ErrAgentNotInstalled       ErrorCode = "AGENT_NOT_INSTALLED"
	ErrAgentSandboxUnsupported ErrorCode = "AGENT_SANDBOX_UNSUPPORTED"
	ErrAgentCrashed            ErrorCode = "AGENT_CRASHED"
	ErrAgentNotLoggedIn        ErrorCode = "AGENT_NOT_LOGGED_IN"
	ErrToolBlockedByPolicy     ErrorCode = "TOOL_BLOCKED_BY_POLICY"
	ErrAppOutOfScope           ErrorCode = "APP_OUT_OF_SCOPE"
	ErrAppOffline              ErrorCode = "APP_OFFLINE"
	ErrDocumentChanged         ErrorCode = "DOCUMENT_CHANGED"
	ErrPostTaskManualEdit      ErrorCode = "POST_TASK_MANUAL_EDIT"
	ErrCheckpointFailed        ErrorCode = "CHECKPOINT_FAILED"
	ErrStoppingHostOp          ErrorCode = "STOPPING_HOST_OP"
)

// CodedError represents a structured error with an ErrorCode and human-readable detail.
type CodedError struct {
	Code    ErrorCode      `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *CodedError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewCodedError builds a CodedError.
func NewCodedError(code ErrorCode, msg string, details ...map[string]any) *CodedError {
	var d map[string]any
	if len(details) > 0 {
		d = details[0]
	}
	return &CodedError{
		Code:    code,
		Message: msg,
		Details: d,
	}
}

// BrowserAction enumerates the 15 atomic browser actions aligned with BrowserExtension.
type BrowserAction string

const (
	ActionOpenTab      BrowserAction = "open_tab"
	ActionSwitchTab    BrowserAction = "switch_tab"
	ActionCloseTab     BrowserAction = "close_tab"
	ActionNavigate     BrowserAction = "navigate"
	ActionGoBack       BrowserAction = "go_back"
	ActionSnapshot     BrowserAction = "snapshot"
	ActionScreenshot   BrowserAction = "screenshot"
	ActionClick        BrowserAction = "click"
	ActionType         BrowserAction = "type"
	ActionPressKey     BrowserAction = "press_key"
	ActionScroll       BrowserAction = "scroll"
	ActionSelectOption BrowserAction = "select_option"
	ActionHover        BrowserAction = "hover"
	ActionWaitFor      BrowserAction = "wait_for"
	ActionExtractText  BrowserAction = "extract_text"
)

var validActions = map[BrowserAction]struct{}{
	ActionOpenTab:      {},
	ActionSwitchTab:    {},
	ActionCloseTab:     {},
	ActionNavigate:     {},
	ActionGoBack:       {},
	ActionSnapshot:     {},
	ActionScreenshot:   {},
	ActionClick:        {},
	ActionType:         {},
	ActionPressKey:     {},
	ActionScroll:       {},
	ActionSelectOption: {},
	ActionHover:        {},
	ActionWaitFor:      {},
	ActionExtractText:  {},
}

// IsValidAction reports whether a belongs to the 15 allowed atomic actions.
func IsValidAction(a BrowserAction) bool {
	_, ok := validActions[a]
	return ok
}

// IsReadOnlyAction reports whether an action is strictly side-effect-free and safe
// for a single reconnect retry (§6.5 / §4.5).
func IsReadOnlyAction(a BrowserAction) bool {
	switch a {
	case ActionSnapshot, ActionScreenshot, ActionExtractText, ActionWaitFor:
		return true
	default:
		return false
	}
}

// IsSideEffectAction reports whether an action must NEVER be replayed with a new cmdId after disconnect.
func IsSideEffectAction(a BrowserAction) bool {
	switch a {
	case ActionClick, ActionType, ActionPressKey, ActionSelectOption:
		return true
	default:
		return false
	}
}
