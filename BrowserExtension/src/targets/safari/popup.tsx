import { BROWSER_PANEL_CSS as PANEL_CSS } from '@voiceinput/voice-control-ui';
import React, { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import type { PanelStateSnapshot } from '../../shared/background/session-store';
import { type ActiveTabDisplay, createRuntimePanelBridge } from '../../shared/ui/bridge';

const QUICK_SITES = [
  { label: '抖音', url: 'https://www.douyin.com' },
  { label: '哔哩哔哩', url: 'https://www.bilibili.com' },
  { label: '知乎', url: 'https://www.zhihu.com' },
  { label: '飞书文档', url: 'https://www.feishu.cn' },
];

const SafariPopupApp: React.FC = () => {
  const [bridge] = useState(() => createRuntimePanelBridge());
  const [snapshot, setSnapshot] = useState<PanelStateSnapshot | null>(null);
  const [tab, setTab] = useState<ActiveTabDisplay | null>(null);
  const [customUrl, setCustomUrl] = useState('');
  const [statusMsg, setStatusMsg] = useState<string | null>(null);

  useEffect(() => {
    void bridge.getSnapshot().then(setSnapshot);
    void bridge.getCurrentTab().then(setTab);
  }, [bridge]);

  const isWebPage = Boolean(tab?.url && /^https?:\/\//i.test(tab.url));

  const handleToggleDrawer = () => {
    if (!tab?.tabId) return;
    chrome.tabs.sendMessage(tab.tabId, { type: 'bg.toggle_safari_drawer', open: true }, () => {
      if (chrome.runtime.lastError) {
        setStatusMsg('当前页尚未加载完成，请刷新页面后再试。');
      } else {
        window.close();
      }
    });
  };

  const handleOpenUrl = (rawUrl: string) => {
    const trimmed = rawUrl.trim();
    if (!trimmed) return;
    const url = /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`;
    chrome.runtime.sendMessage({ type: 'ui.safari_open_drawer_on_url', url }, () => {
      window.close();
    });
  };

  return (
    <div className="vi-root">
      <style>{PANEL_CSS}</style>
      <div className="vi-shell">
        <div className="vi-header">
          <div className="vi-brand">
            <span className="vi-logo">V</span>
            <div className="vi-title-wrap">
              <span className="vi-title">VoiceInput Safari 助手</span>
              <span className="vi-conn">
                <span className={`vi-dot ${snapshot?.connection.state ?? 'disconnected'}`} />
                {snapshot?.connection.state === 'connected'
                  ? '本地 Helper 已连接'
                  : '等待连接本地 Helper'}
              </span>
            </div>
          </div>
        </div>

        <div className="vi-body">
          {isWebPage ? (
            <div className="vi-card">
              <h4 className="vi-card-title">当前网页已就绪</h4>
              <p className="vi-card-text">{tab?.title || tab?.url}</p>
              <button
                type="button"
                className="vi-btn vi-btn-primary"
                style={{ width: '100%' }}
                onClick={handleToggleDrawer}
              >
                展开右侧语音助手抽屉
              </button>
              {statusMsg && (
                <p className="vi-hint" style={{ marginTop: 6 }}>
                  {statusMsg}
                </p>
              )}
            </div>
          ) : (
            <div className="vi-card vi-card-info">
              <h4 className="vi-card-title">当前为 Safari 起始页 / 空白页</h4>
              <p className="vi-card-text">
                Safari
                不允许在起始页注入右侧浮层。请选择或输入一个网页，打开后即可直接使用右侧语音助手抽屉：
              </p>
              <div className="vi-chips" style={{ marginBottom: 8 }}>
                {QUICK_SITES.map((s) => (
                  <button
                    key={s.url}
                    type="button"
                    className="vi-chip"
                    onClick={() => handleOpenUrl(s.url)}
                  >
                    打开 {s.label}
                  </button>
                ))}
              </div>
              <div style={{ display: 'flex', gap: 6 }}>
                <input
                  className="vi-input"
                  placeholder="输入网址，如 douyin.com"
                  value={customUrl}
                  onChange={(e) => setCustomUrl(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') handleOpenUrl(customUrl);
                  }}
                />
                <button
                  type="button"
                  className="vi-btn vi-btn-primary"
                  onClick={() => handleOpenUrl(customUrl)}
                >
                  前往
                </button>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};

const rootEl = document.getElementById('root');
if (rootEl) {
  createRoot(rootEl).render(
    <React.StrictMode>
      <SafariPopupApp />
    </React.StrictMode>,
  );
}
