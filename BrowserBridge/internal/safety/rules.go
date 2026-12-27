package safety

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/daubert/voiceinput/browser-bridge/contracts"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// RiskLevel classifies a browser interaction under Way-A safety policy (§10.2).
type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskHigh     RiskLevel = "confirm_action"
	RiskTakeover RiskLevel = "human_takeover"
)

// RiskDecision explains why an action is allowed, requires confirmation, or requires human takeover.
type RiskDecision struct {
	Level           RiskLevel
	RuleID          string
	PotentialImpact string
	ElementLabel    string
}

type ruleTable struct {
	Version          string `json:"version"`
	HighRiskKeywords struct {
		ZH []string `json:"zh"`
		EN []string `json:"en"`
	} `json:"highRiskKeywords"`
	TakeoverSignals struct {
		LoginKeywords   []string `json:"loginKeywords"`
		CaptchaKeywords []string `json:"captchaKeywords"`
	} `json:"takeoverSignals"`
}

// RiskEngine combines Layer-1 deterministic refMeta rules and Layer-2 Agent intent audit.
type RiskEngine struct {
	zhKeywords      []string
	enKeywords      []string
	loginKeywords   []string
	captchaKeywords []string
}

// NewRiskEngine loads embedded default rules and optionally overrides from overridePath.
func NewRiskEngine(overridePath string) (*RiskEngine, error) {
	raw := contracts.RiskRulesV1JSON
	if overridePath != "" {
		if b, err := os.ReadFile(overridePath); err == nil && len(b) > 0 {
			raw = b
		}
	}
	var tbl ruleTable
	if err := json.Unmarshal(raw, &tbl); err != nil {
		return nil, err
	}
	eng := &RiskEngine{
		zhKeywords:      tbl.HighRiskKeywords.ZH,
		enKeywords:      make([]string, 0, len(tbl.HighRiskKeywords.EN)),
		loginKeywords:   make([]string, 0, len(tbl.TakeoverSignals.LoginKeywords)),
		captchaKeywords: make([]string, 0, len(tbl.TakeoverSignals.CaptchaKeywords)),
	}
	for _, s := range tbl.HighRiskKeywords.EN {
		eng.enKeywords = append(eng.enKeywords, strings.ToLower(s))
	}
	for _, s := range tbl.TakeoverSignals.LoginKeywords {
		eng.loginKeywords = append(eng.loginKeywords, strings.ToLower(s))
	}
	for _, s := range tbl.TakeoverSignals.CaptchaKeywords {
		eng.captchaKeywords = append(eng.captchaKeywords, strings.ToLower(s))
	}
	return eng, nil
}

// Evaluate applies Layer 1 (deterministic DOM refMeta) + Layer 2 (Agent intent) strictly taking the higher risk.
func (e *RiskEngine) Evaluate(
	action protocol.BrowserAction,
	meta *RefMeta,
	submit bool,
	key string,
	intent string,
) RiskDecision {
	label := ""
	if meta != nil {
		label = strings.TrimSpace(meta.Text)
		if label == "" {
			label = strings.TrimSpace(meta.AriaLabel)
		}
		if label == "" {
			label = meta.Tag
		}
	}

	// File upload always requires human takeover (§6.2 / §10.2).
	if meta != nil && meta.IsFileInput {
		return RiskDecision{
			Level:           RiskTakeover,
			RuleID:          "dom_file_input",
			PotentialImpact: "涉及本地文件选择与上传，需要你亲自操作",
			ElementLabel:    label,
		}
	}

	switch action {
	case protocol.ActionClick:
		if meta != nil {
			if meta.IsSubmit || strings.EqualFold(meta.InputType, "submit") {
				return RiskDecision{
					Level:           RiskHigh,
					RuleID:          "dom_submit_button",
					PotentialImpact: "点击表单提交按钮，可能向外部站点提交数据或触发不可逆操作",
					ElementLabel:    label,
				}
			}
			if kw, hit := e.matchHighRisk(meta.Text + " " + meta.AriaLabel); hit {
				return RiskDecision{
					Level:           RiskHigh,
					RuleID:          "dom_keyword_" + kw,
					PotentialImpact: "目标元素语义命中高风险写操作（提交/发送/支付/删除/授权等）",
					ElementLabel:    label,
				}
			}
		}

	case protocol.ActionType:
		if meta != nil && (meta.IsPassword || strings.EqualFold(meta.InputType, "password")) {
			return RiskDecision{
				Level:           RiskHigh,
				RuleID:          "dom_password_input",
				PotentialImpact: "向密码输入框填写敏感凭据",
				ElementLabel:    label,
			}
		}
		if submit && meta != nil && (meta.InForm || meta.InChatComposer) {
			return RiskDecision{
				Level:           RiskHigh,
				RuleID:          "dom_type_submit_in_form",
				PotentialImpact: "输入文本并立即提交表单或发送消息",
				ElementLabel:    label,
			}
		}

	case protocol.ActionPressKey:
		if strings.EqualFold(key, "Enter") && meta != nil && (meta.InForm || meta.InChatComposer) {
			return RiskDecision{
				Level:           RiskHigh,
				RuleID:          "dom_enter_in_form_or_chat",
				PotentialImpact: "在表单或聊天输入框中按回车可能直接发送消息或提交表单",
				ElementLabel:    label,
			}
		}
	}

	// Layer 2: Agent self-reported intent audit (only for interactive mutations).
	if action == protocol.ActionClick || action == protocol.ActionType || action == protocol.ActionPressKey {
		if kw, hit := e.matchHighRisk(intent); hit {
			return RiskDecision{
				Level:           RiskHigh,
				RuleID:          "intent_keyword_" + kw,
				PotentialImpact: "操作意图命中高风险写操作词库，需要人工确认后执行",
				ElementLabel:    label,
			}
		}
	}

	return RiskDecision{
		Level:        RiskLow,
		ElementLabel: label,
	}
}

func (e *RiskEngine) matchHighRisk(text string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	for _, kw := range e.zhKeywords {
		if strings.Contains(text, kw) {
			return kw, true
		}
	}
	lower := strings.ToLower(text)
	for _, kw := range e.enKeywords {
		if containsWordOrPhrase(lower, kw) {
			return kw, true
		}
	}
	return "", false
}

func containsWordOrPhrase(haystack, needle string) bool {
	idx := strings.Index(haystack, needle)
	if idx < 0 {
		return false
	}
	beforeOK := idx == 0 || !isASCIIAlpha(haystack[idx-1])
	end := idx + len(needle)
	afterOK := end == len(haystack) || !isASCIIAlpha(haystack[end])
	return beforeOK && afterOK
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
