import {
  NATIVE_HOST_NAME,
  parseEnvelope,
  serializeEnvelope,
  type AnyWireEnvelope,
} from './schema';
import type { HelperTransport, TransportListeners, TransportStatus } from './transport';

export interface NativePortLike {
  postMessage(message: unknown): void;
  disconnect(): void;
  onMessage: { addListener(cb: (msg: unknown) => void): void };
  onDisconnect: { addListener(cb: () => void): void };
}

export interface NativeRuntimeLike {
  connectNative?: (hostName: string) => NativePortLike;
  sendNativeMessage?: (hostName: string, message: unknown) => Promise<unknown>;
  lastError?: { message?: string };
}

export class NativeMessagingTransport implements HelperTransport {
  readonly kind = 'native-messaging' as const;
  private port: NativePortLike | null = null;
  private status: TransportStatus = { state: 'disconnected', kind: this.kind };
  private readonly hostName: string;
  private readonly runtime: NativeRuntimeLike;
  private readonly listeners: TransportListeners;
  private intentionalClose = false;

  constructor(
    runtime: NativeRuntimeLike,
    listeners: TransportListeners,
    hostName = NATIVE_HOST_NAME,
  ) {
    this.runtime = runtime;
    this.listeners = listeners;
    this.hostName = hostName;
  }

  getStatus(): TransportStatus {
    return { ...this.status };
  }

  private setStatus(next: Partial<TransportStatus>): void {
    this.status = { ...this.status, ...next, kind: this.kind };
    this.listeners.onStatusChange(this.getStatus());
  }

  async connect(): Promise<boolean> {
    this.intentionalClose = false;
    this.setStatus({ state: 'connecting', endpoint: `native://${this.hostName}`, lastError: undefined });

    if (typeof this.runtime.connectNative === 'function') {
      try {
        const port = this.runtime.connectNative(this.hostName);
        this.port = port;
        port.onMessage.addListener((raw) => {
          try {
            const env = parseEnvelope(raw);
            this.listeners.onMessage(env);
          } catch (err) {
            this.setStatus({ lastError: err instanceof Error ? err.message : String(err) });
          }
        });
        port.onDisconnect.addListener(() => {
          const reason = this.runtime.lastError?.message ?? 'Native host disconnected';
          this.port = null;
          this.setStatus({
            state: this.intentionalClose ? 'disconnected' : 'failed',
            lastError: this.intentionalClose ? undefined : reason,
          });
        });
        this.setStatus({ state: 'connected' });
        return true;
      } catch (err) {
        this.setStatus({
          state: 'failed',
          lastError: err instanceof Error ? err.message : String(err),
        });
        return false;
      }
    }

    // Safari Web Extension fallback when only sendNativeMessage is exposed
    if (typeof this.runtime.sendNativeMessage === 'function') {
      this.setStatus({ state: 'connected' });
      return true;
    }

    this.setStatus({ state: 'failed', lastError: 'Native messaging API unavailable' });
    return false;
  }

  async send(envelope: AnyWireEnvelope): Promise<void> {
    // Enforce 800 KB payload guard before transmitting over Native Messaging
    serializeEnvelope(envelope);

    if (this.port) {
      this.port.postMessage(envelope);
      return;
    }

    if (typeof this.runtime.sendNativeMessage === 'function') {
      const reply = await this.runtime.sendNativeMessage(this.hostName, envelope);
      if (reply) {
        const parsed = parseEnvelope(reply);
        this.listeners.onMessage(parsed);
      }
      return;
    }

    throw new Error('NativeMessagingTransport is not connected');
  }

  disconnect(intentional = true): void {
    this.intentionalClose = intentional;
    if (this.port) {
      try {
        this.port.disconnect();
      } catch {
        // ignore
      }
      this.port = null;
    }
    this.setStatus({ state: 'disconnected', lastError: undefined });
  }
}
