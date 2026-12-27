import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import { spawn, type ChildProcess } from 'node:child_process';
import path from 'node:path';
import WebSocket from 'ws';
import { LocalWSTransport, type WebSocketLike } from '../../src/shared/protocol/ws-transport';
import { ServiceCoordinator } from '../../src/shared/background/service-coordinator';
import { SettingsStore } from '../../src/shared/policy/settings-store';
import type { TabExecutionAdapter } from '../../src/shared/background/command-router';

const TEST_PORT = 19299;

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

function makeStubAdapter(): TabExecutionAdapter {
  return {
    getTab: async (tabId) => ({ tabId, windowId: 1, url: 'https://www.douyin.com', title: '抖音' }),
    getActiveTab: async () => ({ tabId: 7, windowId: 1, url: 'https://www.douyin.com', title: '抖音' }),
    openTab: async (url) => ({ tabId: 8, windowId: 1, url, title: 'Opened' }),
    switchTab: async () => {},
    closeTab: async () => {},
    navigateTab: async () => {},
    goBack: async () => {},
    captureVisibleTab: async () => 'data:image/jpeg;base64,OK',
    inspectElementRef: async () => undefined,
    executeInTab: async () => ({ ok: true, payload: {} }),
  };
}

async function waitFor(predicate: () => boolean, timeoutMs = 4000): Promise<void> {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    if (predicate()) return;
    await new Promise((r) => setTimeout(r, 40));
  }
  throw new Error('Timed out waiting for condition');
}

describe('Real loopback E2E: ServiceCoordinator <-> mock-rpc-helper', () => {
  let serverProc: ChildProcess | null = null;

  beforeAll(async () => {
    const serverPath = path.resolve(process.cwd(), 'tools/mock-rpc-helper/server.ts');
    serverProc = spawn(process.execPath, ['--experimental-strip-types', serverPath], {
      env: { ...process.env, MOCK_RPC_PORT: String(TEST_PORT) },
      stdio: ['ignore', 'pipe', 'pipe'],
    });

    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('mock-rpc-helper startup timeout')), 5000);
      serverProc!.stdout?.on('data', (chunk) => {
        if (chunk.toString('utf8').includes('listening on')) {
          clearTimeout(timer);
          resolve();
        }
      });
      serverProc!.on('exit', (code) => {
        clearTimeout(timer);
        reject(new Error(`mock-rpc-helper exited early with code ${code}`));
      });
    });
  });

  afterAll(() => {
    if (serverProc && !serverProc.killed) {
      serverProc.kill('SIGTERM');
    }
  });

  it('completes handshake, voice transcript relay, Douyin demo task, high-risk approval flow, and takeover flow over real WebSocket', async () => {
    const settingsStore = new SettingsStore(makeMemoryStorage());
    const coord = new ServiceCoordinator({
      browserType: 'chrome',
      settingsStore,
      adapter: makeStubAdapter(),
      transportFactory: {
        createTransports: (settings, callbacks) => [
          new LocalWSTransport(callbacks, {
            clientInstanceId: settings.clientInstanceId,
            customPort: TEST_PORT,
            heartbeatMs: 0,
            wsFactory: (url) => new WebSocket(url) as unknown as WebSocketLike,
          }),
        ],
      },
    });

    await coord.init();
    await waitFor(() => coord.getSnapshot().helperVersion === '0.1.0-mock');
    expect(coord.getSnapshot().voiceAvailable).toBe(true);
    expect(coord.getSnapshot().availableAgents.map((a) => a.id)).toContain('claude-code');

    // Accept disclaimer first
    await coord.acceptDisclaimer();

    // 1. Voice relay E2E
    const vRes = await coord.startVoice(1);
    expect(vRes.ok).toBe(true);
    await waitFor(() => coord.getSnapshot().voice.finalSeq === 1);
    expect(coord.getSnapshot().voice.finalText).toContain('MrBeast');

    // 2. Standard multi-step Douyin task E2E
    const t1 = await coord.startTask({
      prompt: '帮我打开抖音找 MrBeast 最火的视频',
      windowId: 1,
    });
    expect(t1.ok).toBe(true);
    await waitFor(() => coord.getSnapshot().task?.phase === 'done');
    expect(coord.getSnapshot().task?.steps.length).toBeGreaterThanOrEqual(2);
    expect(coord.getSnapshot().task?.mcpLogs.length).toBeGreaterThanOrEqual(2);

    // 3. High-risk approval flow E2E
    const t2 = await coord.startTask({ prompt: '帮我发送本周周报', windowId: 1 });
    expect(t2.ok).toBe(true);
    await waitFor(() => coord.getSnapshot().task?.phase === 'waiting_approval');
    const reqId = coord.getSnapshot().task!.pendingApproval!.requestId;
    await coord.respondApproval(reqId, 'approve');
    await waitFor(() => coord.getSnapshot().task?.phase === 'done');

    // 4. CAPTCHA / login human takeover flow E2E
    const t3 = await coord.startTask({ prompt: '继续完成登录验证', windowId: 1 });
    expect(t3.ok).toBe(true);
    await waitFor(() => coord.getSnapshot().task?.phase === 'waiting_takeover');
    await coord.resumeTakeover();
    await waitFor(() => coord.getSnapshot().task?.phase === 'done');
  });
});
