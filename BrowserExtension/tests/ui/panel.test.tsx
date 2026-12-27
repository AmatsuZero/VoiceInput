import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PanelStateSnapshot } from '../../src/shared/background/session-store';
import {
  CURRENT_DISCLAIMER_VERSION,
  createDefaultSettings,
} from '../../src/shared/policy/settings-store';
import type { PanelClientBridge } from '../../src/shared/ui/bridge';
import { adaptBrowserBridgeToControlPanel } from '../../src/shared/ui/control-bridge-adapter';
import { PanelApp } from '../../src/shared/ui/PanelApp';

function makeSnapshot(overrides: Partial<PanelStateSnapshot> = {}): PanelStateSnapshot {
  return {
    browserType: 'chrome',
    connection: { state: 'connected', kind: 'local-ws', endpoint: 'ws://127.0.0.1:19210/ws' },
    helperVersion: '0.1.0',
    availableAgents: [
      { id: 'claude-code', label: 'Claude Code', ready: true },
      { id: 'codex', label: 'Codex', ready: true },
    ],
    voiceAvailable: true,
    pairingChallenge: null,
    pendingExternalRequest: null,
    serviceStatus: { state: 'healthy', voiceAvailable: true },
    otherWindowBusy: null,
    task: null,
    voice: {
      active: false,
      partialText: '',
      finalText: null,
      finalSeq: 0,
      audioLevel: 0,
      lastError: null,
    },
    settings: {
      ...createDefaultSettings(),
      disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
      disclaimerAcceptedAt: Date.now(),
    },
    ...overrides,
  };
}

