import '@testing-library/jest-dom/vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ControlPanelBridge, ControlPanelSnapshot } from '../src/types';
import { UniversalControlPanel } from '../src/UniversalControlPanel';

afterEach(() => {
  cleanup();
});

function createMockBridge(snapshot: ControlPanelSnapshot): ControlPanelBridge {
  return {
    getSnapshot: vi.fn().mockResolvedValue(snapshot),
    subscribe: vi.fn().mockReturnValue(() => {}),
    selectTarget: vi.fn().mockResolvedValue(undefined),
    selectAgent: vi.fn().mockResolvedValue(undefined),
    startTask: vi.fn().mockResolvedValue({ ok: true }),
    stopTask: vi.fn().mockResolvedValue(undefined),
    rollbackTask: vi.fn().mockResolvedValue({ ok: true }),
    decideApproval: vi.fn().mockResolvedValue(undefined),
    decideCheckpointFallback: vi.fn().mockResolvedValue(undefined),
    toggleVoiceInput: vi.fn().mockResolvedValue(undefined),
    setInputFocus: vi.fn(),
    setDisplayMode: vi.fn(),
  };
}

const baseSnapshot: ControlPanelSnapshot = {
  connectionState: 'connected',
  availableTargets: [
    {
      appId: 'blender',
      displayName: 'Blender',
      documentName: 'studio_scene.blend',
      undoTier: 'tier2_checkpoint',
      connected: true,
    },
  ],
  activeTarget: {
    appId: 'blender',
    displayName: 'Blender',
    documentName: 'studio_scene.blend',
    undoTier: 'tier2_checkpoint',
    connected: true,
  },
  availableAgents: [{ id: 'codex', label: 'Codex CLI', available: true }],
  selectedAgentId: 'codex',
  voiceRecording: false,
  task: null,
};

describe('UniversalControlPanel', () => {
  it('renders compact bar by default and invokes stopTask on running task', async () => {
    const bridge = createMockBridge({
      ...baseSnapshot,
      task: {
        taskId: 'task-1',
        appId: 'blender',
        phase: 'running',
        statusText: '正在调整三点布光…',
        undoTier: 'tier2_checkpoint',
        canRollback: false,
        steps: [],
      },
    });

    render(<UniversalControlPanel bridge={bridge} initialMode="compact" />);
    const stopBtn = await screen.findByTestId('compact-stop-btn');
    fireEvent.click(stopBtn);
    expect(bridge.stopTask).toHaveBeenCalledWith('task-1');
  });

  it('auto-expands completed task with preview compare and one-click rollback', async () => {
    const bridge = createMockBridge({
      ...baseSnapshot,
      task: {
        taskId: 'task-2',
        appId: 'blender',
        phase: 'completed',
        statusText: '已完成布光调整',
        undoTier: 'tier2_checkpoint',
        canRollback: true,
        checkpointId: 'cp-1',
        steps: [{ id: 's1', title: '调整主光源角度', status: 'done', timestamp: 1 }],
        preview: {
          beforeDataUrl: 'data:image/png;base64,AAAA',
          afterDataUrl: 'data:image/png;base64,BBBB',
          afterSummary: '已添加暖色主光并切换 EEVEE 预览',
        },
      },
    });

    render(<UniversalControlPanel bridge={bridge} initialMode="compact" />);
    const rollbackBtn = await screen.findByTestId('one-click-rollback-btn');
    expect(screen.getByTestId('undo-tier-badge')).toHaveTextContent('安全快照一键回滚');
    fireEvent.click(rollbackBtn);
    await waitFor(() => {
      expect(bridge.rollbackTask).toHaveBeenCalledWith('task-2', { force: false });
    });
  });

  it('shows honest manual-only undo badge and hides one-click rollback for Tier-3', async () => {
    const bridge = createMockBridge({
      ...baseSnapshot,
      task: {
        taskId: 'task-3',
        appId: 'figma',
        phase: 'completed',
        statusText: '已完成图层命名',
        undoTier: 'tier3_manual_only',
        canRollback: false,
        steps: [],
      },
    });

    render(<UniversalControlPanel bridge={bridge} initialMode="drawer" />);
    expect(await screen.findByTestId('undo-tier-badge')).toHaveTextContent(
      '手动撤销模式 · 请按 ⌘Z',
    );
    expect(screen.queryByTestId('one-click-rollback-btn')).not.toBeInTheDocument();
  });

  it('renders checkpoint fallback choices and calls decideCheckpointFallback', async () => {
    const bridge = createMockBridge({
      ...baseSnapshot,
      task: {
        taskId: 'task-4',
        appId: 'blender',
        phase: 'waiting_checkpoint_decision',
        statusText: '等待快照策略确认',
        undoTier: 'tier2_checkpoint',
        canRollback: false,
        steps: [],
        checkpointFallback: {
          taskId: 'task-4',
          reasonCode: 'CHECKPOINT_TOO_LARGE',
          message: '当前工程体积超过 500MB，无法创建自动快照。',
        },
      },
    });

    render(<UniversalControlPanel bridge={bridge} initialMode="compact" />);
    const continueBtn = await screen.findByTestId('checkpoint-continue-manual-btn');
    fireEvent.click(continueBtn);
    expect(bridge.decideCheckpointFallback).toHaveBeenCalledWith('task-4', 'continue_manual_undo');
  });

  it('renders POST_TASK_MANUAL_EDIT confirmation dialog and calls force rollback', async () => {
    const bridge = createMockBridge({
      ...baseSnapshot,
      task: {
        taskId: 'task-5',
        appId: 'blender',
        phase: 'completed',
        statusText: '任务已完成',
        undoTier: 'tier2_checkpoint',
        canRollback: true,
        checkpointId: 'cp-5',
        steps: [],
        manualEditGuard: {
          taskId: 'task-5',
          checkpointId: 'cp-5',
          message: '检测到你在 AI 完成后手动修改过文档，是否连同你的修改一并回退？',
        },
      },
    });

    render(<UniversalControlPanel bridge={bridge} initialMode="compact" />);
    const forceBtn = await screen.findByTestId('manual-edit-force-rollback-btn');
    fireEvent.click(forceBtn);
    await waitFor(() => {
      expect(bridge.rollbackTask).toHaveBeenCalledWith('task-5', { force: true });
    });
  });

  it('locks composer input during stopping_host_op settling state', async () => {
    const bridge = createMockBridge({
      ...baseSnapshot,
      task: {
        taskId: 'task-6',
        appId: 'blender',
        phase: 'stopping_host_op',
        statusText: '正在等待宿主安全收尾',
        undoTier: 'tier2_checkpoint',
        canRollback: false,
        steps: [],
      },
    });

    render(<UniversalControlPanel bridge={bridge} initialMode="drawer" />);
    expect(await screen.findByTestId('stopping-host-op-banner')).toBeInTheDocument();
    expect(screen.getByTestId('composer-input')).toBeDisabled();
    expect(screen.getByTestId('composer-submit-btn')).toBeDisabled();
  });
});
