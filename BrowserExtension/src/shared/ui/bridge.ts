import type { PanelStateSnapshot } from '../background/session-store';
import type { ExtensionSettings } from '../policy/settings-store';

export interface ActiveTabDisplay {
  tabId?: number;
  windowId: number;
  url: string;
  title: string;
}

export interface PanelClientBridge {
  getSnapshot(): Promise<PanelStateSnapshot>;
  subscribe(listener: (snap: PanelStateSnapshot) => void): () => void;
  getCurrentTab(): Promise<ActiveTabDisplay | null>;
  acceptDisclaimer(): Promise<PanelStateSnapshot>;
  updateSettings(patch: Partial<ExtensionSettings>): Promise<PanelStateSnapshot>;
  reconnect(): Promise<boolean>;
  confirmPair(code: string, accepted: boolean): Promise<void>;
  respondExternalRequest?(
    taskId: string,
    accepted: boolean,
    windowId?: number,
  ): Promise<{ ok: boolean; errorCode?: string; message?: string }>;
  startTask(input: {
    prompt: string;
    agentId: string;
    windowId: number;
  }): Promise<{ ok: boolean; errorCode?: string; message?: string }>;
  cancelTask(): Promise<void>;
  respondApproval(requestId: string, decision: 'approve' | 'reject' | 'takeover'): Promise<void>;
  resumeTakeover(): Promise<void>;
  startVoice(windowId: number): Promise<{ ok: boolean; errorCode?: string; message?: string }>;
  stopVoice(windowId: number): Promise<void>;
}

export type RuntimeUiMessage =
  | { type: 'ui.get_snapshot' }
  | { type: 'ui.accept_disclaimer' }
  | { type: 'ui.update_settings'; patch: Partial<ExtensionSettings> }
  | { type: 'ui.reconnect' }
  | { type: 'ui.confirm_pair'; code: string; accepted: boolean }
  | { type: 'ui.respond_external_request'; taskId: string; accepted: boolean; windowId?: number }
  | { type: 'ui.start_task'; prompt: string; agentId: string; windowId: number }
  | { type: 'ui.cancel_task' }
  | { type: 'ui.respond_approval'; requestId: string; decision: 'approve' | 'reject' | 'takeover' }
  | { type: 'ui.resume_takeover' }
  | { type: 'ui.start_voice'; windowId: number }
  | { type: 'ui.stop_voice'; windowId: number }
  | { type: 'ui.get_current_tab' };

function sendRuntimeMessage<T>(msg: RuntimeUiMessage): Promise<T> {
  return new Promise((resolve, reject) => {
    chrome.runtime.sendMessage(msg, (response) => {
      if (chrome.runtime.lastError) {
        reject(new Error(chrome.runtime.lastError.message));
      } else {
        resolve(response as T);
      }
    });
  });
}

export function createRuntimePanelBridge(): PanelClientBridge {
  return {
    getSnapshot: () => sendRuntimeMessage<PanelStateSnapshot>({ type: 'ui.get_snapshot' }),
    subscribe: (listener) => {
      const handler = (msg: unknown) => {
        if (
          msg &&
          typeof msg === 'object' &&
          (msg as Record<string, unknown>).type === 'bg.state_snapshot'
        ) {
          listener((msg as { snapshot: PanelStateSnapshot }).snapshot);
        }
      };
      chrome.runtime.onMessage.addListener(handler);
      return () => chrome.runtime.onMessage.removeListener(handler);
    },
    getCurrentTab: () => sendRuntimeMessage<ActiveTabDisplay | null>({ type: 'ui.get_current_tab' }),
    acceptDisclaimer: () =>
      sendRuntimeMessage<PanelStateSnapshot>({ type: 'ui.accept_disclaimer' }),
    updateSettings: (patch) =>
      sendRuntimeMessage<PanelStateSnapshot>({ type: 'ui.update_settings', patch }),
    reconnect: () => sendRuntimeMessage<boolean>({ type: 'ui.reconnect' }),
    confirmPair: (code, accepted) =>
      sendRuntimeMessage<void>({ type: 'ui.confirm_pair', code, accepted }),
    respondExternalRequest: (taskId, accepted, windowId) =>
      sendRuntimeMessage({ type: 'ui.respond_external_request', taskId, accepted, windowId }),
    startTask: ({ prompt, agentId, windowId }) =>
      sendRuntimeMessage({ type: 'ui.start_task', prompt, agentId, windowId }),
    cancelTask: () => sendRuntimeMessage<void>({ type: 'ui.cancel_task' }),
    respondApproval: (requestId, decision) =>
      sendRuntimeMessage<void>({ type: 'ui.respond_approval', requestId, decision }),
    resumeTakeover: () => sendRuntimeMessage<void>({ type: 'ui.resume_takeover' }),
    startVoice: (windowId) => sendRuntimeMessage({ type: 'ui.start_voice', windowId }),
    stopVoice: (windowId) => sendRuntimeMessage<void>({ type: 'ui.stop_voice', windowId }),
  };
}
