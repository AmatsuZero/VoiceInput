export const PROTOCOL_VERSION = '1.0' as const;
export const MAX_MESSAGE_BYTES = 800 * 1024; // 800 KB guard under Chrome Native Messaging 1 MB cap
export const DEFAULT_WS_PORTS = [19210, 19211, 19212] as const;
export const NATIVE_HOST_NAME = 'com.voiceinput.browser_bridge';
export const HEARTBEAT_INTERVAL_MS = 15_000;
export const RECONNECT_BACKOFF_MS = [1_000, 2_000, 4_000] as const;

export type BrowserType = 'chrome' | 'safari' | 'firefox';

export type ErrorCode =
  | 'STALE_REF'
  | 'DOMAIN_BLOCKED'
  | 'TAB_OUT_OF_SCOPE'
  | 'APPROVAL_REQUIRED'
  | 'TAKEOVER_REQUIRED'
  | 'RATE_LIMITED'
  | 'STOPPED'
  | 'UNSOLICITED_TASK_REJECTED'
  | 'TASK_BUSY'
  | 'VOICE_UNAVAILABLE'
  | 'DISCLAIMER_REQUIRED'
  | 'TIMEOUT'
  | 'ELEMENT_NOT_FOUND'
  | 'EXECUTION_ERROR'
  | 'PAYLOAD_TOO_LARGE';

export type AtomicActionName =
  | 'open_tab'
  | 'switch_tab'
  | 'close_tab'
  | 'navigate'
  | 'go_back'
  | 'snapshot'
  | 'screenshot'
  | 'click'
  | 'type'
  | 'press_key'
  | 'scroll'
  | 'select_option'
  | 'hover'
  | 'wait_for'
  | 'extract_text';

export const ATOMIC_ACTIONS: readonly AtomicActionName[] = [
  'open_tab',
  'switch_tab',
  'close_tab',
  'navigate',
  'go_back',
  'snapshot',
  'screenshot',
  'click',
  'type',
  'press_key',
  'scroll',
  'select_option',
  'hover',
  'wait_for',
  'extract_text',
] as const;

export const SIDE_EFFECT_ACTIONS: ReadonlySet<AtomicActionName> = new Set([
  'click',
  'type',
  'press_key',
  'select_option',
  'open_tab',
  'close_tab',
  'navigate',
  'go_back',
]);

export interface AgentInfo {
  id: string;
  label: string;
  ready: boolean;
  reason?: string;
}

export interface ActiveTaskSummary {
  taskId: string;
  clientInstanceId: string;
  browserType: BrowserType;
  windowId: number;
  summary: string;
}

export interface TabContext {
  tabId: number;
  url: string;
  title: string;
  windowId?: number;
}

export interface MessagePayloads {
  // Extension -> Local RPC Helper
  hello: {
    clientInstanceId: string;
    browserType: BrowserType;
    extensionVersion: string;
    capabilities: string[];
    windowIds: number[];
    pairToken?: string;
  };
  'pair.confirm': {
    clientInstanceId: string;
    code: string;
    accepted: boolean;
  };
  ping: {
    clientInstanceId: string;
  };
  'task.start': {
    taskId: string;
    sessionId: string;
    clientInstanceId: string;
    windowId: number;
    agentId: string;
    prompt: string;
    activeTabContext: TabContext;
    allowedTabIds: number[];
  };
  'task.cancel': {
    taskId: string;
    reason?: string;
  };
  'task.external_accept': {
    taskId: string;
    windowId: number;
    allowedTabIds: number[];
  };
  'task.external_reject': {
    taskId: string;
    reason?: string;
  };
  'approval.respond': {
    requestId: string;
    taskId: string;
    decision: 'approve' | 'reject' | 'takeover';
  };
  'takeover.resume': {
    taskId: string;
  };
  'voice.start': {
    clientInstanceId: string;
    windowId: number;
    taskId?: string;
  };
  'voice.stop': {
    clientInstanceId: string;
    windowId: number;
  };
  'command.result': {
    cmdId: string;
    taskId: string;
    ok: boolean;
    payload?: Record<string, unknown>;
    error?: {
      code: ErrorCode;
      message: string;
      details?: Record<string, unknown>;
    };
  };
  'tab.scope_changed': {
    sessionId: string;
    windowId: number;
    allowedTabIds: number[];
  };

