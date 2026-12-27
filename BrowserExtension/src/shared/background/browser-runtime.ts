import type { ElementRiskHint } from '../policy/policy-engine';
import type { NativeRuntimeLike } from '../protocol/native-transport';
import type { AtomicActionName } from '../protocol/schema';
import type { RuntimeUiMessage } from '../ui/bridge';
import type { ContentExecResult, TabExecutionAdapter, TabMeta } from './command-router';
import type { ServiceCoordinator } from './service-coordinator';

export function createBrowserNativeRuntime(): NativeRuntimeLike | null {
  if (typeof chrome === 'undefined' || typeof chrome.runtime?.connectNative !== 'function') {
    return null;
  }
  return {
    connectNative: (hostName) => chrome.runtime.connectNative(hostName),
    sendNativeMessage: (hostName, message) =>
      new Promise((resolve, reject) => {
        chrome.runtime.sendNativeMessage(hostName, message as object, (resp) => {
          if (chrome.runtime.lastError) {
            reject(new Error(chrome.runtime.lastError.message));
          } else {
            resolve(resp);
          }
        });
      }),
    get lastError() {
      return chrome.runtime.lastError;
    },
  };
}

function toTabMeta(tab: chrome.tabs.Tab): TabMeta {
  return {
    tabId: tab.id ?? -1,
    windowId: tab.windowId ?? 0,
    url: tab.url,
    title: tab.title,
  };
}

function sendTabMessage<T>(tabId: number, payload: unknown): Promise<T> {
  return new Promise((resolve, reject) => {
    chrome.tabs.sendMessage(tabId, payload, (response) => {
      if (chrome.runtime.lastError) {
        reject(new Error(chrome.runtime.lastError.message));
      } else {
        resolve(response as T);
      }
    });
  });
}

async function ensureContentScriptAndSend<T>(tabId: number, payload: unknown): Promise<T> {
  try {
    return await sendTabMessage<T>(tabId, payload);
  } catch {
    if (chrome.scripting?.executeScript) {
      await chrome.scripting.executeScript({
        target: { tabId },
        files: ['content.js'],
      });
      return await sendTabMessage<T>(tabId, payload);
    }
    throw new Error('无法向当前标签页注入执行脚本，请刷新页面或检查浏览器站点权限。');
  }
}

export function createWebExtensionTabAdapter(): TabExecutionAdapter {
  return {
    async getTab(tabId) {
      try {
        const tab = await chrome.tabs.get(tabId);
        return tab.id !== undefined ? toTabMeta(tab) : null;
      } catch {
        return null;
      }
    },

    async getActiveTab(windowId) {
      const query: chrome.tabs.QueryInfo =
        windowId !== undefined && windowId > 0
          ? { active: true, windowId }
          : { active: true, currentWindow: true };
      const tabs = await chrome.tabs.query(query);
      const first = tabs[0];
      return first && first.id !== undefined ? toTabMeta(first) : null;
    },

    async openTab(url, windowId) {
      const created = await chrome.tabs.create({
        url,
        active: true,
        ...(windowId && windowId > 0 ? { windowId } : {}),
      });
      return toTabMeta(created);
    },

    async switchTab(tabId) {
      await chrome.tabs.update(tabId, { active: true });
    },

    async closeTab(tabId) {
      await chrome.tabs.remove(tabId);
    },

    async navigateTab(tabId, url) {
      await chrome.tabs.update(tabId, { url });
    },

    async goBack(tabId) {
      await chrome.tabs.goBack(tabId);
    },

    async captureVisibleTab(windowId) {
      return new Promise<string>((resolve, reject) => {
        chrome.tabs.captureVisibleTab(windowId, { format: 'jpeg', quality: 65 }, (dataUrl) => {
          if (chrome.runtime.lastError || !dataUrl) {
            reject(new Error(chrome.runtime.lastError?.message ?? '截图失败'));
          } else {
            resolve(dataUrl);
          }
        });
      });
    },

    async inspectElementRef(tabId, ref) {
      const res = await ensureContentScriptAndSend<{ hint?: ElementRiskHint }>(tabId, {
        type: 'bg.inspect_ref',
        ref,
      });
      return res?.hint;
    },

    async executeInTab(tabId, action: AtomicActionName, params: Record<string, unknown>) {
      return ensureContentScriptAndSend<ContentExecResult>(tabId, {
        type: 'bg.dom_exec',
        action,
        params,
      });
    },
  };
}

