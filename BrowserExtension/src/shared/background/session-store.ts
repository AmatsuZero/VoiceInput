import type {
  ActiveTaskSummary,
  AgentInfo,
  BrowserType,
  ErrorCode,
  MessagePayloads,
} from '../protocol/schema';
import type { TransportStatus } from '../protocol/transport';
import type { ExtensionSettings } from '../policy/settings-store';

export type TaskPhase =
  | 'idle'
  | 'listening'
  | 'running'
  | 'waiting_approval'
  | 'waiting_takeover'
  | 'interrupted'
  | 'done'
  | 'stopped'
  | 'error';

export interface TimelineStep {
  stepId: string;
  summary: string;
  status: 'running' | 'done' | 'error' | 'waiting';
  updatedAt: number;
}

export interface McpCallLogEntry {
  id: string;
  toolName: string;
  toolArgs?: Record<string, unknown>;
  status: 'running' | 'done' | 'error';
  durationMs?: number;
  timestamp: number;
}

export interface VoiceState {
  active: boolean;
  partialText: string;
  finalText: string | null;
  finalSeq: number;
  audioLevel: number;
  lastError: string | null;
}

export interface ActiveTaskState {
  taskId: string;
  sessionId: string;
  windowId: number;
  prompt: string;
  agentId: string;
  phase: TaskPhase;
  allowedTabIds: number[];
  agentCreatedTabIds: number[];
  steps: TimelineStep[];
  mcpLogs: McpCallLogEntry[];
  pendingApproval: MessagePayloads['approval.request'] | null;
  pendingTakeover: MessagePayloads['takeover.request'] | null;
  message: string | null;
  errorCode: ErrorCode | null;
  recoverable: boolean;
  startedAt: number;
}

export interface PanelStateSnapshot {
  browserType: BrowserType;
  connection: TransportStatus;
  helperVersion: string | null;
  availableAgents: AgentInfo[];
  voiceAvailable: boolean;
  pairingChallenge: MessagePayloads['pair.challenge'] | null;
  pendingExternalRequest: MessagePayloads['task.external_request'] | null;
  serviceStatus: MessagePayloads['service.status'] | null;
  otherWindowBusy: ActiveTaskSummary | null;
  task: ActiveTaskState | null;
  voice: VoiceState;
  settings: ExtensionSettings;
}

export class SessionStore {
  private readonly browserType: BrowserType;
  private connection: TransportStatus = { state: 'disconnected', kind: null };
  private helperVersion: string | null = null;
  private availableAgents: AgentInfo[] = [
    { id: 'claude-code', label: 'Claude Code', ready: true },
    { id: 'codex', label: 'Codex', ready: true },
  ];
  private voiceAvailable = false;
  private pairingChallenge: MessagePayloads['pair.challenge'] | null = null;
  private pendingExternalRequest: MessagePayloads['task.external_request'] | null = null;
  private serviceStatus: MessagePayloads['service.status'] | null = null;
  private otherWindowBusy: ActiveTaskSummary | null = null;
  private task: ActiveTaskState | null = null;
  private voice: VoiceState = {
    active: false,
    partialText: '',
    finalText: null,
    finalSeq: 0,
    audioLevel: 0,
    lastError: null,
  };
  private settings: ExtensionSettings;
  private readonly allowedTabSet = new Set<number>();
  private readonly agentCreatedTabSet = new Set<number>();
  private readonly approvedCmdIds = new Set<string>();
  private readonly listeners = new Set<(snap: PanelStateSnapshot) => void>();

  constructor(browserType: BrowserType, initialSettings: ExtensionSettings) {
    this.browserType = browserType;
    this.settings = initialSettings;
  }

  getSnapshot(): PanelStateSnapshot {
    return {
      browserType: this.browserType,
      connection: { ...this.connection },
      helperVersion: this.helperVersion,
      availableAgents: [...this.availableAgents],
      voiceAvailable: this.voiceAvailable,
      pairingChallenge: this.pairingChallenge ? { ...this.pairingChallenge } : null,
      pendingExternalRequest: this.pendingExternalRequest ? { ...this.pendingExternalRequest } : null,
      serviceStatus: this.serviceStatus ? { ...this.serviceStatus } : null,
      otherWindowBusy: this.otherWindowBusy ? { ...this.otherWindowBusy } : null,
      task: this.task
        ? {
            ...this.task,
            allowedTabIds: [...this.allowedTabSet],
            agentCreatedTabIds: [...this.agentCreatedTabSet],
            steps: this.task.steps.map((s) => ({ ...s })),
            mcpLogs: this.task.mcpLogs.map((m) => ({ ...m })),
            pendingApproval: this.task.pendingApproval ? { ...this.task.pendingApproval } : null,
            pendingTakeover: this.task.pendingTakeover ? { ...this.task.pendingTakeover } : null,
          }
        : null,
      voice: { ...this.voice },
      settings: {
        ...this.settings,
        blacklistDomains: [...this.settings.blacklistDomains],
        whitelistDomains: [...this.settings.whitelistDomains],
      },
    };
  }

