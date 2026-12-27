import { ControlPanelFrame, VoiceComposer } from '@voiceinput/voice-control-ui';
import type React from 'react';
import { useEffect, useMemo, useState } from 'react';
import type { PanelStateSnapshot } from '../background/session-store';
import { CURRENT_DISCLAIMER_VERSION } from '../policy/settings-store';
import type { ActiveTabDisplay, PanelClientBridge } from './bridge';
import { ApprovalAndTakeoverCards } from './components/ApprovalAndTakeoverCards';
import { DisclaimerGate } from './components/DisclaimerGate';
import { HeaderBar } from './components/HeaderBar';
import { SettingsDrawer } from './components/SettingsDrawer';
import { StatusBanners } from './components/StatusBanners';
import { TaskTimeline } from './components/TaskTimeline';
import { adaptBrowserBridgeToControlPanel, toControlSnapshot } from './control-bridge-adapter';

interface PanelAppProps {
  bridge: PanelClientBridge;
  onCollapseDrawer?: () => void;
}

const QUICK_PROMPTS = [
  '帮我打开抖音，找 MrBeast 播放量最高的视频',
  '总结当前页面的核心内容',
  '提取当前页面的主要链接和标题',
];

export const PanelApp: React.FC<PanelAppProps> = ({ bridge, onCollapseDrawer }) => {
  const [snapshot, setSnapshot] = useState<PanelStateSnapshot | null>(null);
  const [currentTab, setCurrentTab] = useState<ActiveTabDisplay | null>(null);
  const windowId = currentTab?.windowId ?? 0;
  const controlBridge = useMemo(
    () => adaptBrowserBridgeToControlPanel(bridge, () => windowId),
    [bridge, windowId],
  );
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
      <ControlPanelFrame host="browser" testId="control-panel-browser">
        <div className="vi-body">
          <div className="vi-card">正在加载 VoiceInput 浏览器助手…</div>
        </div>
      </ControlPanelFrame>
    );
  }

  const disclaimerAccepted =
    snapshot.settings.disclaimerAcceptedVersion === CURRENT_DISCLAIMER_VERSION;
  const shared = toControlSnapshot(snapshot);
  const isConnected = shared.connectionState === 'connected';
  const task = shared.task;
  const browserTask = snapshot.task;
  const isTaskActive = Boolean(
    task &&
      (task.phase === 'running' ||
        task.phase === 'waiting_approval' ||
        task.phase === 'waiting_takeover'),
  );

  const handleSubmitPrompt = async (prompt: string) => {
    setInlineError(null);
    const res = await controlBridge.startTask({
      appId: 'browser',
      prompt,
      agentId: shared.selectedAgentId,
    });
    if (!res.ok) {
      setInlineError(res.message ?? '无法启动任务，请检查本地连接和站点访问规则。');
    }
  };

  return (
    <ControlPanelFrame host="browser" fill testId="control-panel-browser">
      <HeaderBar
        connection={snapshot.connection}
        availableAgents={snapshot.availableAgents}
        selectedAgentId={snapshot.settings.preferredAgentId}
        onSelectAgent={(agentId) => void controlBridge.selectAgent(agentId)}
        showSettings={showSettings}
        onToggleSettings={() => setShowSettings((v) => !v)}
        onCollapseDrawer={onCollapseDrawer}
      />

      {!disclaimerAccepted ? (
        <DisclaimerGate
          onAccept={async () => {
            const next = await bridge.acceptDisclaimer();
            setSnapshot(next);
          }}
        />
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

            {task && browserTask ? (
              <>
                <TaskTimeline
                  task={task}
                  browserTask={browserTask}
                  onStop={() => void controlBridge.stopTask(task.taskId)}
                  onRetryPrompt={(p) => void handleSubmitPrompt(p)}
                />
                <ApprovalAndTakeoverCards
                  approval={task.pendingApproval ?? null}
                  takeover={browserTask.pendingTakeover}
                  onRespondApproval={(reqId, decision) => {
                    if (decision === 'takeover') void bridge.respondApproval(reqId, decision);
                    else
                      void controlBridge.decideApproval(
                        reqId,
                        decision === 'approve' ? 'allow' : 'deny',
                      );
                  }}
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
                  <span className="vi-hint">当前页：{currentTab.title || currentTab.url}</span>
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
            quickPrompts={
              !task || task.phase === 'completed' || task.phase === 'stopped' ? QUICK_PROMPTS : []
            }
            listeningPrompt="请说出你想让浏览器完成的任务…"
            placeholder="用自然语言描述想在当前页面完成的任务，或点击下方「语音输入」…"
          />
        </>
      )}
    </ControlPanelFrame>
  );
};
