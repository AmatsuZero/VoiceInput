import {
  createEnvelope,
  generateId,
  type AnyWireEnvelope,
  type BrowserType,
} from '../protocol/schema';
import type { HelperTransport, TransportStatus } from '../protocol/transport';
import { SettingsStore, type ExtensionSettings } from '../policy/settings-store';
import { PolicyEngine, checkDomainAccess } from '../policy/policy-engine';
import { SessionStore, type PanelStateSnapshot } from './session-store';
import { CommandRouter, type TabExecutionAdapter } from './command-router';

export interface CoordinatorTransportFactory {
  createTransports(
    settings: ExtensionSettings,
    callbacks: {
      onMessage: (env: AnyWireEnvelope) => void;
      onStatusChange: (status: TransportStatus) => void;
    },
  ): HelperTransport[];
}

export class ServiceCoordinator {
  private readonly browserType: BrowserType;
  private readonly settingsStore: SettingsStore;
  private readonly policy: PolicyEngine;
  private readonly adapter: TabExecutionAdapter;
  private readonly transportFactory: CoordinatorTransportFactory;
  private sessionStore!: SessionStore;
  private commandRouter!: CommandRouter;
  private activeTransport: HelperTransport | null = null;
  private initialized = false;

  constructor(options: {
    browserType: BrowserType;
    settingsStore: SettingsStore;
    adapter: TabExecutionAdapter;
    transportFactory: CoordinatorTransportFactory;
  }) {
    this.browserType = options.browserType;
    this.settingsStore = options.settingsStore;
    this.policy = new PolicyEngine();
    this.adapter = options.adapter;
    this.transportFactory = options.transportFactory;
  }

  async init(): Promise<void> {
    if (this.initialized) return;
    const settings = await this.settingsStore.load();
    this.sessionStore = new SessionStore(this.browserType, settings);
    this.commandRouter = new CommandRouter(this.policy, this.sessionStore, this.adapter);
    this.settingsStore.subscribe((next) => {
      this.sessionStore.setSettings(next);
    });
    this.initialized = true;
    await this.connect();
  }

  getSnapshot(): PanelStateSnapshot {
    return this.sessionStore.getSnapshot();
  }

  subscribe(listener: (snap: PanelStateSnapshot) => void): () => void {
    return this.sessionStore.subscribe(listener);
  }

  async connect(): Promise<boolean> {
    const settings = await this.settingsStore.load();
    this.activeTransport?.disconnect(true);
    this.activeTransport = null;

    const candidates = this.transportFactory.createTransports(settings, {
      onMessage: (env) => {
        void this.handleInbound(env);
      },
      onStatusChange: (status) => {
        this.sessionStore.setConnectionStatus(status);
      },
    });

    for (const candidate of candidates) {
      const ok = await candidate.connect();
      if (ok) {
        this.activeTransport = candidate;
        await this.sendHello(settings);
        return true;
      }
    }

    this.sessionStore.setConnectionStatus({
      state: 'failed',
      kind: candidates.length > 0 ? candidates[candidates.length - 1].kind : null,
      lastError: '未能连接到本地 VoiceInput Helper，请确认桌面端应用已启动。',
    });
    return false;
  }

  private async sendHello(settings: ExtensionSettings): Promise<void> {
    if (!this.activeTransport) return;
    await this.activeTransport.send(
      createEnvelope('hello', {
        clientInstanceId: settings.clientInstanceId,
        browserType: this.browserType,
        extensionVersion: '0.1.0',
        capabilities: ['snapshot', 'screenshot', 'dom_actions', 'voice_relay'],
        windowIds: [],
        pairToken: settings.pairToken ?? undefined,
      }),
    );
  }

  private async handleInbound(env: AnyWireEnvelope): Promise<void> {
    switch (env.type) {
      case 'hello.ack': {
        if (env.payload.pairToken) {
          await this.settingsStore.update({ pairToken: env.payload.pairToken });
        }
        this.sessionStore.setHelloAck({
          helperVersion: env.payload.helperVersion,
          availableAgents: env.payload.availableAgents,
          voiceAvailable: env.payload.voiceAvailable,
          activeTask: env.payload.activeTask,
        });
        break;
      }
      case 'pair.challenge': {
        this.sessionStore.setPairingChallenge(env.payload);
        break;
      }
      case 'task.event': {
        this.sessionStore.applyTaskEvent(env.payload);
        break;
      }
      case 'approval.request': {
        this.sessionStore.setPendingApproval(env.payload);
        break;
      }
      case 'takeover.request': {
        this.sessionStore.setPendingTakeover(env.payload);
        break;
      }
      case 'voice.transcript': {
        this.sessionStore.applyVoiceEvent(env.payload);
        break;
      }
      case 'service.status': {
        this.sessionStore.setServiceStatus(env.payload);
        break;
      }
      case 'command.exec': {
        const result = await this.commandRouter.handleCommand(env.payload);
        if (this.activeTransport) {
          await this.activeTransport.send(createEnvelope('command.result', result));
        }
        break;
      }
      default:
        break;
    }
  }

  async acceptDisclaimer(): Promise<PanelStateSnapshot> {
    await this.settingsStore.acceptDisclaimer();
    return this.getSnapshot();
  }

  async updateSettings(patch: Partial<ExtensionSettings>): Promise<PanelStateSnapshot> {
    const prev = await this.settingsStore.load();
    const next = await this.settingsStore.update(patch);
    if (patch.customWsPort !== undefined && patch.customWsPort !== prev.customWsPort) {
      await this.connect();
    }
    this.sessionStore.setSettings(next);
    return this.getSnapshot();
  }

