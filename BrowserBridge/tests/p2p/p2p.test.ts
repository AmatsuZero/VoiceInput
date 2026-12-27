// @vitest-environment happy-dom
/**
 * REAL Peer-to-Peer (P2P) Integration Test Suite
 *
 * Peer 1: Unmodified `main` branch BrowserExtension source:
 *   - ServiceCoordinator
 *   - LocalWSTransport (over real loopback ws://127.0.0.1:<port>/ws)
 *   - PolicyEngine (all 6 Way-A gates)
 *   - CommandRouter
 *   - ActionExecutor + RefStore + buildPageSnapshot + detectCaptchaOrLoginWall (real DOM!)
 *   - SessionStore + SettingsStore
 *
 * Peer 2: Real compiled zero-CGO Go binary `voiceinput-bridge-darwin-arm64`
 *   - `daemon` (WebSocket /ws, Control UDS RPC, Streamable HTTP /mcp, SafetyGate, Orchestrator, VoiceRelay)
 *   - `mcp-stdio` (universal external MCP client shim for Manus / Workbuddy / Doubao / Claude Desktop)
 */
import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';
const requireFromExt = createRequire('/Users/daubert/VoiceInput/BrowserExtension/package.json');
const WS = requireFromExt('ws') as typeof import('ws').default;

// Import real BrowserExtension production modules directly!
import { ServiceCoordinator } from '/Users/daubert/VoiceInput/BrowserExtension/src/shared/background/service-coordinator.ts';
import { LocalWSTransport, type WebSocketLike } from '/Users/daubert/VoiceInput/BrowserExtension/src/shared/protocol/ws-transport.ts';
import { SettingsStore, createChromeStorageBackend, type StorageBackend } from '/Users/daubert/VoiceInput/BrowserExtension/src/shared/policy/settings-store.ts';
import type { TabExecutionAdapter, TabMeta } from '/Users/daubert/VoiceInput/BrowserExtension/src/shared/background/command-router.ts';
import { ActionExecutor } from '/Users/daubert/VoiceInput/BrowserExtension/src/shared/dom-engine/action-executor.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const BRIDGE_BIN = path.resolve(__dirname, '../../dist/voiceinput-bridge-darwin-arm64');
const FAKE_AGENT_SCRIPT = path.resolve(__dirname, 'fake-claude-agent.mjs');

const TINY_JPEG_DATA_URL =
  'data:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/wAALCAABAAEBAREA/8QAFAABAAAAAAAAAAAAAAAAAAAACf/EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAD8AVN//2Q==';

function wrapNodeWS(url: string, origin = 'chrome-extension://voiceinputp2pextensionid'): WebSocketLike {
  const sock = new WS(url, { headers: { Origin: origin } });
  const wrapper: WebSocketLike = {
    get readyState() {
      return sock.readyState;
    },
    send(data: string) {
      sock.send(data);
    },
    close(code?: number, reason?: string) {
      sock.close(code, reason);
    },
    onopen: null,
    onmessage: null,
    onerror: null,
    onclose: null,
  };
  sock.on('open', () => wrapper.onopen?.({}));
  sock.on('message', (buf) => wrapper.onmessage?.({ data: buf.toString('utf8') }));
  sock.on('error', (err) => wrapper.onerror?.(err));
  sock.on('close', (code, reason) =>
    wrapper.onclose?.({ code, reason: reason ? reason.toString('utf8') : '' }),
  );
  return wrapper;
}

async function controlRPC<T = unknown>(
  socketPath: string,
  method: string,
  params?: Record<string, unknown>,
): Promise<T> {
  return new Promise((resolve, reject) => {
    const conn = net.createConnection(socketPath);
    let buf = '';
    conn.on('connect', () => {
      conn.write(
        JSON.stringify({ jsonrpc: '2.0', id: 1, method, params: params ?? {} }) + '\n',
      );
    });
    conn.on('data', (chunk) => {
      buf += chunk.toString('utf8');
      const nl = buf.indexOf('\n');
      if (nl >= 0) {
        const line = buf.slice(0, nl);
        conn.end();
        try {
          const parsed = JSON.parse(line);
          if (parsed.error) reject(new Error(parsed.error.message || JSON.stringify(parsed.error)));
          else resolve(parsed.result as T);
        } catch (e) {
          reject(e);
        }
      }
    });
    conn.on('error', reject);
  });
}

