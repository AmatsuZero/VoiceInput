import { describe, it, expect, vi } from 'vitest';
import { SessionStore } from '../../src/shared/background/session-store';
import {
  CommandRouter,
  type TabExecutionAdapter,
} from '../../src/shared/background/command-router';
import { ServiceCoordinator } from '../../src/shared/background/service-coordinator';
import { PolicyEngine } from '../../src/shared/policy/policy-engine';
import {
  CURRENT_DISCLAIMER_VERSION,
  SettingsStore,
  createDefaultSettings,
} from '../../src/shared/policy/settings-store';
import { createEnvelope, MAX_MESSAGE_BYTES, type AnyWireEnvelope } from '../../src/shared/protocol/schema';
import type { HelperTransport, TransportStatus } from '../../src/shared/protocol/transport';

function makeMemoryStorage() {
  const map = new Map<string, unknown>();
  return {
    async get(keys: string[]) {
      const out: Record<string, unknown> = {};
      for (const k of keys) if (map.has(k)) out[k] = map.get(k);
      return out;
    },
    async set(items: Record<string, unknown>) {
      for (const [k, v] of Object.entries(items)) map.set(k, v);
    },
  };
}

function makeFakeAdapter(overrides: Partial<TabExecutionAdapter> = {}): TabExecutionAdapter {
  return {
    getTab: vi.fn(async (tabId) => ({
      tabId,
      windowId: 1,
      url: 'https://www.douyin.com',
      title: '抖音',
    })),
    getActiveTab: vi.fn(async () => ({
      tabId: 10,
      windowId: 1,
      url: 'https://www.douyin.com',
      title: '抖音',
    })),
    openTab: vi.fn(async (url) => ({ tabId: 22, windowId: 1, url, title: 'New Tab' })),
    switchTab: vi.fn(async () => {}),
    closeTab: vi.fn(async () => {}),
    navigateTab: vi.fn(async () => {}),
    goBack: vi.fn(async () => {}),
    captureVisibleTab: vi.fn(async () => 'data:image/jpeg;base64,SMALL_OK'),
    inspectElementRef: vi.fn(async () => undefined),
    executeInTab: vi.fn(async () => ({ ok: true, payload: { clicked: true } })),
    ...overrides,
  };
}

describe('CommandRouter & SessionStore', () => {
  it('opens a new tab, adds it to allowedTabIds & agentCreatedTabIds, and allows closing agent-created tabs', async () => {
    const settings = {
      ...createDefaultSettings(),
      disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
    };
    const store = new SessionStore('chrome', settings);
    store.startTask({
      taskId: 't1',
      sessionId: 's1',
      windowId: 1,
      prompt: 'test',
      agentId: 'claude-code',
      initialTabId: 10,
    });
    const adapter = makeFakeAdapter();
    const router = new CommandRouter(new PolicyEngine(), store, adapter);

    const openRes = await router.handleCommand({
      cmdId: 'c1',
      taskId: 't1',
      action: 'open_tab',
      params: { url: 'https://www.douyin.com/search/mrbeast' },
    });
    expect(openRes.ok).toBe(true);
    expect(store.getAllowedTabIds().has(22)).toBe(true);
    expect(store.getAgentCreatedTabIds().has(22)).toBe(true);

    const closeRes = await router.handleCommand({
      cmdId: 'c2',
      taskId: 't1',
      action: 'close_tab',
      tabId: 22,
      params: {},
    });
    expect(closeRes.ok).toBe(true);
    expect(store.getAllowedTabIds().has(22)).toBe(false);
  });

  it('pauses on high-risk click, resumes and executes when user approves', async () => {
    const settings = {
      ...createDefaultSettings(),
      disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
    };
    const store = new SessionStore('chrome', settings);
    store.startTask({
      taskId: 't1',
      sessionId: 's1',
      windowId: 1,
      prompt: 'send report',
      agentId: 'claude-code',
      initialTabId: 10,
    });
    const adapter = makeFakeAdapter({
      inspectElementRef: vi.fn(async () => ({
        tag: 'button',
        text: '确认发送',
        isSubmitButton: true,
      })),
    });
    const router = new CommandRouter(new PolicyEngine(), store, adapter);

    const pendingPromise = router.handleCommand({
      cmdId: 'c_send',
      taskId: 't1',
      action: 'click',
      tabId: 10,
      params: { ref: 42 },
    });

    // Wait a tick for approval card to surface
    await new Promise((r) => setTimeout(r, 0));
    const snap = store.getSnapshot();
    expect(snap.task?.phase).toBe('waiting_approval');
    expect(snap.task?.pendingApproval?.cmdId).toBe('c_send');

    router.resolveApproval(snap.task!.pendingApproval!.requestId, 'approve');
    const result = await pendingPromise;
    expect(result.ok).toBe(true);
    expect(adapter.executeInTab).toHaveBeenCalledWith(10, 'click', { ref: 42 });
  });

  it('returns PAYLOAD_TOO_LARGE when screenshot exceeds 800 KB guard', async () => {
    const settings = {
      ...createDefaultSettings(),
      disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
    };
    const store = new SessionStore('chrome', settings);
    store.startTask({
      taskId: 't1',
      sessionId: 's1',
      windowId: 1,
      prompt: 'shot',
      agentId: 'claude-code',
      initialTabId: 10,
    });
    const adapter = makeFakeAdapter({
      captureVisibleTab: vi.fn(async () => 'X'.repeat(MAX_MESSAGE_BYTES)),
    });
    const router = new CommandRouter(new PolicyEngine(), store, adapter);
    const res = await router.handleCommand({
      cmdId: 'c_shot',
      taskId: 't1',
      action: 'screenshot',
      tabId: 10,
      params: {},
    });
    expect(res.ok).toBe(false);
    expect(res.error?.code).toBe('PAYLOAD_TOO_LARGE');
  });

  it('transitions to waiting_takeover when content script detects CAPTCHA', async () => {
    const settings = {
      ...createDefaultSettings(),
      disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
    };
    const store = new SessionStore('chrome', settings);
    store.startTask({
      taskId: 't1',
      sessionId: 's1',
      windowId: 1,
      prompt: 'open douyin',
      agentId: 'claude-code',
      initialTabId: 10,
    });
    const adapter = makeFakeAdapter({
      executeInTab: vi.fn(async () => ({
        ok: false,
        captchaDetected: { reason: '检测到滑块人机验证', domain: 'www.douyin.com' },
      })),
    });
    const router = new CommandRouter(new PolicyEngine(), store, adapter);
    const res = await router.handleCommand({
      cmdId: 'c_snap',
      taskId: 't1',
      action: 'snapshot',
      tabId: 10,
      params: {},
    });
    expect(res.ok).toBe(false);
    expect(res.error?.code).toBe('TAKEOVER_REQUIRED');
    expect(store.getSnapshot().task?.phase).toBe('waiting_takeover');
  });
});