export function registerBackgroundUiHandlers(
  coordinator: ServiceCoordinator,
  adapter: TabExecutionAdapter,
  options: { broadcastToContentTabs?: boolean } = {},
): void {
  // Broadcast snapshot updates to extension UI pages (Side Panel / Popup) and optionally Safari overlay tabs
  coordinator.subscribe((snapshot) => {
    try {
      chrome.runtime.sendMessage({ type: 'bg.state_snapshot', snapshot }, () => {
        void chrome.runtime.lastError; // ignore if no extension page is open
      });
    } catch {
      // ignore
    }

    if (options.broadcastToContentTabs && chrome.tabs?.query) {
      chrome.tabs.query({ active: true }, (tabs) => {
        for (const tab of tabs) {
          if (tab.id !== undefined && tab.url && /^https?:\/\//i.test(tab.url)) {
            chrome.tabs.sendMessage(tab.id, { type: 'bg.state_snapshot', snapshot }, () => {
              void chrome.runtime.lastError;
            });
          }
        }
      });
    }
  });

  chrome.runtime.onMessage.addListener((message: unknown, sender, sendResponse) => {
    if (!message || typeof message !== 'object') return false;
    const msg = message as RuntimeUiMessage | { type: string; [k: string]: unknown };

    const respondAsync = async (): Promise<unknown> => {
      switch (msg.type) {
        case 'ui.get_snapshot':
          return coordinator.getSnapshot();
        case 'ui.accept_disclaimer':
          return coordinator.acceptDisclaimer();
        case 'ui.update_settings':
          return coordinator.updateSettings(
            (msg as Extract<RuntimeUiMessage, { type: 'ui.update_settings' }>).patch,
          );
        case 'ui.reconnect':
          return coordinator.connect();
        case 'ui.confirm_pair': {
          const m = msg as Extract<RuntimeUiMessage, { type: 'ui.confirm_pair' }>;
          await coordinator.confirmPair(m.code, m.accepted);
          return true;
        }
        case 'ui.respond_external_request': {
          const m = msg as Extract<RuntimeUiMessage, { type: 'ui.respond_external_request' }>;
          const senderIsWebTab = Boolean(
            sender.tab?.id && sender.tab.url && /^https?:\/\//i.test(sender.tab.url),
          );
          const activeTab =
            senderIsWebTab && sender.tab?.id
              ? {
                  tabId: sender.tab.id,
                  windowId: sender.tab.windowId ?? m.windowId ?? 0,
                  url: sender.tab.url ?? '',
                  title: sender.tab.title ?? '',
                }
              : undefined;
          return coordinator.respondExternalRequest(m.taskId, m.accepted, {
            windowId: (senderIsWebTab ? sender.tab?.windowId : undefined) ?? m.windowId,
            activeTab,
          });
        }
        case 'ui.start_task': {
          const m = msg as Extract<RuntimeUiMessage, { type: 'ui.start_task' }>;
          const senderIsWebTab = Boolean(
            sender.tab?.id && sender.tab.url && /^https?:\/\//i.test(sender.tab.url),
          );
          const activeTab =
            senderIsWebTab && sender.tab?.id
              ? {
                  tabId: sender.tab.id,
                  url: sender.tab.url ?? '',
                  title: sender.tab.title ?? '',
                }
              : undefined;
          return coordinator.startTask({
            prompt: m.prompt,
            agentId: m.agentId,
            windowId: (senderIsWebTab ? sender.tab?.windowId : undefined) ?? m.windowId,
            activeTab,
          });
        }
        case 'ui.cancel_task':
          await coordinator.cancelTask();
          return true;
        case 'ui.respond_approval': {
          const m = msg as Extract<RuntimeUiMessage, { type: 'ui.respond_approval' }>;
          await coordinator.respondApproval(m.requestId, m.decision);
          return true;
        }
        case 'ui.resume_takeover':
          await coordinator.resumeTakeover();
          return true;
        case 'ui.start_voice': {
          const m = msg as Extract<RuntimeUiMessage, { type: 'ui.start_voice' }>;
          return coordinator.startVoice(sender.tab?.windowId ?? m.windowId);
        }
        case 'ui.stop_voice': {
          const m = msg as Extract<RuntimeUiMessage, { type: 'ui.stop_voice' }>;
          await coordinator.stopVoice(sender.tab?.windowId ?? m.windowId);
          return true;
        }
        case 'ui.get_current_tab': {
          if (sender.tab?.id && sender.tab.url && /^https?:\/\//i.test(sender.tab.url)) {
            return {
              tabId: sender.tab.id,
              windowId: sender.tab.windowId ?? 0,
              url: sender.tab.url ?? '',
              title: sender.tab.title ?? '',
            };
          }
          const active = await adapter.getActiveTab();
          return active
            ? {
                tabId: active.tabId,
                windowId: active.windowId,
                url: active.url ?? '',
                title: active.title ?? '',
              }
            : null;
        }
        case 'ui.safari_open_drawer_on_url': {
          const url = String((msg as { url?: string }).url ?? 'https://www.douyin.com');
          const created = await adapter.openTab(url);
          return { ok: true, tabId: created.tabId };
        }
        default:
          return undefined;
      }
    };

    if (typeof msg.type === 'string' && msg.type.startsWith('ui.')) {
      respondAsync()
        .then((res) => sendResponse(res))
        .catch((err) =>
          sendResponse({
            ok: false,
            errorCode: 'EXECUTION_ERROR',
            message: err instanceof Error ? err.message : String(err),
          }),
        );
      return true;
    }

    return false;
  });
}