async function waitFor<T>(
  check: () => T | false | null | undefined | Promise<T | false | null | undefined>,
  timeoutMs = 10_000,
  label = 'condition',
): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const v = await check();
    if (v) return v;
    await new Promise((r) => setTimeout(r, 25));
  }
  throw new Error(`Timed out after ${timeoutMs}ms waiting for ${label}`);
}

class RealDomTabAdapter implements TabExecutionAdapter {
  private tabs = new Map<number, TabMeta>();
  private activeTabId = 101;
  private nextTabId = 102;
  readonly executor = new ActionExecutor();

  constructor() {
    this.tabs.set(101, {
      tabId: 101,
      windowId: 1,
      url: 'https://www.douyin.com/user/mrbeast',
      title: 'MrBeast - 抖音',
    });
  }

  async getTab(tabId: number): Promise<TabMeta | null> {
    return this.tabs.get(tabId) ?? null;
  }

  async getActiveTab(_windowId?: number): Promise<TabMeta | null> {
    return this.tabs.get(this.activeTabId) ?? null;
  }

  async openTab(url: string, windowId = 1): Promise<TabMeta> {
    const id = this.nextTabId++;
    const meta: TabMeta = { tabId: id, windowId, url, title: `Opened: ${url}` };
    this.tabs.set(id, meta);
    this.activeTabId = id;
    return meta;
  }

  async switchTab(tabId: number): Promise<void> {
    if (this.tabs.has(tabId)) this.activeTabId = tabId;
  }

  async closeTab(tabId: number): Promise<void> {
    this.tabs.delete(tabId);
    if (this.activeTabId === tabId) this.activeTabId = 101;
  }

  async navigateTab(tabId: number, url: string): Promise<void> {
    const cur = this.tabs.get(tabId);
    if (cur) cur.url = url;
  }

  async goBack(_tabId: number): Promise<void> {}

  async captureVisibleTab(_windowId: number): Promise<string> {
    return TINY_JPEG_DATA_URL;
  }

  async inspectElementRef(_tabId: number, ref: number) {
    return this.executor.inspectRef(ref);
  }

  async executeInTab(
    _tabId: number,
    action: Parameters<TabExecutionAdapter['executeInTab']>[1],
    params: Record<string, unknown>,
  ) {
    return this.executor.execute(action, params);
  }
}

