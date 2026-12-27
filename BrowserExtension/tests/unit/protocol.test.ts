import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  MAX_MESSAGE_BYTES,
  PROTOCOL_VERSION,
  PayloadTooLargeError,
  createEnvelope,
  parseEnvelope,
  serializeEnvelope,
  type AnyWireEnvelope,
} from '../../src/shared/protocol/schema';
import { NativeMessagingTransport, type NativePortLike } from '../../src/shared/protocol/native-transport';
import { LocalWSTransport, type WebSocketLike } from '../../src/shared/protocol/ws-transport';
import type { TransportStatus } from '../../src/shared/protocol/transport';

describe('protocol schema v1.0', () => {
  it('round-trips a valid task.start envelope', () => {
    const env = createEnvelope('task.start', {
      taskId: 'task_1',
      sessionId: 'sess_1',
      clientInstanceId: 'cli_chrome_1',
      windowId: 101,
      agentId: 'claude-code',
      prompt: '帮我打开抖音找 MrBeast 最火的视频',
      activeTabContext: { tabId: 7, url: 'https://www.douyin.com', title: '抖音' },
      allowedTabIds: [7],
    });

    const raw = serializeEnvelope(env);
    const parsed = parseEnvelope(raw);
    expect(parsed.protocolVersion).toBe(PROTOCOL_VERSION);
    expect(parsed.type).toBe('task.start');
    expect(parsed.payload).toEqual(env.payload);
  });

  it('rejects outbound payloads exceeding 800 KB (Chrome Native Messaging guard)', () => {
    const huge = 'A'.repeat(MAX_MESSAGE_BYTES + 1024);
    const env = createEnvelope('command.result', {
      cmdId: 'cmd_1',
      taskId: 'task_1',
      ok: true,
      payload: { imageBase64: huge },
    });

    expect(() => serializeEnvelope(env)).toThrowError(PayloadTooLargeError);
  });

  it('rejects unknown protocol version or unknown atomic action', () => {
    expect(() =>
      parseEnvelope({
        protocolVersion: '2.0',
        msgId: 'm1',
        timestamp: Date.now(),
        type: 'ping',
        payload: { clientInstanceId: 'c1' },
      }),
    ).toThrow(/Unsupported protocolVersion/);

    expect(() =>
      parseEnvelope({
        protocolVersion: '1.0',
        msgId: 'm2',
        timestamp: Date.now(),
        type: 'command.exec',
        payload: { cmdId: 'c', taskId: 't', action: 'run_shell', params: {} },
      }),
    ).toThrow(/Invalid command\.exec action/);
  });

  it('round-trips firefox browserType in hello and hello.ack envelopes', () => {
    const hello = createEnvelope('hello', {
      clientInstanceId: 'cli_firefox_1',
      browserType: 'firefox',
      extensionVersion: '0.1.0',
      capabilities: ['snapshot', 'screenshot'],
      windowIds: [42],
    });
    const parsedHello = parseEnvelope(serializeEnvelope(hello));
    expect(parsedHello.type).toBe('hello');
    expect(parsedHello.payload).toMatchObject({ browserType: 'firefox' });

    const ack = createEnvelope('hello.ack', {
      helperVersion: '0.1.0',
      protocolVersion: '1.0',
      availableAgents: [{ id: 'claude-code', label: 'Claude Code', ready: true }],
      voiceAvailable: true,
      activeTask: {
        taskId: 't_fx',
        clientInstanceId: 'cli_firefox_1',
        windowId: 42,
        browserType: 'firefox',
        summary: '在火狐侧边栏检索资料',
      },
    });
    const parsedAck = parseEnvelope(serializeEnvelope(ack));
    expect(parsedAck.type).toBe('hello.ack');
    expect((parsedAck.payload as { activeTask?: { browserType: string } }).activeTask?.browserType).toBe('firefox');
  });

  it('ships a compliant Firefox MV3 manifest with gecko settings, sidebar_action, and event-page scripts', () => {
    const dir = path.dirname(fileURLToPath(import.meta.url));
    const manifestPath = path.resolve(dir, '../../src/targets/firefox/manifest.json');
    const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));

    expect(manifest.manifest_version).toBe(3);
    expect(manifest.permissions).not.toContain('sidePanel');
    expect(manifest.permissions).toContain('nativeMessaging');
    expect(manifest.background?.scripts).toEqual(['background.js']);
    expect(manifest.background?.service_worker).toBeUndefined();
    expect(manifest.sidebar_action?.default_panel).toBe('sidebar.html');
    expect(manifest.browser_specific_settings?.gecko?.id).toBe('browser-extension@voiceinput.app');
    expect(manifest.browser_specific_settings?.gecko?.data_collection_permissions?.required).toEqual(['none']);
  });
});