  async confirmPair(code: string, accepted: boolean): Promise<void> {
    const settings = await this.settingsStore.load();
    if (!accepted) {
      this.sessionStore.setPairingChallenge(null);
      return;
    }
    if (this.activeTransport) {
      await this.activeTransport.send(
        createEnvelope('pair.confirm', {
          clientInstanceId: settings.clientInstanceId,
          code,
          accepted: true,
        }),
      );
    }
  }

  async startTask(input: {
    prompt: string;
    windowId: number;
    agentId?: string;
    activeTab?: { tabId: number; url: string; title: string };
  }): Promise<{ ok: boolean; errorCode?: string; message?: string }> {
    const settings = await this.settingsStore.load();
    if (!this.settingsStore.isDisclaimerAccepted(settings)) {
      return {
        ok: false,
        errorCode: 'DISCLAIMER_REQUIRED',
        message: '请先阅读并同意自动化风险提示与免责声明。',
      };
    }

    if (!this.activeTransport || this.sessionStore.getSnapshot().connection.state !== 'connected') {
      return {
        ok: false,
        errorCode: 'EXECUTION_ERROR',
        message: '未连接到本地 VoiceInput Helper，请先启动客户端并点击重试连接。',
      };
    }

    const tab =
      input.activeTab ??
      (await (async () => {
        const meta = await this.adapter.getActiveTab(input.windowId);
        return meta
          ? { tabId: meta.tabId, url: meta.url ?? '', title: meta.title ?? '' }
          : null;
      })());

    if (!tab) {
      return {
        ok: false,
        errorCode: 'EXECUTION_ERROR',
        message: '未找到当前活动标签页，请先打开一个网页标签页。',
      };
    }

    const domainCheck = checkDomainAccess(tab.url, settings);
    if (!domainCheck.allowed) {
      return {
        ok: false,
        errorCode: 'DOMAIN_BLOCKED',
        message: domainCheck.reason,
      };
    }

    const taskId = generateId('task');
    const sessionId = generateId('sess');
    const agentId = input.agentId || settings.preferredAgentId || 'claude-code';

    this.policy.resetTask(taskId);
    this.sessionStore.startTask({
      taskId,
      sessionId,
      windowId: input.windowId,
      prompt: input.prompt.trim(),
      agentId,
      initialTabId: tab.tabId,
    });

    await this.activeTransport.send(
      createEnvelope('task.start', {
        taskId,
        sessionId,
        clientInstanceId: settings.clientInstanceId,
        windowId: input.windowId,
        agentId,
        prompt: input.prompt.trim(),
        activeTabContext: {
          tabId: tab.tabId,
          url: tab.url,
          title: tab.title,
        },
        allowedTabIds: [tab.tabId],
      }),
    );

    return { ok: true };
  }

  async cancelTask(): Promise<void> {
    const active = this.sessionStore.getSnapshot().task;
    if (!active) return;
    this.commandRouter.abortTaskApprovals(active.taskId);
    this.sessionStore.markStopped('已立即停止当前任务。');
    if (this.activeTransport) {
      await this.activeTransport.send(
        createEnvelope('task.cancel', {
          taskId: active.taskId,
          reason: 'user_stop',
        }),
      );
    }
  }

  async respondApproval(
    requestId: string,
    decision: 'approve' | 'reject' | 'takeover',
  ): Promise<void> {
    const active = this.sessionStore.getSnapshot().task;
    if (!active) return;

    const handledLocally = this.commandRouter.resolveApproval(requestId, decision);

    if (!handledLocally) {
      this.sessionStore.setPendingApproval(null);
      if (decision === 'takeover') {
        this.sessionStore.setPendingTakeover({
          taskId: active.taskId,
          reason: '你已主动接管当前页面操作，完成后点击「已完成，继续」。',
        });
      }
      if (this.activeTransport) {
        await this.activeTransport.send(
          createEnvelope('approval.respond', {
            requestId,
            taskId: active.taskId,
            decision,
          }),
        );
      }
    }
  }

  async resumeTakeover(): Promise<void> {
    const active = this.sessionStore.getSnapshot().task;
    if (!active) return;
    this.sessionStore.setPendingTakeover(null);
    if (this.activeTransport) {
      await this.activeTransport.send(
        createEnvelope('takeover.resume', {
          taskId: active.taskId,
        }),
      );
    }
  }

  async startVoice(windowId: number): Promise<{ ok: boolean; errorCode?: string; message?: string }> {
    const snap = this.sessionStore.getSnapshot();
    if (!this.activeTransport || snap.connection.state !== 'connected') {
      return { ok: false, errorCode: 'VOICE_UNAVAILABLE', message: '未连接到本地语音服务。' };
    }
    if (!snap.voiceAvailable) {
      return {
        ok: false,
        errorCode: 'VOICE_UNAVAILABLE',
        message: '本地语音输入当前不可用，你可以直接输入文字指令。',
      };
    }
    this.sessionStore.setVoiceActive(true);
    await this.activeTransport.send(
      createEnvelope('voice.start', {
        clientInstanceId: snap.settings.clientInstanceId,
        windowId,
      }),
    );
    return { ok: true };
  }

  async stopVoice(windowId: number): Promise<void> {
    const snap = this.sessionStore.getSnapshot();
    this.sessionStore.setVoiceActive(false);
    if (this.activeTransport) {
      await this.activeTransport.send(
        createEnvelope('voice.stop', {
          clientInstanceId: snap.settings.clientInstanceId,
          windowId,
        }),
      );
    }
  }
}