  // Local RPC Helper -> Extension
  'hello.ack': {
    helperVersion: string;
    protocolVersion: typeof PROTOCOL_VERSION;
    availableAgents: AgentInfo[];
    voiceAvailable: boolean;
    activeTask?: ActiveTaskSummary | null;
    pairToken?: string;
  };
  'pair.challenge': {
    code: string;
    helperFingerprint: string;
  };
  pong: {
    serverTime: number;
  };
  'task.event': {
    taskId: string;
    sessionId?: string;
    kind:
      | 'step_update'
      | 'mcp_call'
      | 'assistant_message'
      | 'done'
      | 'cancelled'
      | 'interrupted'
      | 'error';
    stepId?: string;
    status?: 'running' | 'done' | 'waiting' | 'error';
    summary?: string;
    toolName?: string;
    toolArgs?: Record<string, unknown>;
    durationMs?: number;
    message?: string;
    recoverable?: boolean;
    errorCode?: ErrorCode;
  };
  'task.external_request': {
    taskId: string;
    sessionId: string;
    clientName: string;
    goal: string;
    url?: string;
  };
  'command.exec': {
    cmdId: string;
    taskId: string;
    tabId?: number;
    action: AtomicActionName;
    params: Record<string, unknown>;
    timeoutMs?: number;
    approvedRequestId?: string;
  };
  'approval.request': {
    requestId: string;
    taskId: string;
    cmdId: string;
    riskLevel: 'high' | 'medium';
    domain: string;
    actionSummary: string;
    ref?: number;
    impactNote: string;
  };
  'takeover.request': {
    taskId: string;
    reason: string;
    domain?: string;
  };
  'voice.transcript': {
    windowId: number;
    kind: 'partial' | 'final' | 'level' | 'error';
    text?: string;
    audioLevel?: number;
    errorCode?: ErrorCode;
    message?: string;
  };
  'service.status': {
    state: 'healthy' | 'degraded' | 'crashed' | 'stopped_by_user';
    voiceAvailable?: boolean;
    message?: string;
  };
}

export type MessageType = keyof MessagePayloads;

export interface WireEnvelope<T extends MessageType = MessageType> {
  protocolVersion: typeof PROTOCOL_VERSION;
  msgId: string;
  timestamp: number;
  type: T;
  payload: MessagePayloads[T];
}

export type AnyWireEnvelope = {
  [K in MessageType]: WireEnvelope<K>;
}[MessageType];

const utf8Encoder = new TextEncoder();

export function generateId(prefix = 'msg'): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID()}`;
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`;
}

export function createEnvelope<T extends MessageType>(
  type: T,
  payload: MessagePayloads[T],
  msgId = generateId('msg'),
  timestamp = Date.now(),
): WireEnvelope<T> {
  return {
    protocolVersion: PROTOCOL_VERSION,
    msgId,
    timestamp,
    type,
    payload,
  };
}

export function getSerializedByteLength(value: unknown): number {
  const json = typeof value === 'string' ? value : JSON.stringify(value);
  return utf8Encoder.encode(json).byteLength;
}

export function serializeEnvelope(envelope: AnyWireEnvelope): string {
  const json = JSON.stringify(envelope);
  const bytes = utf8Encoder.encode(json).byteLength;
  if (bytes > MAX_MESSAGE_BYTES) {
    throw new PayloadTooLargeError(bytes, MAX_MESSAGE_BYTES);
  }
  return json;
}

export class PayloadTooLargeError extends Error {
  readonly code: ErrorCode = 'PAYLOAD_TOO_LARGE';
  readonly byteLength: number;
  readonly limitBytes: number;

  constructor(byteLength: number, limitBytes: number) {
    super(`Wire message size ${byteLength} bytes exceeds ${limitBytes} byte limit`);
    this.name = 'PayloadTooLargeError';
    this.byteLength = byteLength;
    this.limitBytes = limitBytes;
  }
}

const VALID_TYPES: ReadonlySet<string> = new Set<MessageType>([
  'hello',
  'pair.confirm',
  'ping',
  'task.start',
  'task.cancel',
  'task.external_accept',
  'task.external_reject',
  'approval.respond',
  'takeover.resume',
  'voice.start',
  'voice.stop',
  'command.result',
  'tab.scope_changed',
  'hello.ack',
  'pair.challenge',
  'pong',
  'task.event',
  'task.external_request',
  'command.exec',
  'approval.request',
  'takeover.request',
  'voice.transcript',
  'service.status',
]);

export function parseEnvelope(raw: string | unknown): AnyWireEnvelope {
  let obj: unknown = raw;
  if (typeof raw === 'string') {
    const bytes = utf8Encoder.encode(raw).byteLength;
    if (bytes > MAX_MESSAGE_BYTES) {
      throw new PayloadTooLargeError(bytes, MAX_MESSAGE_BYTES);
    }
    obj = JSON.parse(raw);
  }

  if (!obj || typeof obj !== 'object') {
    throw new Error('Invalid wire envelope: expected object');
  }
  const candidate = obj as Record<string, unknown>;
  if (candidate.protocolVersion !== PROTOCOL_VERSION) {
    throw new Error(`Unsupported protocolVersion: ${String(candidate.protocolVersion)}`);
  }
  if (typeof candidate.msgId !== 'string' || !candidate.msgId) {
    throw new Error('Invalid wire envelope: missing msgId');
  }
  if (typeof candidate.timestamp !== 'number' || !Number.isFinite(candidate.timestamp)) {
    throw new Error('Invalid wire envelope: invalid timestamp');
  }
  if (typeof candidate.type !== 'string' || !VALID_TYPES.has(candidate.type)) {
    throw new Error(`Invalid wire envelope: unknown message type ${String(candidate.type)}`);
  }
  if (!candidate.payload || typeof candidate.payload !== 'object') {
    throw new Error('Invalid wire envelope: missing payload object');
  }

  if (candidate.type === 'command.exec') {
    const p = candidate.payload as Record<string, unknown>;
    if (typeof p.action !== 'string' || !ATOMIC_ACTIONS.includes(p.action as AtomicActionName)) {
      throw new Error(`Invalid command.exec action: ${String(p.action)}`);
    }
  }

  return candidate as unknown as AnyWireEnvelope;
}