describe('NativeMessagingTransport', () => {
  it('connects via connectNative, validates outbound size, and dispatches inbound messages', async () => {
    const msgListeners: Array<(m: unknown) => void> = [];
    const disconnectListeners: Array<() => void> = [];
    const posted: unknown[] = [];

    const fakePort: NativePortLike = {
      postMessage: (m) => posted.push(m),
      disconnect: vi.fn(),
      onMessage: { addListener: (cb) => msgListeners.push(cb) },
      onDisconnect: { addListener: (cb) => disconnectListeners.push(cb) },
    };

    const received: AnyWireEnvelope[] = [];
    const statuses: TransportStatus[] = [];

    const transport = new NativeMessagingTransport(
      { connectNative: () => fakePort },
      {
        onMessage: (e) => received.push(e),
        onStatusChange: (s) => statuses.push(s),
      },
    );

    expect(await transport.connect()).toBe(true);
    expect(transport.getStatus().state).toBe('connected');

    const hello = createEnvelope('hello', {
      clientInstanceId: 'c1',
      browserType: 'safari',
      extensionVersion: '0.1.0',
      capabilities: ['snapshot', 'screenshot'],
      windowIds: [1],
    });
    await transport.send(hello);
    expect(posted).toHaveLength(1);

    const ack = createEnvelope('hello.ack', {
      helperVersion: '0.1.0',
      protocolVersion: '1.0',
      availableAgents: [{ id: 'claude-code', label: 'Claude Code', ready: true }],
      voiceAvailable: true,
    });
    msgListeners[0](ack);
    expect(received).toHaveLength(1);
    expect(received[0].type).toBe('hello.ack');

    disconnectListeners[0]();
    expect(transport.getStatus().state).toBe('failed');
  });
});