describe('ServiceCoordinator end-to-end handshake and single-instance busy banner', () => {
  it('sends hello on connect, processes hello.ack with other-window activeTask, and enforces disclaimer before startTask', async () => {
    const sent: AnyWireEnvelope[] = [];
    let emitMsg!: (e: AnyWireEnvelope) => void;
    let emitStatus!: (s: TransportStatus) => void;

    const fakeTransport: HelperTransport = {
      kind: 'local-ws',
      connect: async () => {
        emitStatus({ state: 'connected', kind: 'local-ws', endpoint: 'ws://127.0.0.1:19210/ws' });
        return true;
      },
      disconnect: () => {},
      send: async (env) => {
        sent.push(env);
      },
      getStatus: () => ({ state: 'connected', kind: 'local-ws' }),
    };

    const settingsStore = new SettingsStore(makeMemoryStorage());
    const coord = new ServiceCoordinator({
      browserType: 'chrome',
      settingsStore,
      adapter: makeFakeAdapter(),
      transportFactory: {
        createTransports: (_settings, cbs) => {
          emitMsg = cbs.onMessage;
          emitStatus = cbs.onStatusChange;
          return [fakeTransport];
        },
      },
    });

    await coord.init();
    expect(sent[0].type).toBe('hello');

    emitMsg(
      createEnvelope('hello.ack', {
        helperVersion: '0.1.0',
        protocolVersion: '1.0',
        availableAgents: [{ id: 'claude-code', label: 'Claude Code', ready: true }],
        voiceAvailable: true,
        activeTask: {
          taskId: 'other_t',
          clientInstanceId: 'other_browser',
          browserType: 'safari',
          windowId: 8,
          summary: '正在查知乎热榜',
        },
      }),
    );

    await new Promise((r) => setTimeout(r, 0));
    expect(coord.getSnapshot().otherWindowBusy?.browserType).toBe('safari');

    // Before accepting disclaimer, startTask must be blocked
    const denied = await coord.startTask({ prompt: '打开抖音', windowId: 1 });
    expect(denied.ok).toBe(false);
    expect(denied.errorCode).toBe('DISCLAIMER_REQUIRED');

    // After accepting disclaimer, startTask succeeds and sends task.start
    await coord.acceptDisclaimer();
    const ok = await coord.startTask({ prompt: '打开抖音', windowId: 1 });
    expect(ok.ok).toBe(true);
    expect(sent.some((m) => m.type === 'task.start')).toBe(true);
  });
});
