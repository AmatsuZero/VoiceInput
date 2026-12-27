import React from 'react';
import type { PanelStateSnapshot } from '../../background/session-store';
import type { BrowserType } from '../../protocol/schema';

function formatBrowserLabel(browserType: BrowserType): string {
  if (browserType === 'safari') return 'Safari';
  if (browserType === 'firefox') return 'Firefox';
  return 'Chrome';
}

interface StatusBannersProps {
  snapshot: PanelStateSnapshot;
  onReconnect: () => void;
  onConfirmPair: (code: string, accepted: boolean) => void;
  onRespondExternalRequest?: (taskId: string, accepted: boolean) => void;
}

export const StatusBanners: React.FC<StatusBannersProps> = ({
  snapshot,
  onReconnect,
  onConfirmPair,
  onRespondExternalRequest,
}) => {
  const {
    connection,
    pairingChallenge,
    pendingExternalRequest,
    serviceStatus,
    otherWindowBusy,
    voiceAvailable,
  } = snapshot;

  return (
    <>
      {pairingChallenge && (
        <div className="vi-card vi-card-info" data-testid="pairing-card">
          <h4 className="vi-card-title">首次本地配对验证</h4>
          <p className="vi-card-text">
            请核对 macOS 桌面端 VoiceInput 弹窗中显示的 6 位配对码是否与下方一致：
          </p>
          <div className="vi-pair-code">{pairingChallenge.code}</div>
          <div className="vi-btn-row">
            <button
              type="button"
              className="vi-btn vi-btn-primary"
              onClick={() => onConfirmPair(pairingChallenge.code, true)}
              data-testid="pair-confirm-btn"
            >
              一致，确认配对
            </button>
            <button
              type="button"
              className="vi-btn"
              onClick={() => onConfirmPair(pairingChallenge.code, false)}
            >
              拒绝
            </button>
          </div>
        </div>
      )}

      {pendingExternalRequest && onRespondExternalRequest && (
        <div className="vi-card vi-card-info" data-testid="external-mcp-request-card">
          <h4 className="vi-card-title">
            外部 AI 客户端请求控制浏览器（{pendingExternalRequest.clientName || '外部 MCP'}）
          </h4>
          <p className="vi-card-text">
            任务目标：「{pendingExternalRequest.goal}」。授权后将严格遵循方式 A
            安全边界，仅允许操作当前活动标签页及本次新建的标签页，高风险操作仍需你的确认。
          </p>
          <div className="vi-btn-row">
            <button
              type="button"
              className="vi-btn vi-btn-primary"
              onClick={() => onRespondExternalRequest(pendingExternalRequest.taskId, true)}
              data-testid="external-mcp-accept-btn"
            >
              允许控制当前标签页
            </button>
            <button
              type="button"
              className="vi-btn"
              onClick={() => onRespondExternalRequest(pendingExternalRequest.taskId, false)}
              data-testid="external-mcp-reject-btn"
            >
              拒绝
            </button>
          </div>
        </div>
      )}

      {connection.state === 'failed' && (
        <div className="vi-card vi-card-danger" data-testid="disconnect-card">
          <h4 className="vi-card-title">无法连接到本地 VoiceInput 服务</h4>
          <p className="vi-card-text">
            {connection.lastError ||
              '已尝试自动重连 3 次仍未连上本地 Helper。请确认 VoiceInput 桌面应用已启动，或前往设置检查本地端口。'}
          </p>
          <div className="vi-btn-row">
            <button
              type="button"
              className="vi-btn vi-btn-primary"
              onClick={onReconnect}
              data-testid="manual-reconnect-btn"
            >
              重新连接
            </button>
          </div>
        </div>
      )}

      {serviceStatus &&
        (serviceStatus.state === 'crashed' || serviceStatus.state === 'stopped_by_user') && (
          <div className="vi-card vi-card-warn" data-testid="service-fault-card">
            <h4 className="vi-card-title">
              {serviceStatus.state === 'stopped_by_user'
                ? '本地服务已被手动停止'
                : '本地 Helper 服务发生异常中断'}
            </h4>
            <p className="vi-card-text">
              {serviceStatus.message ||
                '为防止重复提交或误操作，插件不会在后台自动重放未完成的页面动作。请确认左侧页面状态后手动决定是否重新连接。'}
            </p>
            <div className="vi-btn-row">
              <button type="button" className="vi-btn vi-btn-primary" onClick={onReconnect}>
                手动重新连接
              </button>
            </div>
          </div>
        )}

      {otherWindowBusy && (
        <div className="vi-card vi-card-info" data-testid="other-window-busy-card">
          <h4 className="vi-card-title">另一个浏览器窗口正在使用本地 MCP 服务</h4>
          <p className="vi-card-text">
            当前为单实例模式（{formatBrowserLabel(otherWindowBusy.browserType)} 窗口 #
            {otherWindowBusy.windowId} 正在执行：「{otherWindowBusy.summary}」）。为避免状态冲突，请等待该任务完成或先停止它。
          </p>
        </div>
      )}

      {connection.state === 'connected' && !voiceAvailable && (
        <div className="vi-hint" data-testid="voice-fallback-hint">
          提示：本地语音引擎当前不可用，已自动回退为文字输入模式，自动化功能仍可正常使用。
        </div>
      )}
    </>
  );
};