function makeMockBridge(initial: PanelStateSnapshot) {
  let current = initial;
  const listeners = new Set<(snap: PanelStateSnapshot) => void>();

  const emit = (next: PanelStateSnapshot) => {
    current = next;
    for (const l of listeners) l(next);
  };

  const bridge: PanelClientBridge = {
    getSnapshot: vi.fn(async () => current),
    subscribe: (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    getCurrentTab: vi.fn(async () => ({
      tabId: 10,
      windowId: 1,
      url: 'https://www.douyin.com/search/mrbeast',
      title: '抖音搜索',
    })),
    acceptDisclaimer: vi.fn(async () => {
      const next: PanelStateSnapshot = {
        ...current,
        settings: {
          ...current.settings,
          disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
          disclaimerAcceptedAt: Date.now(),
        },
      };
      emit(next);
      return next;
    }),
    updateSettings: vi.fn(async (patch) => {
      const next: PanelStateSnapshot = {
        ...current,
        settings: { ...current.settings, ...patch },
      };
      emit(next);
      return next;
    }),
    reconnect: vi.fn(async () => true),
    confirmPair: vi.fn(async () => {}),
    respondExternalRequest: vi.fn(async () => ({ ok: true })),
    startTask: vi.fn(async () => ({ ok: true })),
    cancelTask: vi.fn(async () => {}),
    respondApproval: vi.fn(async () => {}),
    resumeTakeover: vi.fn(async () => {}),
    startVoice: vi.fn(async () => ({ ok: true })),
    stopVoice: vi.fn(async () => {}),
  };

  return { bridge, emit };
}

describe('PanelApp UI flows', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('maps browser state and preserves the host approval decision through the shared bridge', async () => {
    const { bridge } = makeMockBridge(
      makeSnapshot({
        task: {
          taskId: 'task-browser',
          sessionId: 'session-browser',
          windowId: 1,
          prompt: '总结网页',
          agentId: 'claude-code',
          phase: 'done',
          allowedTabIds: [10],
          agentCreatedTabIds: [],
          steps: [{ stepId: 'step-1', summary: '读取网页', status: 'done', updatedAt: 10 }],
          mcpLogs: [],
          pendingApproval: null,
          pendingTakeover: null,
          message: '已读取',
          errorCode: null,
          recoverable: false,
          startedAt: 1,
        },
      }),
    );
    const control = adaptBrowserBridgeToControlPanel(bridge);

    expect(await control.getSnapshot()).toMatchObject({
      availableAgents: [{ available: true }, { available: true }],
      task: {
        phase: 'completed',
        statusText: '已读取',
        undoTier: 'tier3_manual_only',
        canRollback: false,
        steps: [{ id: 'step-1', title: '读取网页', status: 'done', timestamp: 10 }],
      },
    });
    render(<PanelApp bridge={bridge} />);
    expect(await screen.findByTestId('task-timeline')).toHaveTextContent('读取网页');
    expect(await screen.findByTestId('browser-manual-undo')).toHaveTextContent('撤销');
    await control.decideApproval('approval-browser', 'deny');
    expect(bridge.respondApproval).toHaveBeenCalledWith('approval-browser', 'reject');
  });

  it('requires explicit checkbox agreement on first-run DisclaimerGate before unlocking panel', async () => {
    const initial = makeSnapshot({
      settings: { ...createDefaultSettings(), disclaimerAcceptedVersion: null },
    });
    const { bridge } = makeMockBridge(initial);

    render(<PanelApp bridge={bridge} />);
    await screen.findByTestId('disclaimer-gate');
    expect(screen.getByTestId('control-panel-browser')).toBeInTheDocument();

    const acceptBtn = screen.getByTestId('disclaimer-accept-btn') as HTMLButtonElement;
    expect(acceptBtn.disabled).toBe(true);

    fireEvent.click(screen.getByTestId('disclaimer-checkbox'));
    expect(acceptBtn.disabled).toBe(false);

    fireEvent.click(acceptBtn);
    await screen.findByTestId('idle-welcome');
    expect(bridge.acceptDisclaimer).toHaveBeenCalledTimes(1);
  });

  it('runs 2-second cancelable auto-send countdown on voice final transcript and respects cancel button', async () => {
    const initial = makeSnapshot();
    const { bridge, emit } = makeMockBridge(initial);

    render(<PanelApp bridge={bridge} />);
    await screen.findByTestId('idle-welcome');

    vi.useFakeTimers();

    // Emit final voice transcript -> countdown bar appears
    act(() => {
      emit({
        ...initial,
        voice: {
          active: false,
          partialText: '',
          finalText: '帮我打开抖音找 MrBeast 最火的视频',
          finalSeq: 1,
          audioLevel: 0,
          lastError: null,
        },
      });
    });

    expect(screen.getByTestId('voice-countdown-bar')).toBeInTheDocument();
    expect((screen.getByTestId('prompt-input') as HTMLTextAreaElement).value).toBe(
      '帮我打开抖音找 MrBeast 最火的视频',
    );

    // Cancel auto-send before 2s elapses
    fireEvent.click(screen.getByTestId('cancel-countdown-btn'));
    expect(screen.queryByTestId('voice-countdown-bar')).not.toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(bridge.startTask).not.toHaveBeenCalled();

    // Emit a second final transcript and let the 2s countdown complete
    act(() => {
      emit({
        ...initial,
        voice: {
          active: false,
          partialText: '',
          finalText: '总结当前页面重点',
          finalSeq: 2,
          audioLevel: 0,
          lastError: null,
        },
      });
    });

    act(() => {
      vi.advanceTimersByTime(2100);
    });
    expect(bridge.startTask).toHaveBeenCalledWith({
      prompt: '总结当前页面重点',
      agentId: 'claude-code',
      windowId: 1,
    });
  });

  it('cancels voice auto-send when the connection drops during the countdown', async () => {
    const snapshot = makeSnapshot();
    const { bridge, emit } = makeMockBridge(snapshot);
    render(<PanelApp bridge={bridge} />);
    await screen.findByTestId('idle-welcome');
    vi.useFakeTimers();
    const heard = {
      ...snapshot,
      voice: { ...snapshot.voice, finalSeq: 1, finalText: '查看当前页面' },
    };
    act(() => emit(heard));
    expect(screen.getByTestId('voice-countdown-bar')).toBeInTheDocument();
    act(() => emit({ ...heard, connection: { ...heard.connection, state: 'disconnected' } }));
    act(() => vi.advanceTimersByTime(3000));
    expect(screen.queryByTestId('voice-countdown-bar')).not.toBeInTheDocument();
    expect(bridge.startTask).not.toHaveBeenCalled();
  });

  it('renders high-risk approval card, human takeover card, and invokes bridge actions', async () => {
    const initial = makeSnapshot({
      task: {
        taskId: 't1',
        sessionId: 's1',
        windowId: 1,
        prompt: '发送周报',
        agentId: 'claude-code',
        phase: 'waiting_approval',
        allowedTabIds: [10],
        agentCreatedTabIds: [],
        steps: [{ stepId: 's1', summary: '已填写周报', status: 'done', updatedAt: Date.now() }],
        mcpLogs: [
          {
            id: 'm1',
            toolName: 'browser.snapshot',
            status: 'done',
            durationMs: 80,
            timestamp: Date.now(),
          },
        ],
        pendingApproval: {
          requestId: 'apr_1',
          taskId: 't1',
          cmdId: 'cmd_1',
          riskLevel: 'high',
          domain: 'company.feishu.cn',
          actionSummary: '点击「确认发送」提交周报',
          impactNote: '此操作会对外发送群消息',
        },
        pendingTakeover: null,
        message: null,
        errorCode: null,
        recoverable: false,
        startedAt: Date.now(),
      },
    });
    const { bridge, emit } = makeMockBridge(initial);

    render(<PanelApp bridge={bridge} />);
    await screen.findByTestId('approval-card');

    fireEvent.click(screen.getByTestId('approve-once-btn'));
    expect(bridge.respondApproval).toHaveBeenCalledWith('apr_1', 'approve');

    // Switch to takeover state
    act(() => {
      emit({
        ...initial,
        task: {
          ...initial.task!,
          phase: 'waiting_takeover',
          pendingApproval: null,
          pendingTakeover: {
            taskId: 't1',
            reason: '检测到滑块人机验证，请手动完成',
            domain: 'www.douyin.com',
          },
        },
      });
    });

    await screen.findByTestId('takeover-card');
    fireEvent.click(screen.getByTestId('resume-takeover-btn'));
    expect(bridge.resumeTakeover).toHaveBeenCalledTimes(1);
  });

  it('shows disconnect manual reconnect card, single-instance busy banner, and settings domain controls', async () => {
    const initial = makeSnapshot({
      connection: { state: 'failed', kind: 'local-ws', lastError: '本地 Helper 未启动' },
      otherWindowBusy: {
        taskId: 't_other',
        clientInstanceId: 'other_c',
        browserType: 'safari',
        windowId: 3,
        summary: '查知乎热榜',
      },
    });
    const { bridge } = makeMockBridge(initial);

    render(<PanelApp bridge={bridge} />);
    await screen.findByTestId('disconnect-card');
    expect(screen.getByTestId('other-window-busy-card')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('manual-reconnect-btn'));
    expect(bridge.reconnect).toHaveBeenCalledTimes(1);

    // Open settings drawer and quick-add current domain to blacklist
    fireEvent.click(screen.getByTestId('toggle-settings-btn'));
    await screen.findByTestId('settings-drawer');
    expect(screen.getByTestId('persistent-disclaimer')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('quick-add-current-domain'));
    await waitFor(() => {
      expect(bridge.updateSettings).toHaveBeenCalledWith({
        blacklistDomains: ['www.douyin.com'],
      });
    });
  });

  it('renders external MCP authorization card for universal clients (Manus/Workbuddy/Doubao) and invokes accept/reject', async () => {
    const initial = makeSnapshot({
      pendingExternalRequest: {
        taskId: 'task_ext_1',
        sessionId: 'extsess_1',
        clientName: 'Manus Desktop',
        goal: '帮我在抖音搜索 MrBeast 最火视频',
      },
    });
    const { bridge } = makeMockBridge(initial);

    render(<PanelApp bridge={bridge} />);
    const card = await screen.findByTestId('external-mcp-request-card');
    expect(card.textContent).toContain('Manus Desktop');
    expect(card.textContent).toContain('帮我在抖音搜索 MrBeast 最火视频');

    fireEvent.click(screen.getByTestId('external-mcp-accept-btn'));
    expect(bridge.respondExternalRequest).toHaveBeenCalledWith('task_ext_1', true, 1);

    fireEvent.click(screen.getByTestId('external-mcp-reject-btn'));
    expect(bridge.respondExternalRequest).toHaveBeenCalledWith('task_ext_1', false, 1);
  });
});
