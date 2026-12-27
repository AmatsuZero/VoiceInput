import React from 'react';
import { createRoot } from 'react-dom/client';
import type { ControlPanelBridge, ControlPanelSnapshot } from './types';
import { UniversalControlPanel } from './UniversalControlPanel';

interface WebKitMessageHandler {
  postMessage(payload: unknown): void;
}

declare global {
  interface Window {
    webkit?: {
      messageHandlers?: {
        voiceinputHUD?: WebKitMessageHandler;
      };
    };
    __VOICEINPUT_HUD_PUSH__?: (snapshot: ControlPanelSnapshot) => void;
    __VOICEINPUT_HUD_RESPONSE__?: (id: string, payload: unknown) => void;
  }
}

const DEFAULT_SNAPSHOT: ControlPanelSnapshot = {
  connectionState: 'connecting',
  availableTargets: [],
  activeTarget: null,
  availableAgents: [],
  selectedAgentId: 'codex',
  voiceRecording: false,
  task: null,
};

function createNativeHUDBridge(): ControlPanelBridge {
  let latestSnapshot: ControlPanelSnapshot = DEFAULT_SNAPSHOT;
  const listeners = new Set<(snapshot: ControlPanelSnapshot) => void>();
  const pending = new Map<string, (value: unknown) => void>();
  let seq = 0;

  window.__VOICEINPUT_HUD_PUSH__ = (next) => {
    latestSnapshot = next;
    for (const listener of listeners) {
      listener(next);
    }
  };

  window.__VOICEINPUT_HUD_RESPONSE__ = (id, payload) => {
    const resolver = pending.get(id);
    if (resolver) {
      pending.delete(id);
      resolver(payload);
    }
  };

  const invoke = <T,>(action: string, params?: Record<string, unknown>): Promise<T> => {
    const handler = window.webkit?.messageHandlers?.voiceinputHUD;
    if (!handler) {
      return Promise.resolve({ ok: false, message: '未检测到宿主桥接通道' } as T);
    }
    const id = `hud_${++seq}`;
    return new Promise<T>((resolve) => {
      pending.set(id, (value) => resolve(value as T));
      handler.postMessage({ id, action, params: params ?? {} });
      window.setTimeout(() => {
        if (pending.has(id)) {
          pending.delete(id);
          resolve({ ok: false, message: '宿主响应超时' } as T);
        }
      }, 10_000);
    });
  };

  return {
    async getSnapshot() {
      const handler = window.webkit?.messageHandlers?.voiceinputHUD;
      if (handler) {
        const remote = await invoke<ControlPanelSnapshot>('getSnapshot');
        if (remote && 'connectionState' in remote) {
          latestSnapshot = remote;
        }
      }
      return latestSnapshot;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    async selectTarget(appId) {
      await invoke('selectTarget', { appId });
    },
    async selectAgent(agentId) {
      await invoke('selectAgent', { agentId });
    },
    startTask(input) {
      return invoke('startTask', input);
    },
    async stopTask(taskId) {
      await invoke('stopTask', { taskId });
    },
    rollbackTask(taskId, options) {
      return invoke('rollbackTask', { taskId, force: Boolean(options?.force) });
    },
    async decideApproval(approvalId, decision) {
      await invoke('decideApproval', { approvalId, decision });
    },
    async decideCheckpointFallback(taskId, decision) {
      await invoke('decideCheckpointFallback', { taskId, decision });
    },
    async toggleVoiceInput() {
      await invoke('toggleVoiceInput');
    },
    setInputFocus(focused) {
      window.webkit?.messageHandlers?.voiceinputHUD?.postMessage({
        action: 'setInputFocus',
        params: { focused },
      });
    },
    setDisplayMode(mode) {
      window.webkit?.messageHandlers?.voiceinputHUD?.postMessage({
        action: 'setDisplayMode',
        params: { mode },
      });
    },
  };
}

const rootEl = document.getElementById('root');
if (rootEl) {
  createRoot(rootEl).render(
    <React.StrictMode>
      <UniversalControlPanel bridge={createNativeHUDBridge()} initialMode="compact" />
    </React.StrictMode>,
  );
}