  subscribe(listener: (snap: PanelStateSnapshot) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  private emit(): void {
    const snap = this.getSnapshot();
    for (const listener of this.listeners) {
      listener(snap);
    }
  }

  setSettings(settings: ExtensionSettings): void {
    this.settings = settings;
    this.emit();
  }

  setConnectionStatus(status: TransportStatus): void {
    this.connection = status;
    if (status.state === 'connected') {
      if (this.serviceStatus?.state === 'crashed') {
        this.serviceStatus = { state: 'healthy' };
      }
    } else if (status.state === 'failed') {
      this.pendingExternalRequest = null;
      if (this.task && (this.task.phase === 'running' || this.task.phase === 'waiting_approval')) {
        this.task.phase = 'interrupted';
        this.task.recoverable = true;
        this.task.message = '与本地 VoiceInput Helper 断开连接，请核对页面状态后再决定是否继续。';
      }
    }
    this.emit();
  }

  setHelloAck(input: {
    helperVersion: string;
    availableAgents: AgentInfo[];
    voiceAvailable: boolean;
    activeTask?: ActiveTaskSummary | null;
  }): void {
    this.helperVersion = input.helperVersion;
    this.availableAgents = input.availableAgents;
    this.voiceAvailable = input.voiceAvailable;
    this.pairingChallenge = null;
    this.serviceStatus = { state: 'healthy', voiceAvailable: input.voiceAvailable };
    if (input.activeTask && input.activeTask.clientInstanceId !== this.settings.clientInstanceId) {
      this.otherWindowBusy = input.activeTask;
    } else {
      this.otherWindowBusy = null;
    }
    this.emit();
  }

  setPairingChallenge(challenge: MessagePayloads['pair.challenge'] | null): void {
    this.pairingChallenge = challenge;
    this.emit();
  }

  setPendingExternalRequest(req: MessagePayloads['task.external_request'] | null): void {
    this.pendingExternalRequest = req;
    this.emit();
  }

  setServiceStatus(status: MessagePayloads['service.status'] | null): void {
    this.serviceStatus = status;
    if (status?.voiceAvailable !== undefined) {
      this.voiceAvailable = status.voiceAvailable;
    }
    if (
      status &&
      (status.state === 'crashed' || status.state === 'stopped_by_user') &&
      this.task &&
      this.task.phase === 'running'
    ) {
      this.task.phase = 'interrupted';
      this.task.recoverable = status.state === 'crashed';
      this.task.message =
        status.message ?? '本地服务异常中断，请核对左侧页面当前状态后再决定是否继续。';
    }
    this.emit();
  }

  startTask(input: {
    taskId: string;
    sessionId: string;
    windowId: number;
    prompt: string;
    agentId: string;
    initialTabId: number;
  }): void {
    this.allowedTabSet.clear();
    this.agentCreatedTabSet.clear();
    this.approvedCmdIds.clear();
    this.allowedTabSet.add(input.initialTabId);
    this.otherWindowBusy = null;
    this.pendingExternalRequest = null;

    this.task = {
      taskId: input.taskId,
      sessionId: input.sessionId,
      windowId: input.windowId,
      prompt: input.prompt,
      agentId: input.agentId,
      phase: 'running',
      allowedTabIds: [input.initialTabId],
      agentCreatedTabIds: [],
      steps: [],
      mcpLogs: [],
      pendingApproval: null,
      pendingTakeover: null,
      message: null,
      errorCode: null,
      recoverable: false,
      startedAt: Date.now(),
    };
    this.emit();
  }

  getActiveTaskId(): string | null {
    if (!this.task) return null;
    if (
      this.task.phase === 'running' ||
      this.task.phase === 'waiting_approval' ||
      this.task.phase === 'waiting_takeover'
    ) {
      return this.task.taskId;
    }
    return null;
  }

  getAllowedTabIds(): ReadonlySet<number> {
    return this.allowedTabSet;
  }

  getAgentCreatedTabIds(): ReadonlySet<number> {
    return this.agentCreatedTabSet;
  }

  getApprovedCmdIds(): ReadonlySet<string> {
    return this.approvedCmdIds;
  }

  addAgentTab(tabId: number): void {
    this.allowedTabSet.add(tabId);
    this.agentCreatedTabSet.add(tabId);
    if (this.task) {
      this.task.allowedTabIds = [...this.allowedTabSet];
      this.task.agentCreatedTabIds = [...this.agentCreatedTabSet];
    }
    this.emit();
  }

  removeTab(tabId: number): void {
    this.allowedTabSet.delete(tabId);
    this.agentCreatedTabSet.delete(tabId);
    if (this.task) {
      this.task.allowedTabIds = [...this.allowedTabSet];
      this.task.agentCreatedTabIds = [...this.agentCreatedTabSet];
    }
    this.emit();
  }

  approveCommand(cmdId: string): void {
    this.approvedCmdIds.add(cmdId);
  }

  setPendingApproval(approval: MessagePayloads['approval.request'] | null): void {
    if (!this.task) return;
    if (approval && approval.taskId !== this.task.taskId) return;
    this.task.pendingApproval = approval;
    if (approval) {
      this.task.phase = 'waiting_approval';
    } else if (this.task.phase === 'waiting_approval') {
      this.task.phase = 'running';
    }
    this.emit();
  }

  setPendingTakeover(takeover: MessagePayloads['takeover.request'] | null): void {
    if (!this.task) return;
    if (takeover && takeover.taskId !== this.task.taskId) return;
    this.task.pendingTakeover = takeover;
    if (takeover) {
      this.task.phase = 'waiting_takeover';
    } else if (this.task.phase === 'waiting_takeover') {
      this.task.phase = 'running';
    }
    this.emit();
  }

  markStopped(reason = '已立即停止当前任务。'): void {
    if (!this.task) return;
    this.task.phase = 'stopped';
    this.task.pendingApproval = null;
    this.task.pendingTakeover = null;
    this.task.errorCode = 'STOPPED';
    this.task.message = reason;
    this.emit();
  }

  clearTask(): void {
    this.task = null;
    this.allowedTabSet.clear();
    this.agentCreatedTabSet.clear();
    this.approvedCmdIds.clear();
    this.emit();
  }

  applyTaskEvent(event: MessagePayloads['task.event']): void {
    if (!this.task || this.task.taskId !== event.taskId) return;

    switch (event.kind) {
      case 'step_update': {
        const stepId = event.stepId ?? `step_${this.task.steps.length + 1}`;
        const existing = this.task.steps.find((s) => s.stepId === stepId);
        if (existing) {
          existing.summary = event.summary ?? existing.summary;
          existing.status = event.status ?? existing.status;
          existing.updatedAt = Date.now();
        } else {
          this.task.steps.push({
            stepId,
            summary: event.summary ?? '执行步骤中…',
            status: event.status ?? 'running',
            updatedAt: Date.now(),
          });
        }
        break;
      }
      case 'mcp_call': {
        this.task.mcpLogs.push({
          id: `mcp_${Date.now()}_${this.task.mcpLogs.length}`,
          toolName: event.toolName ?? 'browser.action',
          toolArgs: event.toolArgs,
          status: event.status === 'error' ? 'error' : event.status === 'running' ? 'running' : 'done',
          durationMs: event.durationMs,
          timestamp: Date.now(),
        });
        break;
      }
      case 'assistant_message': {
        if (event.message) this.task.message = event.message;
        break;
      }
      case 'done': {
        this.task.phase = 'done';
        this.task.pendingApproval = null;
        this.task.pendingTakeover = null;
        this.task.message = event.message ?? '任务已完成。';
        break;
      }
      case 'cancelled': {
        this.task.phase = 'stopped';
        this.task.pendingApproval = null;
        this.task.pendingTakeover = null;
        this.task.errorCode = 'STOPPED';
        this.task.message = event.message ?? '任务已停止。';
        break;
      }
      case 'interrupted': {
        this.task.phase = 'interrupted';
        this.task.pendingApproval = null;
        this.task.pendingTakeover = null;
        this.task.recoverable = event.recoverable ?? true;
        this.task.message = event.message ?? '本地服务发生中断，请确认页面状态后重试。';
        break;
      }
      case 'error': {
        this.task.phase = 'error';
        this.task.pendingApproval = null;
        this.task.pendingTakeover = null;
        this.task.errorCode = event.errorCode ?? 'EXECUTION_ERROR';
        this.task.message = event.message ?? '任务执行出错。';
        break;
      }
    }

    this.emit();
  }

  setVoiceActive(active: boolean): void {
    this.voice.active = active;
    if (active) {
      this.voice.partialText = '';
      this.voice.audioLevel = 0;
      this.voice.lastError = null;
    }
    this.emit();
  }

  applyVoiceEvent(payload: MessagePayloads['voice.transcript']): void {
    switch (payload.kind) {
      case 'partial':
        this.voice.active = true;
        this.voice.partialText = payload.text ?? '';
        if (payload.audioLevel !== undefined) this.voice.audioLevel = payload.audioLevel;
        break;
      case 'level':
        if (payload.audioLevel !== undefined) this.voice.audioLevel = payload.audioLevel;
        break;
      case 'final':
        this.voice.active = false;
        this.voice.partialText = '';
        this.voice.finalText = payload.text ?? '';
        this.voice.finalSeq += 1;
        this.voice.audioLevel = 0;
        break;
      case 'error':
        this.voice.active = false;
        this.voice.audioLevel = 0;
        this.voice.lastError = payload.message ?? '本地语音识别暂不可用，请直接输入文字。';
        break;
    }
    this.emit();
  }
}