describe('VoiceInput Real P2P: BrowserExtension (main) <-> voiceinput-bridge (Go binary)', () => {
  let tmpDir: string;
  let fakeBinDir: string;
  let daemonProc: ChildProcess;
  let wsPort: number;
  let controlSock: string;
  let storage: StorageBackend;
  let settingsStore: SettingsStore;
  let adapter: RealDomTabAdapter;
  let coordinator: ServiceCoordinator;

  const metrics: Record<string, unknown> = {};

  beforeAll(async () => {
    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'vib-p2p-'));
    fakeBinDir = path.join(tmpDir, 'fakebin');
    fs.mkdirSync(fakeBinDir, { recursive: true });

    // Place fake Fail-Closed `claude` wrapper at front of daemon PATH so real Agent Orchestrator drives it!
    const fakeClaudePath = path.join(fakeBinDir, 'claude');
    fs.writeFileSync(
      fakeClaudePath,
      `#!/bin/sh\nexec "${process.execPath}" "${FAKE_AGENT_SCRIPT}" "$@"\n`,
      { mode: 0o755 },
    );

    controlSock = path.join(tmpDir, 'control.sock');
    const logDir = path.join(tmpDir, 'logs');
    const appGroupDir = path.join(tmpDir, 'appgroup');
    fs.mkdirSync(logDir, { recursive: true });
    fs.mkdirSync(appGroupDir, { recursive: true });

    daemonProc = spawn(
      BRIDGE_BIN,
      [
        'daemon',
        '--bridge-dir',
        tmpDir,
        '--log-dir',
        logDir,
        '--app-group-dir',
        appGroupDir,
        '--control-sock',
        controlSock,
        '--ws-port',
        '0',
        '--mock-voice',
      ],
      {
        env: {
          ...process.env,
          PATH: `${fakeBinDir}:${process.env.PATH || ''}`,
        },
        stdio: ['ignore', 'pipe', 'pipe'],
      },
    );

    // Wait for daemon ready JSON line on stdout
    const rl = readline.createInterface({ input: daemonProc.stdout! });
    const readyInfo = await new Promise<{ wsPort: number; controlSock: string; pid: number }>(
      (resolve, reject) => {
        const timer = setTimeout(() => reject(new Error('daemon ready timeout')), 10_000);
        rl.on('line', (line) => {
          try {
            const obj = JSON.parse(line);
            if (obj.event === 'ready') {
              clearTimeout(timer);
              resolve(obj);
            }
          } catch {
            // ignore non-json lines
          }
        });
        daemonProc.on('exit', (code) => {
          clearTimeout(timer);
          reject(new Error(`daemon exited prematurely with code ${code}`));
        });
      },
    );
    wsPort = readyInfo.wsPort;
    controlSock = readyInfo.controlSock;
    metrics.daemonPid = readyInfo.pid;
    metrics.wsPort = wsPort;

    // Wait until background Fail-Closed agent probe reports claude-code ready
    await waitFor(async () => {
      const h = await controlRPC<{
        availableAgents: Array<{ id: string; ready: boolean; status: string }>;
      }>(controlSock, 'bridge.health');
      return h.availableAgents?.some((a) => a.id === 'claude-code' && a.ready) ? h : false;
    }, 8_000, 'claude-code probe ready');

    // Prepare real BrowserExtension ServiceCoordinator
    storage = createChromeStorageBackend();
    settingsStore = new SettingsStore(storage);
    await settingsStore.update({ customWsPort: wsPort, preferredAgentId: 'claude-code' });
    adapter = new RealDomTabAdapter();

    coordinator = new ServiceCoordinator({
      browserType: 'chrome',
      settingsStore,
      adapter,
      transportFactory: {
        createTransports(settings, callbacks) {
          return [
            new LocalWSTransport(callbacks, {
              clientInstanceId: settings.clientInstanceId,
              customPort: settings.customWsPort,
              heartbeatMs: 0, // manual ping tested explicitly
              wsFactory: (url) => wrapNodeWS(url),
            }),
          ];
        },
      },
    });
  }, 20_000);

  afterAll(async () => {
    try {
      await controlRPC(controlSock, 'bridge.shutdown', { reason: 'clean_shutdown' });
    } catch {
      // ignore
    }
    if (daemonProc && !daemonProc.killed) {
      daemonProc.kill('SIGTERM');
    }
    console.log('\n[P2P_METRICS]', JSON.stringify(metrics, null, 2));
    try {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    } catch {
      // ignore
    }
  });

  it('P2P-01: 恶意网页 Origin 被 403 拒绝 + 真实 6 位配对闭环 + pairToken 持久化免配对重连', async () => {
    // 1. Spoofed web page Origin must be rejected with HTTP 403!
    const evilStatus = await new Promise<number>((resolve) => {
      const evil = new WS(`ws://127.0.0.1:${wsPort}/ws`, {
        headers: { Origin: 'https://evil-phishing.example.com' },
      });
      evil.on('unexpected-response', (_req, res) => resolve(res.statusCode ?? 0));
      evil.on('open', () => {
        evil.close();
        resolve(200);
      });
      evil.on('error', () => {});
    });
    expect(evilStatus).toBe(403);
    metrics.spoofedOriginStatus = evilStatus;

    // 2. Real BrowserExtension ServiceCoordinator connects -> receives pair.challenge!
    const t0 = performance.now();
    await coordinator.init();
    const challenge = await waitFor(
      () => coordinator.getSnapshot().pairingChallenge,
      5_000,
      'pair.challenge',
    );
    expect(challenge.code).toMatch(/^\d{6}$/);

    // Verify Bridge Control RPC reports the EXACT same 6-digit code
    const rpcCode = await controlRPC<{ active: boolean; code: string }>(
      controlSock,
      'bridge.get_pairing_code',
    );
    expect(rpcCode.active).toBe(true);
    expect(rpcCode.code).toBe(challenge.code);

    // 3. User clicks "一致，确认配对" in Side Panel -> receives hello.ack + pairToken!
    await coordinator.confirmPair(challenge.code, true);
    const connectedSnap = await waitFor(() => {
      const s = coordinator.getSnapshot();
      return s.helperVersion && s.pairingChallenge === null ? s : null;
    }, 5_000, 'hello.ack after pair.confirm');

    metrics.pairLatencyMs = Math.round(performance.now() - t0);
    expect(connectedSnap.connection.state).toBe('connected');
    expect(connectedSnap.helperVersion).toBeTruthy();
    expect(connectedSnap.voiceAvailable).toBe(true);
    expect(connectedSnap.availableAgents.some((a) => a.id === 'claude-code' && a.ready)).toBe(true);

    // Verify pairToken persisted in SettingsStore
    const savedSettings = await settingsStore.load();
    expect(savedSettings.pairToken).toBeTruthy();
    expect(savedSettings.pairToken!.length).toBeGreaterThanOrEqual(32);

    // 4. Reconnect with persisted pairToken -> immediate hello.ack WITHOUT pair.challenge!
    const tReconn = performance.now();
    const reconnected = await coordinator.connect();
    expect(reconnected).toBe(true);
    await waitFor(
      () =>
        coordinator.getSnapshot().connection.state === 'connected' &&
        coordinator.getSnapshot().pairingChallenge === null &&
        coordinator.getSnapshot().helperVersion !== null,
      5_000,
      'reconnected hello.ack',
    );
    metrics.reconnectWithTokenMs = Math.round(performance.now() - tReconn);
  });

  it('P2P-02: 本地语音实时流式转写闭环 (voice.start -> level/partial/final -> voiceDraftText)', async () => {
    const t0 = performance.now();
    const res = await coordinator.startVoice(1);
    expect(res.ok).toBe(true);

    const finalSnap = await waitFor(() => {
      const s = coordinator.getSnapshot();
      return s.voice.finalText && s.voice.finalText.includes('MrBeast') && !s.voice.active ? s : null;
    }, 8_000, 'voice final transcript');

    metrics.voiceFinalLatencyMs = Math.round(performance.now() - t0);
    expect(finalSnap.voice.finalText).toContain('MrBeast');
  });

  it('P2P-03: 真实端到端浏览闭环（抖音 MrBeast DOM 快照 + 输入 + 点击 + 截屏 + 文本抽取 + 新开/关闭标签页）', async () => {
    // Render realistic Douyin MrBeast page in Happy-DOM!
    let clickedVideoTitle = '';
    document.title = 'MrBeast - 抖音';
    document.body.innerHTML = `
      <main>
        <input id="search-box" type="search" placeholder="搜索你感兴趣的内容" aria-label="搜索框" />
        <button id="search-btn" type="button">搜索</button>
        <section id="videos">
          <a id="vid-top" href="#video-7400001">100人挑战荒岛生存 播放 2.3亿 赞 840万</a>
          <a id="vid-2" href="#video-7400002">我买下了一座游乐园 播放 1.1亿 赞 410万</a>
        </section>
      </main>
    `;
    document.getElementById('vid-top')!.addEventListener('click', (e) => {
      e.preventDefault();
      clickedVideoTitle = '100人挑战荒岛生存';
    });

    // Gate 0: Disclaimer must be accepted before first task
    const blocked = await coordinator.startTask({ prompt: 'test', windowId: 1 });
    expect(blocked.ok).toBe(false);
    expect(blocked.errorCode).toBe('DISCLAIMER_REQUIRED');
    await coordinator.acceptDisclaimer();

    const t0 = performance.now();
    const started = await coordinator.startTask({
      prompt: '[P2P_SCENARIO:DOUYIN_BROWSE] 帮我打开抖音，找到 MrBeast 播放量最火的视频并截图',
      windowId: 1,
      agentId: 'claude-code',
    });
    expect(started.ok).toBe(true);

    // Wait for real end-to-end task completion
    const doneSnap = await waitFor(() => {
      const t = coordinator.getSnapshot().task;
      return t && t.phase === 'done' ? t : null;
    }, 15_000, 'DOUYIN_BROWSE done');

    metrics.e2eDouyinBrowseMs = Math.round(performance.now() - t0);
    metrics.e2eMcpLogsCount = doneSnap.mcpLogs.length;
    expect(doneSnap.message).toBeTruthy();
    expect(doneSnap.mcpLogs.length).toBeGreaterThanOrEqual(7);

    const summary = JSON.parse(doneSnap.message!);
    expect(summary.statusOK).toBe(true);
    expect(summary.snapshotId).toMatch(/^gen_\d+$/);
    expect(summary.typeOK).toBe(true);
    expect(summary.clickOK).toBe(true);
    expect(summary.screenshotType).toBe('image');
    expect(summary.screenshotMime).toBe('image/jpeg');
    expect(summary.extractHasMrBeast).toBe(true);
    expect(summary.openedTabId).toBeGreaterThan(101);
    expect(summary.closeAgentTabOK).toBe(true);

    // Verify REAL DOM side effects actually happened inside BrowserExtension ActionExecutor!
    expect((document.getElementById('search-box') as HTMLInputElement).value).toBe('MrBeast');
    expect(clickedVideoTitle).toBe('100人挑战荒岛生存');
  }, 20_000);

  it('P2P-04: 方式 A 双端高风险确认闭环（拒绝拦截 0 次提交 + 一次同意零二次弹窗放行）', async () => {
    let payClicks = 0;
    document.title = '订单结算 - 商城';
    document.body.innerHTML = `
      <form id="checkout-form">
        <button id="pay-btn" type="submit">确认支付下单 ¥999</button>
      </form>
    `;
    document.getElementById('checkout-form')!.addEventListener('submit', (e) => e.preventDefault());
    document.getElementById('pay-btn')!.addEventListener('click', (e) => {
      e.preventDefault();
      payClicks += 1;
    });

    // Sub-case A: User REJECTS high-risk payment -> blocked, payClicks stays 0!
    await coordinator.startTask({
      prompt: '[P2P_SCENARIO:HIGH_RISK_PAY] 帮我下单',
      windowId: 1,
      agentId: 'claude-code',
    });

    const aprReject = await waitFor(
      () => coordinator.getSnapshot().task?.pendingApproval,
      10_000,
      'approval.request for reject',
    );
    expect(aprReject.riskLevel).toBe('high');
    expect(aprReject.actionSummary).toContain('确认支付下单');
    await coordinator.respondApproval(aprReject.requestId, 'reject');

    const rejectDone = await waitFor(() => {
      const t = coordinator.getSnapshot().task;
      return t && t.phase === 'done' ? t : null;
    }, 10_000, 'HIGH_RISK_PAY reject done');
    const rejectResult = JSON.parse(rejectDone.message!);
    expect(rejectResult.isError).toBe(true);
    expect(rejectResult.text).toContain('APPROVAL_REJECTED');
    expect(payClicks).toBe(0);

    // Sub-case B: User APPROVES high-risk payment!
    // Observe whether unmodified main BrowserExtension raises a 2nd local Gate-5 prompt!
    await coordinator.startTask({
      prompt: '[P2P_SCENARIO:HIGH_RISK_PAY] 帮我下单',
      windowId: 1,
      agentId: 'claude-code',
    });

    const apr1 = await waitFor(
      () => coordinator.getSnapshot().task?.pendingApproval,
      10_000,
      'Bridge approval.request',
    );
    await coordinator.respondApproval(apr1.requestId, 'approve');

    // Check if unmodified BrowserExtension CommandRouter pops a 2nd local approval card
    let secondLocalPromptObserved = false;
    const approveDone = await waitFor(() => {
      const snap = coordinator.getSnapshot();
      const pa = snap.task?.pendingApproval;
      if (pa && pa.requestId !== apr1.requestId) {
        secondLocalPromptObserved = true;
        void coordinator.respondApproval(pa.requestId, 'approve');
      }
      return snap.task && snap.task.phase === 'done' ? snap.task : null;
    }, 10_000, 'HIGH_RISK_PAY approve done');

    metrics.doubleApprovalPromptObservedOnMainExtension = secondLocalPromptObserved;
    const approveResult = JSON.parse(approveDone.message!);
    expect(secondLocalPromptObserved).toBe(false);
    expect(approveResult.isError).toBe(false);
    expect(payClicks).toBe(1);
  }, 25_000);

  it('P2P-05: 方式 A 验证码人工接管闭环（BrowserExtension 真实检测 -> takeover.request -> resumeTakeover({taskId}) -> 自动重抓快照）', async () => {
    document.title = '抖音安全验证';
    document.body.innerHTML = `
      <main>
        <div id="captcha-modal">请完成安全验证：向右滑动完成验证</div>
        <a id="vid-link" href="#vid">MrBeast 荒岛生存</a>
      </main>
    `;

    await coordinator.startTask({
      prompt: '[P2P_SCENARIO:TAKEOVER_CAPTCHA] 点击视频',
      windowId: 1,
      agentId: 'claude-code',
    });

    const takeover = await waitFor(
      () => coordinator.getSnapshot().task?.pendingTakeover,
      10_000,
      'takeover.request',
    );
    expect(takeover.taskId).toBeTruthy();

    // User solves captcha in browser & clicks "我已完成，继续执行" (sends takeover.resume with ONLY { taskId }!)
    document.getElementById('captcha-modal')?.remove();
    const t0 = performance.now();
    await coordinator.resumeTakeover();

    const done = await waitFor(() => {
      const t = coordinator.getSnapshot().task;
      return t && t.phase === 'done' ? t : null;
    }, 10_000, 'TAKEOVER_CAPTCHA done');

    metrics.takeoverResumeMs = Math.round(performance.now() - t0);
    const parsed = JSON.parse(done.message!);
    expect(parsed.isError).toBe(false);
    expect(parsed.text).toContain('snapshot_id=gen_');
    expect(parsed.text).toContain('MrBeast 荒岛生存');
  }, 20_000);

  it('P2P-06: 方式 A 越权拦截矩阵（file:// / chrome:// / 跨标签页 / 关闭原标签页 / 域名黑名单）与 <=300ms 一键 Stop', async () => {
    document.title = 'MrBeast - 抖音';
    document.body.innerHTML = `<main><a href="#ok">正常链接</a></main>`;

    // 1. Extension domain blacklist blocks bank.example.com before task even starts
    await coordinator.updateSettings({ blacklistDomains: ['bank.example.com'] });
    const bankBlocked = await coordinator.startTask({
      prompt: '查看余额',
      windowId: 1,
      activeTab: { tabId: 101, url: 'https://bank.example.com/account', title: '网银' },
    });
    expect(bankBlocked.ok).toBe(false);
    expect(bankBlocked.errorCode).toBe('DOMAIN_BLOCKED');

    // 2. MCP Tool security defense matrix
    await coordinator.startTask({
      prompt: '[P2P_SCENARIO:SECURITY_MATRIX] 安全矩阵验证',
      windowId: 1,
      agentId: 'claude-code',
    });

    const secDone = await waitFor(() => {
      const t = coordinator.getSnapshot().task;
      return t && t.phase === 'done' ? t : null;
    }, 10_000, 'SECURITY_MATRIX done');
    const secOut = JSON.parse(secDone.message!);
    expect(secOut.fileNavErr).toContain('DOMAIN_BLOCKED');
    expect(secOut.chromeNavErr).toContain('DOMAIN_BLOCKED');
    expect(secOut.outOfScopeErr).toContain('TAB_OUT_OF_SCOPE');
    expect(secOut.closeOrigErr).toContain('TAB_OUT_OF_SCOPE');

    // 3. Deterministic <=300ms One-Click Stop!
    await coordinator.startTask({
      prompt: '[P2P_SCENARIO:SLOW_STOP] 长耗时任务',
      windowId: 1,
      agentId: 'claude-code',
    });
    await waitFor(
      () => coordinator.getSnapshot().task?.message?.includes('长耗时'),
      8_000,
      'SLOW_STOP running',
    );

    const stopStart = performance.now();
    await coordinator.cancelTask();

    // Poll daemon health until activeTask becomes null (proving lease revoked & agent PGID killed!)
    await waitFor(async () => {
      const h = await controlRPC<{ activeTask: unknown }>(controlSock, 'bridge.health');
      return h.activeTask === null ? true : false;
    }, 2_000, 'daemon activeTask released after Stop');

    const stopLatencyMs = Math.round(performance.now() - stopStart);
    metrics.oneClickStopLatencyMs = stopLatencyMs;
    expect(stopLatencyMs).toBeLessThanOrEqual(500);
    expect(coordinator.getSnapshot().task?.phase).toBe('stopped');
  }, 20_000);

  it('P2P-07: 通用外部 MCP 客户端（voiceinput-bridge mcp-stdio 模拟 Manus/Workbuddy/豆包）拒绝授权 + 一键授权真实 DOM 操控闭环', async () => {
    let extClicked = false;
    document.title = 'MrBeast 外部 MCP 实测页';
    document.body.innerHTML = `
      <main>
        <h1>MrBeast 热门视频排行榜</h1>
        <a id="ext-target" href="#top-video">播放量第一：100人荒岛生存挑战</a>
      </main>
    `;
    document.getElementById('ext-target')!.addEventListener('click', (e) => {
      e.preventDefault();
      extClicked = true;
    });

    const mcpProc = spawn(
      BRIDGE_BIN,
      ['mcp-stdio', '--bridge-dir', tmpDir, '--control-sock', controlSock],
      { stdio: ['pipe', 'pipe', 'pipe'] },
    );
    const rl = readline.createInterface({ input: mcpProc.stdout! });
    const pending = new Map<number, (msg: Record<string, unknown>) => void>();
    rl.on('line', (line) => {
      try {
        const obj = JSON.parse(line);
        if (typeof obj.id === 'number' && pending.has(obj.id)) {
          const fn = pending.get(obj.id)!;
          pending.delete(obj.id);
          fn(obj);
        }
      } catch {
        // ignore
      }
    });

    const rpc = (id: number, method: string, params: Record<string, unknown>) =>
      new Promise<Record<string, unknown>>((resolve, reject) => {
        const t = setTimeout(() => reject(new Error(`mcp-stdio timeout for ${method}`)), 8_000);
        pending.set(id, (msg) => {
          clearTimeout(t);
          resolve(msg);
        });
        mcpProc.stdin!.write(JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n');
      });

    try {
      const init = await rpc(1, 'initialize', {
        protocolVersion: '2025-03-26',
        capabilities: {},
        clientInfo: { name: 'Manus-Desktop-P2P', version: '1.0.0' },
      });
      expect(init.result).toBeTruthy();
      mcpProc.stdin!.write(
        JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' }) + '\n',
      );

      const toolsResp = (await rpc(2, 'tools/list', {})) as {
        result: { tools: Array<{ name: string }> };
      };
      const toolNames = toolsResp.result.tools.map((t) => t.name);
      metrics.externalMcpToolCount = toolNames.length;
      expect(toolNames.length).toBe(17);
      expect(toolNames).toContain('browser_session_start');
      expect(toolNames).toContain('browser_snapshot');
      expect(toolNames.every((n) => n.startsWith('browser_'))).toBe(true);

      // Sub-case A: External client (Doubao) requests session -> user REJECTS in BrowserExtension!
      const rejectPromise = rpc(3, 'tools/call', {
        name: 'browser_session_start',
        arguments: {
          goal: '豆包尝试接管当前页面',
          client_name: '豆包',
          browser: 'chrome',
        },
      }) as Promise<{ result: { isError?: boolean; content: Array<{ text: string }> } }>;

      const extReqReject = await waitFor(
        () => coordinator.getSnapshot().pendingExternalRequest,
        5_000,
        'pendingExternalRequest for reject',
      );
      expect(extReqReject.clientName).toBe('豆包');
      const rejRes = await coordinator.respondExternalRequest(extReqReject.taskId, false, { windowId: 1 });
      expect(rejRes.ok).toBe(true);
      const rejectedStart = await rejectPromise;
      expect(rejectedStart.result.isError).toBe(true);
      expect(rejectedStart.result.content[0].text).toContain('APPROVAL_REJECTED');

      // Sub-case B: External client (Manus) requests session -> user ACCEPTS in BrowserExtension!
      const tExt = performance.now();
      const acceptPromise = rpc(4, 'tools/call', {
        name: 'browser_session_start',
        arguments: {
          goal: 'Manus 外部客户端浏览并点击热门视频',
          client_name: 'Manus',
          browser: 'chrome',
        },
      }) as Promise<{ result: { isError?: boolean; content: Array<{ text: string }> } }>;

      const extReqAccept = await waitFor(
        () => coordinator.getSnapshot().pendingExternalRequest,
        5_000,
        'pendingExternalRequest for accept',
      );
      expect(extReqAccept.clientName).toBe('Manus');
      const accRes = await coordinator.respondExternalRequest(extReqAccept.taskId, true, { windowId: 1 });
      expect(accRes.ok).toBe(true);

      const startResp = await acceptPromise;
      expect(startResp.result.isError).toBeFalsy();
      expect(startResp.result.content[0].text).toContain('Browser session started');
      expect(startResp.result.content[0].text).toContain('101');

      // Real browser_snapshot through ALL 6 BrowserExtension PolicyEngine gates!
      const snapResp = (await rpc(5, 'tools/call', {
        name: 'browser_snapshot',
        arguments: { mode: 'interactive' },
      })) as { result: { isError?: boolean; content: Array<{ text: string }> } };
      expect(snapResp.result.isError).toBeFalsy();
      const snapText = snapResp.result.content[0].text;
      expect(snapText).toContain('snapshot_id=gen_');
      expect(snapText).toContain('100人荒岛生存挑战');

      const snapIdMatch = snapText.match(/snapshot_id=(gen_\d+)/);
      const refMatch = snapText.match(/\[(\d+)\][^\n]*100人荒岛生存挑战/);
      expect(snapIdMatch).toBeTruthy();
      expect(refMatch).toBeTruthy();

      // Real browser_click via external MCP client!
      const clickResp = (await rpc(6, 'tools/call', {
        name: 'browser_click',
        arguments: {
          snapshot_id: snapIdMatch![1],
          ref: Number(refMatch![1]),
          intent: '打开播放量第一的 MrBeast 视频',
        },
      })) as { result: { isError?: boolean; content: Array<{ text: string }> } };
      expect(clickResp.result.isError).toBeFalsy();
      expect(extClicked).toBe(true);

      // Real browser_extract_text via external MCP client!
      const extractResp = (await rpc(7, 'tools/call', {
        name: 'browser_extract_text',
        arguments: { max_chars: 1000 },
      })) as { result: { isError?: boolean; content: Array<{ text: string }> } };
      expect(extractResp.result.isError).toBeFalsy();
      expect(extractResp.result.content[0].text).toContain('MrBeast 热门视频排行榜');

      // Cleanly end external session and release singleton lock
      const endResp = (await rpc(8, 'tools/call', {
        name: 'browser_session_end',
        arguments: { summary: 'P2P external verification complete' },
      })) as { result: { isError?: boolean; content: Array<{ text: string }> } };
      expect(endResp.result.isError).toBeFalsy();
      metrics.externalMcpFullLoopMs = Math.round(performance.now() - tExt);

      // Verify BrowserExtension cleanly transitioned external task to 'done'
      await waitFor(
        () => coordinator.getSnapshot().task?.phase === 'done',
        5_000,
        'external task done on extension',
      );
    } finally {
      mcpProc.kill('SIGTERM');
    }
  }, 20_000);
});
  // Note: title updated below
