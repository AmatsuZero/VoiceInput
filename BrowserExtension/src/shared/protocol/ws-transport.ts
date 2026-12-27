import {
  DEFAULT_WS_PORTS,
  HEARTBEAT_INTERVAL_MS,
  RECONNECT_BACKOFF_MS,
  createEnvelope,
  parseEnvelope,
  serializeEnvelope,
  type AnyWireEnvelope,
} from './schema';
import type { HelperTransport, TransportListeners, TransportStatus } from './transport';

export interface WebSocketLike {
  readonly readyState: number;
  send(data: string): void;
  close(code?: number, reason?: string): void;
  onopen: ((ev: unknown) => void) | null;
  onmessage: ((ev: { data: unknown }) => void) | null;
  onerror: ((ev: unknown) => void) | null;
  onclose: ((ev: { code?: number; reason?: string }) => void) | null;
}

export type WebSocketFactory = (url: string) => WebSocketLike;

export interface LocalWSOptions {
  clientInstanceId: string;
  customPort?: number | null;
  ports?: readonly number[];
  backoffMs?: readonly number[];
  heartbeatMs?: number;
  connectTimeoutMs?: number;
  wsFactory?: WebSocketFactory;
}

const WS_OPEN = 1;

export class LocalWSTransport implements HelperTransport {
  readonly kind = 'local-ws' as const;
  private socket: WebSocketLike | null = null;
  private status: TransportStatus = { state: 'disconnected', kind: this.kind };
  private readonly listeners: TransportListeners;
  private readonly options: LocalWSOptions;
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private intentionalClose = false;
  private reconnectAttempt = 0;

  constructor(listeners: TransportListeners, options: LocalWSOptions) {
    this.listeners = listeners;
    this.options = options;
  }

  getStatus(): TransportStatus {
    return { ...this.status };
  }

  private setStatus(next: Partial<TransportStatus>): void {
    this.status = { ...this.status, ...next, kind: this.kind };
    this.listeners.onStatusChange(this.getStatus());
  }

  private candidatePorts(): number[] {
    if (
      typeof this.options.customPort === 'number' &&
      Number.isInteger(this.options.customPort) &&
      this.options.customPort >= 1024 &&
      this.options.customPort <= 65535
    ) {
      return [this.options.customPort];
    }
    return [...(this.options.ports ?? DEFAULT_WS_PORTS)];
  }

  async connect(): Promise<boolean> {
    this.intentionalClose = false;
    this.clearTimers();
    this.reconnectAttempt = 0;
    return this.probeAndConnect();
  }

  private async probeAndConnect(): Promise<boolean> {
    const ports = this.candidatePorts();
    this.setStatus({ state: this.reconnectAttempt > 0 ? 'reconnecting' : 'connecting', lastError: undefined });

    for (const port of ports) {
      const url = `ws://127.0.0.1:${port}/ws`;
      const ws = await this.tryOpen(url, this.options.connectTimeoutMs ?? 1_500);
      if (ws) {
        this.attachSocket(ws, url);
        this.reconnectAttempt = 0;
        this.setStatus({ state: 'connected', endpoint: url, attempt: 0, lastError: undefined });
        return true;
      }
    }

    this.setStatus({
      state: 'failed',
      lastError: `Unable to reach local RPC Helper on ports: ${ports.join(', ')}`,
    });
    return false;
  }

  private tryOpen(url: string, timeoutMs: number): Promise<WebSocketLike | null> {
    const factory: WebSocketFactory =
      this.options.wsFactory ?? ((u) => new WebSocket(u) as unknown as WebSocketLike);

    return new Promise((resolve) => {
      let settled = false;
      let ws: WebSocketLike;
      try {
        ws = factory(url);
      } catch {
        resolve(null);
        return;
      }

      const timer = setTimeout(() => {
        if (!settled) {
          settled = true;
          try {
            ws.close();
          } catch {
            // ignore
          }
          resolve(null);
        }
      }, timeoutMs);

      ws.onopen = () => {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          resolve(ws);
        }
      };

      ws.onerror = () => {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          resolve(null);
        }
      };

      ws.onclose = () => {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          resolve(null);
        }
      };
    });
  }

  private attachSocket(ws: WebSocketLike, url: string): void {
    this.socket = ws;
    ws.onmessage = (ev) => {
      try {
        const text = typeof ev.data === 'string' ? ev.data : String(ev.data);
        const envelope = parseEnvelope(text);
        if (envelope.type === 'pair.challenge') {
          this.setStatus({ state: 'pairing', endpoint: url });
        } else if (envelope.type === 'hello.ack') {
          this.setStatus({ state: 'connected', endpoint: url });
        }
        this.listeners.onMessage(envelope);
      } catch (err) {
        this.setStatus({ lastError: err instanceof Error ? err.message : String(err) });
      }
    };

    ws.onclose = () => {
      this.clearHeartbeat();
      this.socket = null;
      if (this.intentionalClose) {
        this.setStatus({ state: 'disconnected', lastError: undefined });
        return;
      }
      this.scheduleBoundedReconnect();
    };

    ws.onerror = () => {
      // onclose handles reconnect transition
    };

    this.startHeartbeat();
  }

  private startHeartbeat(): void {
    this.clearHeartbeat();
    const interval = this.options.heartbeatMs ?? HEARTBEAT_INTERVAL_MS;
    if (interval <= 0) return;
    this.heartbeatTimer = setInterval(() => {
      if (this.socket && this.socket.readyState === WS_OPEN) {
        const ping = createEnvelope('ping', { clientInstanceId: this.options.clientInstanceId });
        try {
          this.socket.send(serializeEnvelope(ping));
        } catch {
          // next close event triggers bounded reconnect
        }
      }
    }, interval);
  }

  private scheduleBoundedReconnect(): void {
    const schedule = this.options.backoffMs ?? RECONNECT_BACKOFF_MS;
    if (this.reconnectAttempt >= schedule.length) {
      this.setStatus({
        state: 'failed',
        attempt: this.reconnectAttempt,
        maxAttempts: schedule.length,
        lastError: 'Local RPC Helper disconnected after maximum reconnect attempts',
      });
      return;
    }

    const delay = schedule[this.reconnectAttempt];
    this.reconnectAttempt += 1;
    this.setStatus({
      state: 'reconnecting',
      attempt: this.reconnectAttempt,
      maxAttempts: schedule.length,
      lastError: 'Connection lost; attempting lightweight reconnect',
    });

    this.reconnectTimer = setTimeout(async () => {
      if (this.intentionalClose) return;
      const ok = await this.probeAndConnect();
      if (!ok && !this.intentionalClose) {
        this.scheduleBoundedReconnect();
      }
    }, delay);
  }

  async send(envelope: AnyWireEnvelope): Promise<void> {
    if (!this.socket || this.socket.readyState !== WS_OPEN) {
      throw new Error('LocalWSTransport is not connected');
    }
    const encoded = serializeEnvelope(envelope);
    this.socket.send(encoded);
  }

  disconnect(intentional = true): void {
    this.intentionalClose = intentional;
    this.clearTimers();
    if (this.socket) {
      try {
        this.socket.close(1000, 'Client disconnect');
      } catch {
        // ignore
      }
      this.socket = null;
    }
    this.setStatus({ state: 'disconnected', attempt: 0, lastError: undefined });
  }

  private clearHeartbeat(): void {
    if (this.heartbeatTimer) {
      clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
  }

  private clearTimers(): void {
    this.clearHeartbeat();
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }
}
