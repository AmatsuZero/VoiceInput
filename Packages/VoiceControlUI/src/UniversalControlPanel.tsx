import type React from 'react';
import { useEffect, useState } from 'react';
import { CheckpointFallbackCard } from './components/CheckpointFallbackCard';
import { ControlPanelFrame } from './components/ControlPanelFrame';
import { ControlStepList } from './components/ControlStepList';
import { ManualEditGuardDialog } from './components/ManualEditGuardDialog';
import { PreviewCompareCard } from './components/PreviewCompareCard';
import type { ControlPanelBridge, ControlPanelSnapshot } from './types';

export interface UniversalControlPanelProps {
  bridge: ControlPanelBridge;
  initialMode?: 'compact' | 'drawer';
  hostSettingsSlot?: React.ReactNode;
}

export const UniversalControlPanel: React.FC<UniversalControlPanelProps> = ({
  bridge,
  initialMode = 'compact',
  hostSettingsSlot,
}) => {
  const [snapshot, setSnapshot] = useState<ControlPanelSnapshot | null>(null);
  const [mode, setMode] = useState<'compact' | 'drawer'>(initialMode);
  const [promptInput, setPromptInput] = useState('');
  const [inlineError, setInlineError] = useState<string | null>(null);
  const [showSettings, setShowSettings] = useState(false);
  const [dismissedManualGuard, setDismissedManualGuard] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    void bridge.getSnapshot().then((next) => {
      if (active) setSnapshot(next);
    });
    const unsub = bridge.subscribe((next) => {
      if (active) setSnapshot(next);
    });
    return () => {
      active = false;
      unsub();
    };
  }, [bridge]);

  const switchMode = (nextMode: 'compact' | 'drawer') => {
    setMode(nextMode);
    bridge.setDisplayMode?.(nextMode);
  };

  if (!snapshot) {
    return (
      <ControlPanelFrame host="hud" mode="compact">
        <div className="vcu-compact-bar">
          <span className="vcu-pulse vcu-pulse--off" />
          <div className="vcu-compact-meta">
            <div className="vcu-compact-title">正在连接 VoiceInput 控制中心…</div>
          </div>
        </div>
      </ControlPanelFrame>
    );
  }

  const task = snapshot.task;
  const target = snapshot.activeTarget;
  const isRunning = Boolean(
    task &&
      (task.phase === 'running' ||
        task.phase === 'waiting_approval' ||
        task.phase === 'waiting_checkpoint_decision'),
  );
  const isStopping = task?.phase === 'stopping_host_op';
  const showManualGuard = Boolean(
    task?.manualEditGuard && dismissedManualGuard !== task.manualEditGuard.checkpointId,
  );

  // Auto-expand to drawer when user decision or completed preview requires attention
  const effectiveMode: 'compact' | 'drawer' =
    task &&
    (task.pendingApproval ||
      task.checkpointFallback ||
      showManualGuard ||
      task.phase === 'completed')
      ? 'drawer'
      : mode;

  const handleSubmit = async (event?: React.FormEvent) => {
    event?.preventDefault();
    const trimmed = promptInput.trim();
    if (!trimmed || !target || isRunning || isStopping) return;
    setInlineError(null);
    const res = await bridge.startTask({
      appId: target.appId,
      prompt: trimmed,
      agentId: snapshot.selectedAgentId || undefined,
    });
    if (res.ok) {
      setPromptInput('');
    } else {
      setInlineError(res.message ?? '无法启动任务，请确认目标应用已打开且已连接。');
    }
  };

  const handleRollback = async (force = false) => {
    if (!task) return;
    setInlineError(null);
    const res = await bridge.rollbackTask(task.taskId, { force });
    if (!res.ok && res.code !== 'POST_TASK_MANUAL_EDIT') {
      setInlineError(res.message ?? '回滚未能完成，请在目标应用内手动按 ⌘Z 恢复。');
    }
  };

  if (effectiveMode === 'compact') {
    const pulseClass = isStopping
      ? 'vcu-pulse--warn'
      : isRunning
        ? 'vcu-pulse--running'
        : snapshot.connectionState === 'connected'
          ? ''
          : 'vcu-pulse--off';

    return (
      <ControlPanelFrame host="hud" mode="compact" testId="hud-compact-bar">
        <div className="vcu-compact-bar">
          <span className={`vcu-pulse ${pulseClass}`} />
          <div className="vcu-compact-meta">
            <div className="vcu-compact-title">
              {target ? target.displayName : '未选择控制目标'}
              {target?.documentName ? ` · ${target.documentName}` : ''}
            </div>
            <div className="vcu-compact-sub">
              {isStopping
                ? '正在等待宿主应用完成当前原子操作…'
                : (task?.statusText ??
                  (snapshot.connectionState === 'connected'
                    ? '待命 · 语音或点击展开下达指令'
                    : '控制中心未连接'))}
            </div>
          </div>

          {isRunning && task && (
            <button
              type="button"
              className="vcu-btn vcu-btn--danger"
              onClick={() => void bridge.stopTask(task.taskId)}
              data-testid="compact-stop-btn"
            >
              ■ 停止
            </button>
          )}
          <button
            type="button"
            className="vcu-btn"
            onClick={() => switchMode('drawer')}
            data-testid="expand-drawer-btn"
          >
            展开
          </button>
        </div>
      </ControlPanelFrame>
    );
  }

  return (
    <ControlPanelFrame host="hud" fill testId="hud-drawer">
      <div className="vcu-header">
        <div className="vcu-header-left">
          <select
            aria-label="选择目标应用"
            className="vcu-select"
            value={target?.appId ?? ''}
            onChange={(e) => void bridge.selectTarget(e.target.value)}
          >
            {snapshot.availableTargets.map((item) => (
              <option key={item.appId} value={item.appId}>
                {item.displayName}
              </option>
            ))}
          </select>
          <span
            className={`vcu-badge ${
              snapshot.connectionState === 'connected' ? 'vcu-badge--ok' : 'vcu-badge--warn'
            }`}
          >
            {snapshot.connectionState === 'connected' ? '已连接' : '连接中'}
          </span>
        </div>
        <div style={{ display: 'flex', gap: 4 }}>
          {hostSettingsSlot && (
            <button
              type="button"
              className="vcu-btn vcu-btn--ghost"
              onClick={() => setShowSettings((prev) => !prev)}
            >
              设置
            </button>
          )}
          <button
            type="button"
            className="vcu-btn vcu-btn--ghost"
            onClick={() => switchMode('compact')}
            data-testid="collapse-compact-btn"
          >
            收起
          </button>
        </div>
      </div>

      <div className="vcu-body">
        {showSettings && hostSettingsSlot ? (
          hostSettingsSlot
        ) : (
          <>
            {target && (
              <div className="vcu-card">
                <div className="vcu-card-title">
                  <span>{target.documentName ?? target.displayName}</span>
                  <span className="vcu-badge">{target.connected ? '在线' : '待启动'}</span>
                </div>
                {target.selectionSummary && (
                  <div style={{ fontSize: 11.5, color: 'var(--vi-text-muted)' }}>
                    当前选中：{target.selectionSummary}
                  </div>
                )}
              </div>
            )}

            {isStopping && (
              <div className="vcu-card vcu-card--warn" data-testid="stopping-host-op-banner">
                <div className="vcu-card-title">正在停止当前任务</div>
                <div style={{ fontSize: 12 }}>
                  已中止 Agent
                  后续调用，正在等待宿主应用安全收尾当前原子操作，收尾前暂不可发起新任务。
                </div>
              </div>
            )}

            {task?.pendingApproval && (
              <div className="vcu-card vcu-card--warn" data-testid="approval-card">
                <div className="vcu-card-title">
                  <span>{task.pendingApproval.title}</span>
                  <span className="vcu-badge vcu-badge--warn">需确认</span>
                </div>
                <div style={{ fontSize: 12 }}>{task.pendingApproval.summary}</div>
                <div className="vcu-actions">
                  <button
                    type="button"
                    className="vcu-btn"
                    onClick={() =>
                      void bridge.decideApproval(task.pendingApproval!.approvalId, 'deny')
                    }
                  >
                    拒绝
                  </button>
                  <button
                    type="button"
                    className="vcu-btn vcu-btn--primary"
                    onClick={() =>
                      void bridge.decideApproval(task.pendingApproval!.approvalId, 'allow')
                    }
                  >
                    允许执行
                  </button>
                </div>
              </div>
            )}

            {task?.checkpointFallback && (
              <CheckpointFallbackCard
                prompt={task.checkpointFallback}
                onCancel={() => void bridge.decideCheckpointFallback(task.taskId, 'cancel')}
                onContinueWithoutRollback={() =>
                  void bridge.decideCheckpointFallback(task.taskId, 'continue_manual_undo')
                }
              />
            )}

            {task && showManualGuard && task.manualEditGuard && (
              <ManualEditGuardDialog
                prompt={task.manualEditGuard}
                onKeepManualEdits={() =>
                  setDismissedManualGuard(task.manualEditGuard!.checkpointId)
                }
                onForceRollback={() => {
                  setDismissedManualGuard(task.manualEditGuard!.checkpointId);
                  void handleRollback(true);
                }}
              />
            )}

            {task &&
              (task.phase === 'completed' || task.phase === 'rolled_back' || task.preview) && (
                <PreviewCompareCard
                  preview={task.preview}
                  undoTier={task.undoTier}
                  canRollback={task.canRollback}
                  isBusy={isRunning || isStopping}
                  isRolledBack={task.phase === 'rolled_back'}
                  onRollback={() => void handleRollback(false)}
                />
              )}

            {task && task.steps.length > 0 && (
              <div className="vcu-card">
                <div className="vcu-card-title">
                  <span>执行轨迹</span>
                  {isRunning && (
                    <button
                      type="button"
                      className="vcu-btn vcu-btn--danger"
                      onClick={() => void bridge.stopTask(task.taskId)}
                      data-testid="drawer-stop-btn"
                    >
                      ■ 停止
                    </button>
                  )}
                </div>
                <ControlStepList host="hud" steps={task.steps} />
              </div>
            )}

            {(inlineError || task?.errorMessage) && (
              <div className="vcu-card vcu-card--danger" data-testid="inline-error">
                {inlineError ?? task?.errorMessage}
              </div>
            )}
          </>
        )}
      </div>

      <form className="vcu-composer" onSubmit={(e) => void handleSubmit(e)}>
        <button
          type="button"
          className={`vcu-btn ${snapshot.voiceRecording ? 'vcu-btn--danger' : ''}`}
          disabled={isStopping}
          onClick={() => void bridge.toggleVoiceInput()}
          title="语音输入"
        >
          {snapshot.voiceRecording ? '录音中' : '语音'}
        </button>
        <input
          className="vcu-input"
          type="text"
          value={promptInput}
          disabled={isRunning || isStopping}
          placeholder={isStopping ? '等待当前操作安全收尾…' : '说出或输入你想对当前应用执行的操作…'}
          onFocus={() => bridge.setInputFocus?.(true)}
          onBlur={() => bridge.setInputFocus?.(false)}
          onChange={(e) => setPromptInput(e.target.value)}
          data-testid="composer-input"
        />
        <button
          type="submit"
          className="vcu-btn vcu-btn--primary"
          disabled={!promptInput.trim() || isRunning || isStopping || !target}
          data-testid="composer-submit-btn"
        >
          发送
        </button>
      </form>
    </ControlPanelFrame>
  );
};