describe('LocalWSTransport', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function createFakeSocket(shouldOpen: boolean): WebSocketLike & {
    triggerClose: () => void;
    triggerMessage: (data: string) => void;
    sent: string[];
  } {
    const sent: string[] = [];
    let readyState = 0;
    const sock: WebSocketLike & {
      triggerClose: () => void;
      triggerMessage: (data: string) => void;
      sent: string[];
    } = {
      get readyState() {
        return readyState;
      },
      sent,
      send: (d) => sent.push(d),
      close: () => {
        readyState = 3;
        sock.onclose?.({ code: 1000 });
      },
      onopen: null,
      onmessage: null,
      onerror: null,
      onclose: null,
      triggerClose: () => {
        readyState = 3;
        sock.onclose?.({ code: 1006 });
      },
      triggerMessage: (data: string) => {
        sock.onmessage?.({ data });
      },
    };

    queueMicrotask(() => {
      if (shouldOpen) {
        readyState = 1;
        sock.onopen?.({});
      } else {
        readyState = 3;
        sock.onerror?.({});
      }
    });

    return sock;
  }

  it('probes default port pool in order and connects to first available port', async () => {
    const triedUrls: string[] = [];
    const statuses: TransportStatus[] = [];

    const transport = new LocalWSTransport(
      { onMessage: () => {}, onStatusChange: (s) => statuses.push(s) },
      {
        clientInstanceId: 'c_chrome',
        heartbeatMs: 0,
        wsFactory: (url) => {
          triedUrls.push(url);
          return createFakeSocket(url.includes(':19211'));
        },
      },
    );

    const ok = await transport.connect();
    expect(ok).toBe(true);
    expect(triedUrls).toEqual(['ws://127.0.0.1:19210/ws', 'ws://127.0.0.1:19211/ws']);
    expect(transport.getStatus().endpoint).toBe('ws://127.0.0.1:19211/ws');
    transport.disconnect();
  });

  it('respects customPort override when specified', async () => {
    const triedUrls: string[] = [];
    const transport = new LocalWSTransport(
      { onMessage: () => {}, onStatusChange: () => {} },
      {
        clientInstanceId: 'c_chrome',
        customPort: 24567,
        heartbeatMs: 0,
        wsFactory: (url) => {
          triedUrls.push(url);
          return createFakeSocket(true);
        },
      },
    );

    expect(await transport.connect()).toBe(true);
    expect(triedUrls).toEqual(['ws://127.0.0.1:24567/ws']);
    transport.disconnect();
  });

  it('stops reconnecting after 3 bounded backoff attempts (1s -> 2s -> 4s) and transitions to failed', async () => {
    let activeSock: ReturnType<typeof createFakeSocket> | null = null;
    let calls = 0;
    const statuses: TransportStatus[] = [];

    const transport = new LocalWSTransport(
      { onMessage: () => {}, onStatusChange: (s) => statuses.push(s) },
      {
        clientInstanceId: 'c_chrome',
        ports: [19210],
        backoffMs: [1000, 2000, 4000],
        heartbeatMs: 0,
        wsFactory: () => {
          calls += 1;
          const sock = createFakeSocket(calls === 1);
          if (calls === 1) activeSock = sock;
          return sock;
        },
      },
    );

    expect(await transport.connect()).toBe(true);
    expect(activeSock).not.toBeNull();

    // Simulate unexpected disconnect
    activeSock!.triggerClose();
    expect(transport.getStatus().state).toBe('reconnecting');
    expect(transport.getStatus().attempt).toBe(1);

    await vi.advanceTimersByTimeAsync(1000); // attempt 1 fails -> schedules attempt 2 (2000ms)
    expect(transport.getStatus().attempt).toBe(2);

    await vi.advanceTimersByTimeAsync(2000); // attempt 2 fails -> schedules attempt 3 (4000ms)
    expect(transport.getStatus().attempt).toBe(3);

    await vi.advanceTimersByTimeAsync(4000); // attempt 3 fails -> stops and enters failed
    expect(transport.getStatus().state).toBe('failed');
    expect(calls).toBe(4); // 1 initial + 3 retries

    // Advancing further must NOT trigger a 4th reconnect
    await vi.advanceTimersByTimeAsync(30000);
    expect(calls).toBe(4);
  });

  it('switches to pairing state on pair.challenge and back to connected on hello.ack', async () => {
    let activeSock: ReturnType<typeof createFakeSocket> | null = null;
    const received: AnyWireEnvelope[] = [];

    const transport = new LocalWSTransport(
      { onMessage: (e) => received.push(e), onStatusChange: () => {} },
      {
        clientInstanceId: 'c_chrome',
        ports: [19210],
        heartbeatMs: 0,
        wsFactory: () => {
          activeSock = createFakeSocket(true);
          return activeSock;
        },
      },
    );

    await transport.connect();
    activeSock!.triggerMessage(
      serializeEnvelope(
        createEnvelope('pair.challenge', { code: '482913', helperFingerprint: 'fp_local_1' }),
      ),
    );
    expect(transport.getStatus().state).toBe('pairing');

    activeSock!.triggerMessage(
      serializeEnvelope(
        createEnvelope('hello.ack', {
          helperVersion: '0.1.0',
          protocolVersion: '1.0',
          availableAgents: [{ id: 'claude-code', label: 'Claude Code', ready: true }],
          voiceAvailable: true,
        }),
      ),
    );
    expect(transport.getStatus().state).toBe('connected');
    expect(received).toHaveLength(2);
    transport.disconnect();
  });
});
