import React, { useEffect, useState } from 'react';
import { PANEL_CSS } from './styles';
import type { ActiveTabDisplay, PanelClientBridge } from './bridge';
import type { PanelStateSnapshot } from '../background/session-store';
import { CURRENT_DISCLAIMER_VERSION } from '../policy/settings-store';
import { HeaderBar } from './components/HeaderBar';
import { DisclaimerGate } from './components/DisclaimerGate';
import { StatusBanners } from './components/StatusBanners';
import { TaskTimeline } from './components/TaskTimeline';
import { ApprovalAndTakeoverCards } from './components/ApprovalAndTakeoverCards';
import { VoiceComposer } from './components/VoiceComposer';
import { SettingsDrawer } from './components/SettingsDrawer';

interface PanelAppProps {
  bridge: PanelClientBridge;
  onCollapseDrawer?: () => void;
}

export const PanelApp: React.FC<PanelAppProps> = ({ bridge, onCollapseDrawer }) => {
  const [snapshot, setSnapshot] = useState<PanelStateSnapshot | null>(null);
  const [currentTab, setCurrentTab] = useState<ActiveTabDisplay | null>(null);
  const [showSettings, setShowSettings] = useState(false);
  const [inlineError, setInlineError] = useState<string | null>(null);

  useEffect(() => {
    let mounted = true;
    void bridge.getSnapshot().then((s) => {
      if (mounted) setSnapshot(s);
    });
    void bridge.getCurrentTab().then((tab) => {
      if (mounted) setCurrentTab(tab);
    });
    const unsub = bridge.subscribe((next) => {
      if (mounted) setSnapshot(next);
    });
    return () => {
      mounted = false;
      unsub();
    };
  }, [bridge]);

  if (!snapshot) {
    return (
      <div className="vi-root">
        <style>{PANEL_CSS}</style>
        <div className="vi-shell">
          <div className="vi-body">
            <div className="vi-card">正在加载 VoiceInput 浏览器助手…</div>
          </div>
        </div>
      </div>
    );
  }

  const disclaimerAccepted =
    snapshot.settings.disclaimerAcceptedVersion === CURRENT_DISCLAIMER_VERSION;
  const isConnected = snapshot.connection.state === 'connected';
  const task = snapshot.task;
  const isTaskActive = Boolean(
    task &&
      (task.phase === 'running' ||
        task.phase === 'waiting_approval' ||
        task.phase === 'waiting_takeover'),
  );
  const windowId = currentTab?.windowId ?? 0;

  const handleSubmitPrompt = async (prompt: string) => {
    setInlineError(null);
    const res = await bridge.startTask({
      prompt,
      agentId: snapshot.settings.preferredAgentId,
      windowId,
    });
    if (!res.ok) {
      setInlineError(res.message ?? '无法启动任务，请检查本地连接和站点访问规则。');
    }
  };

  return (
    <div className="vi-root" style={{ height: '100%', width: '100%' }}>
      <style>{PANEL_CSS}</style>
      <div className="vi-shell">
        <HeaderBar
          connection={snapshot.connection}
          availableAgents={snapshot.availableAgents}
          selectedAgentId={snapshot.settings.preferredAgentId}
          onSelectAgent={(agentId) => void bridge.updateSettings({ preferredAgentId: agentId })}
          showSettings={showSettings}
          onToggleSettings={() => setShowSettings((v) => !v)}
          onCollapseDrawer={onCollapseDrawer}
        />

        {!disclaimerAccepted ? (
          <DisclaimerGate onAccept={async () => {
            const next = await bridge.acceptDisclaimer();
            setSnapshot(next);
          }} />
        ) : showSettings ? (
          <SettingsDrawer
            settings={snapshot.settings}
            connection={snapshot.connection}
            currentTabUrl={currentTab?.url}
            onUpdateSettings={async (patch) => {
              const next = await bridge.updateSettings(patch);
              setSnapshot(next);
            }}
            onReconnect={() => void bridge.reconnect()}
          />
        ) : (
          <>
            <main className="vi-body">
              <StatusBanners
                snapshot={snapshot}
                onReconnect={() => void bridge.reconnect()}
                onConfirmPair={(code, accepted) => void bridge.confirmPair(code, accepted)}
                onRespondExternalRequest={(taskId, accepted) => {
                  setInlineError(null);
                  if (!bridge.respondExternalRequest) return;
                  void bridge.respondExternalRequest(taskId, accepted, windowId).then((res) => {
                    if (!res.ok) {
                      setInlineError(res.message ?? '无法授权外部 MCP 会话，请检查当前标签页规则。');
                    }
                  });
                }}
              />

              {inlineError && (
                <div className="vi-card vi-card-danger" data-testid="inline-error">
                  <p className="vi-card-text" style={{ margin: 0, color: '#b91c1c' }}>
                    {inlineError}
                  </p>
                </div>
              )}

              {task ? (
                <>
                  <TaskTimeline
                    task={task}
                    onStop={() => void bridge.cancelTask()}
                    onRetryPrompt={(p) => void handleSubmitPrompt(p)}
                  />
                  <ApprovalAndTakeoverCards
                    approval={task.pendingApproval}
                    takeover={task.pendingTakeover}
                    onRespondApproval={(reqId, dec) => void bridge.respondApproval(reqId, dec)}
                    onResumeTakeover={() => void bridge.resumeTakeover()}
                  />
                </>
              ) : (
                <div className="vi-card" data-testid="idle-welcome">
                  <h4 className="vi-card-title">用自然语言让本地 Agent 帮你操作浏览器</h4>
                  <p className="vi-card-text">
                    支持在当前真实登录的标签页中执行多步搜索、筛选与提取；所有任务仅由本面板发起，遇到表单提交、发消息、支付或人机验证会自动暂停等你确认。
                  </p>
                  {currentTab?.url && (
                    <span className="vi-hint">
                      当前页：{currentTab.title || currentTab.url}
                    </span>
                  )}
                </div>
              )}
            </main>

            <VoiceComposer
              voice={snapshot.voice}
              voiceAvailable={snapshot.voiceAvailable}
              voiceAutoSendMode={snapshot.settings.voiceAutoSendMode}
              disabled={!isConnected || Boolean(snapshot.otherWindowBusy)}
              isTaskActive={isTaskActive}
              onStartVoice={() => void bridge.startVoice(windowId)}
              onStopVoice={() => void bridge.stopVoice(windowId)}
              onSubmitPrompt={(p) => void handleSubmitPrompt(p)}
              onCancelTask={() => void bridge.cancelTask()}
              showQuickChips={!task || task.phase === 'done' || task.phase === 'stopped'}
            />
          </>
        )}
      </div>
    </div>
  );
};
