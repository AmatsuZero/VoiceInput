import React, { useState } from 'react';

interface DisclaimerGateProps {
  onAccept: () => Promise<void> | void;
}

export const DisclaimerGate: React.FC<DisclaimerGateProps> = ({ onAccept }) => {
  const [checked, setChecked] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  const handleConfirm = async () => {
    if (!checked || submitting) return;
    setSubmitting(true);
    try {
      await onAccept();
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="vi-body" data-testid="disclaimer-gate">
      <div className="vi-disclaimer-box">
        <h3 className="vi-card-title">自动化操作风险提示与免责声明</h3>
        <p className="vi-card-text">
          本插件通过本地 VoiceInput 语音输入与外部 AI Agent（如 Claude Code / Codex）在你的真实浏览器标签页中执行自动化操作。开始使用前，请务必阅读并确认以下内容：
        </p>
        <ul className="vi-disclaimer-list">
          <li>
            <strong>平台风控与封号风险：</strong>
            抖音、知乎、小红书、社交及电商等网站可能将自动化点击、滚动或输入识别为机器人行为，从而触发限流、验证码、临时冻结或账号封禁。
            <strong>如因使用本插件的语音自动化功能导致账号受限或封禁，相关风险与后果由你自行承担。</strong>
          </li>
          <li>
            <strong>站点黑白名单保护：</strong>
            你可以随时在「设置」中配置站点黑名单（默认模式）或切换为「仅允许白名单站点」严格模式；插件同时完全尊重 Chrome / Safari 浏览器原生的站点访问权限控制。
          </li>
          <li>
            <strong>操作边界与高风险暂停：</strong>
            任务仅作用于当前标签页及本任务新建的标签页；涉及表单提交、发送消息、支付下单、删除数据或遇到登录 / 人机验证码时，插件会自动暂停并等待你明确确认或亲自接管。
          </li>
        </ul>

        <label className="vi-checkbox-label">
          <input
            type="checkbox"
            checked={checked}
            onChange={(e) => setChecked(e.target.checked)}
            data-testid="disclaimer-checkbox"
          />
          <span>
            我已阅读并充分理解上述风险，知晓在第三方网站使用语音自动化输入可能引发封号等风控风险，并自愿承担相关责任。
          </span>
        </label>

        <button
          type="button"
          className="vi-btn vi-btn-primary"
          disabled={!checked || submitting}
          onClick={handleConfirm}
          data-testid="disclaimer-accept-btn"
        >
          {submitting ? '正在保存…' : '同意并开始使用'}
        </button>
      </div>
    </div>
  );
};
