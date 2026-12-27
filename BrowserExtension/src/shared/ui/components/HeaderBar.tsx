import React from 'react';
import type { AgentInfo } from '../../protocol/schema';
import type { TransportStatus } from '../../protocol/transport';
import brandIcon from '../../../../assets/icons/icon-48.png';

interface HeaderBarProps {
  connection: TransportStatus;
  availableAgents: AgentInfo[];
  selectedAgentId: string;
  onSelectAgent: (agentId: string) => void;
  showSettings: boolean;
  onToggleSettings: () => void;
  onCollapseDrawer?: () => void;
}

function formatConnectionLabel(conn: TransportStatus): string {
  switch (conn.state) {
    case 'connected':
      return conn.kind === 'native-messaging'
        ? '已连接 · 原生通道'
        : `已连接 · ${conn.endpoint?.replace('ws://', '').replace('/ws', '') ?? '本地服务'}`;
    case 'connecting':
      return '正在连接本地 Helper…';
    case 'pairing':
      return '等待 6 位配对确认';
    case 'reconnecting':
      return `连接断开，重试中 (${conn.attempt ?? 1}/${conn.maxAttempts ?? 3})`;
    case 'failed':
      return '未连接到本地服务';
    default:
      return '未连接';
  }
}

export const HeaderBar: React.FC<HeaderBarProps> = ({
  connection,
  availableAgents,
  selectedAgentId,
  onSelectAgent,
  showSettings,
  onToggleSettings,
  onCollapseDrawer,
}) => {
  return (
    <header className="vi-header">
      <div className="vi-brand">
        <img
          className="vi-logo"
          src={brandIcon}
          alt="VoiceInput"
          width={22}
          height={22}
        />
        <div className="vi-title-wrap">
          <span className="vi-title">VoiceInput 助手</span>
          <span className="vi-conn" data-testid="connection-label">
            <span className={`vi-dot ${connection.state}`} />
            {formatConnectionLabel(connection)}
          </span>
        </div>
      </div>

      <div className="vi-header-actions">
        <select
          aria-label="选择本地 Agent"
          className="vi-select"
          value={selectedAgentId}
          onChange={(e) => onSelectAgent(e.target.value)}
        >
          {availableAgents.map((agent) => (
            <option key={agent.id} value={agent.id} disabled={!agent.ready}>
              {agent.label}
              {agent.ready ? '' : '（未就绪）'}
            </option>
          ))}
        </select>

        <button
          type="button"
          className="vi-icon-btn"
          onClick={onToggleSettings}
          data-testid="toggle-settings-btn"
        >
          {showSettings ? '返回' : '设置'}
        </button>

        {onCollapseDrawer && (
          <button
            type="button"
            className="vi-icon-btn"
            onClick={onCollapseDrawer}
            title="收起右侧面板"
            data-testid="collapse-drawer-btn"
          >
            收起
          </button>
        )}
      </div>
    </header>
  );
};
