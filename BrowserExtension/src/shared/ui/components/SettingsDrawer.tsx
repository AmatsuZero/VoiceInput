import React, { useState } from 'react';
import {
  normalizeDomainRule,
  type AccessControlMode,
  type ExtensionSettings,
  type VoiceAutoSendMode,
} from '../../policy/settings-store';
import { extractHostname } from '../../policy/policy-engine';
import type { TransportStatus } from '../../protocol/transport';

interface SettingsDrawerProps {
  settings: ExtensionSettings;
  connection: TransportStatus;
  currentTabUrl?: string;
  onUpdateSettings: (patch: Partial<ExtensionSettings>) => Promise<void> | void;
  onReconnect: () => void;
}

export const SettingsDrawer: React.FC<SettingsDrawerProps> = ({
  settings,
  connection,
  currentTabUrl,
  onUpdateSettings,
  onReconnect,
}) => {
  const [domainInput, setDomainInput] = useState('');
  const [domainError, setDomainError] = useState<string | null>(null);
  const [portInput, setPortInput] = useState(
    settings.customWsPort ? String(settings.customWsPort) : '',
  );

  const currentHost = extractHostname(currentTabUrl)?.hostname ?? null;
  const activeListKey =
    settings.accessControlMode === 'whitelist' ? 'whitelistDomains' : 'blacklistDomains';
  const activeList = settings[activeListKey];

  const handleAddDomain = (raw: string) => {
    const normalized = normalizeDomainRule(raw);
    if (!normalized) {
      setDomainError('请输入有效域名，例如 douyin.com 或 zhihu.com');
      return;
    }
    setDomainError(null);
    if (!activeList.includes(normalized)) {
      void onUpdateSettings({ [activeListKey]: [...activeList, normalized] });
    }
    setDomainInput('');
  };

  const handleRemoveDomain = (domain: string) => {
    void onUpdateSettings({
      [activeListKey]: activeList.filter((d) => d !== domain),
    });
  };

  const handleSavePort = () => {
    const trimmed = portInput.trim();
    if (!trimmed) {
      void onUpdateSettings({ customWsPort: null });
      return;
    }
    const num = Number(trimmed);
    if (!Number.isInteger(num) || num < 1024 || num > 65535) return;
    void onUpdateSettings({ customWsPort: num });
  };

  return (
    <div className="vi-body" data-testid="settings-drawer">
      {/* 1. Site Access Control */}
      <div className="vi-card">
        <h4 className="vi-card-title">站点访问控制（防风控 / 保护敏感账号）</h4>
        <p className="vi-card-text">
          控制允许插件执行自动化操作的网站范围。插件同时严格遵守 Chrome / Safari 原生扩展站点权限设置。
        </p>

        <div className="vi-btn-row" style={{ marginTop: 4, marginBottom: 8 }}>
          {(['blacklist', 'whitelist'] as AccessControlMode[]).map((mode) => (
            <button
              key={mode}
              type="button"
              className={`vi-btn ${settings.accessControlMode === mode ? 'vi-btn-primary' : ''}`}
              onClick={() => void onUpdateSettings({ accessControlMode: mode })}
              data-testid={`mode-${mode}-btn`}
            >
              {mode === 'blacklist' ? '黑名单模式（默认）' : '严格白名单模式'}
            </button>
          ))}
        </div>

        <div style={{ display: 'flex', gap: 6 }}>
          <input
            className="vi-input"
            placeholder={
              settings.accessControlMode === 'blacklist'
                ? '添加禁止自动化的域名，如 douyin.com'
                : '添加仅允许自动化的域名，如 feishu.cn'
            }
            value={domainInput}
            onChange={(e) => setDomainInput(e.target.value)}
            data-testid="domain-rule-input"
          />
          <button
            type="button"
            className="vi-btn"
            onClick={() => handleAddDomain(domainInput)}
            data-testid="domain-rule-add-btn"
          >
            添加
          </button>
        </div>

        {currentHost && !activeList.includes(currentHost) && (
          <div style={{ marginTop: 6 }}>
            <button
              type="button"
              className="vi-chip"
              onClick={() => handleAddDomain(currentHost)}
              data-testid="quick-add-current-domain"
            >
              + 将当前站点（{currentHost}）加入
              {settings.accessControlMode === 'blacklist' ? '黑名单' : '白名单'}
            </button>
          </div>
        )}

        {domainError && <p className="vi-hint" style={{ color: '#dc2626' }}>{domainError}</p>}

        <div className="vi-domain-list">
          {activeList.length === 0 ? (
            <span className="vi-hint">
              {settings.accessControlMode === 'blacklist'
                ? '当前未屏蔽任何网站（浏览器受保护页面始终自动排除）'
                : '白名单为空：当前将阻止所有网站自动化，请先添加允许的域名'}
            </span>
          ) : (
            activeList.map((d) => (
              <span key={d} className="vi-domain-tag">
                {d}
                <button
                  type="button"
                  className="vi-domain-remove"
                  aria-label={`移除 ${d}`}
                  onClick={() => handleRemoveDomain(d)}
                >
                  ×
                </button>
              </span>
            ))
          )}
        </div>
      </div>

      {/* 2. Voice Input Auto-Send Behavior */}
      <div className="vi-card">
        <h4 className="vi-card-title">本地语音识别后发送方式</h4>
        <div className="vi-btn-row" style={{ marginTop: 4 }}>
          {(['countdown_2s', 'manual'] as VoiceAutoSendMode[]).map((mode) => (
            <button
              key={mode}
              type="button"
              className={`vi-btn ${settings.voiceAutoSendMode === mode ? 'vi-btn-primary' : ''}`}
              onClick={() => void onUpdateSettings({ voiceAutoSendMode: mode })}
              data-testid={`voice-mode-${mode}`}
            >
              {mode === 'countdown_2s' ? '2 秒倒计时自动发送（可取消）' : '仅填入，始终手动发送'}
            </button>
          ))}
        </div>
      </div>

      {/* 3. Local RPC Helper Connection & Optional Port Override */}
      <div className="vi-card">
        <h4 className="vi-card-title">本地 VoiceInput Helper 连接</h4>
        <p className="vi-card-text">
          当前通道：{connection.kind ?? '未建立'}
          {connection.endpoint ? `（${connection.endpoint}）` : ''}。默认零配置自动发现，仅当端口冲突时需要手动覆盖。
        </p>
        <div style={{ display: 'flex', gap: 6 }}>
          <input
            className="vi-input"
            placeholder="留空自动探测 19210–19212"
            value={portInput}
            onChange={(e) => setPortInput(e.target.value)}
            data-testid="custom-port-input"
          />
          <button type="button" className="vi-btn" onClick={handleSavePort}>
            保存端口
          </button>
          <button type="button" className="vi-btn vi-btn-primary" onClick={onReconnect}>
            重连
          </button>
        </div>
      </div>

      {/* 4. Persistent Risk Disclosure & Disclaimer */}
      <div className="vi-card vi-card-warn" data-testid="persistent-disclaimer">
        <h4 className="vi-card-title">使用说明与自动化风险声明</h4>
        <p className="vi-card-text" style={{ marginBottom: 4 }}>
          抖音、知乎、社交媒体及电商等网站可能对自动化浏览器行为进行风控检测。使用语音自动化输入可能导致限流、验证或账号封禁，相关风险由使用者自行承担。建议对高敏感账号站点开启黑名单屏蔽或严格白名单模式。
        </p>
        {settings.disclaimerAcceptedAt && (
          <span className="vi-hint">
            已于 {new Date(settings.disclaimerAcceptedAt).toLocaleString()} 确认同意（版本{' '}
            {settings.disclaimerAcceptedVersion}）
          </span>
        )}
      </div>
    </div>
  );
};
