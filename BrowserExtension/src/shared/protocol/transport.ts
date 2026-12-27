import type { AnyWireEnvelope } from './schema';

export type TransportState =
  | 'disconnected'
  | 'connecting'
  | 'pairing'
  | 'connected'
  | 'reconnecting'
  | 'failed';

export type TransportKind = 'native-messaging' | 'local-ws';

export interface TransportStatus {
  state: TransportState;
  kind: TransportKind | null;
  endpoint?: string;
  attempt?: number;
  maxAttempts?: number;
  lastError?: string;
}

export interface TransportListeners {
  onMessage: (envelope: AnyWireEnvelope) => void;
  onStatusChange: (status: TransportStatus) => void;
}

export interface HelperTransport {
  readonly kind: TransportKind;
  connect(): Promise<boolean>;
  send(envelope: AnyWireEnvelope): Promise<void>;
  disconnect(intentional?: boolean): void;
  getStatus(): TransportStatus;
}
