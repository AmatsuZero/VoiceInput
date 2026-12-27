import { NativeMessagingTransport } from '../../shared/protocol/native-transport';
import { LocalWSTransport } from '../../shared/protocol/ws-transport';
import { SettingsStore } from '../../shared/policy/settings-store';
import { ServiceCoordinator } from '../../shared/background/service-coordinator';
import {
  createBrowserNativeRuntime,
  createWebExtensionTabAdapter,
  registerBackgroundUiHandlers,
} from '../../shared/background/browser-runtime';

interface FirefoxSidebarActionApi {
  toggle?: () => Promise<void>;
  open?: () => Promise<void>;
}

function getFirefoxSidebarAction(): FirefoxSidebarActionApi | undefined {
  const g = globalThis as unknown as {
    browser?: { sidebarAction?: FirefoxSidebarActionApi };
    chrome?: { sidebarAction?: FirefoxSidebarActionApi };
  };
  return g.browser?.sidebarAction ?? g.chrome?.sidebarAction;
}

const settingsStore = new SettingsStore();
const tabAdapter = createWebExtensionTabAdapter();

const coordinator = new ServiceCoordinator({
  browserType: 'firefox',
  settingsStore,
  adapter: tabAdapter,
  transportFactory: {
    createTransports: (settings, callbacks) => {
      const transports = [];
      const nativeRuntime = createBrowserNativeRuntime();
      if (nativeRuntime) {
        transports.push(new NativeMessagingTransport(nativeRuntime, callbacks));
      }
      transports.push(
        new LocalWSTransport(callbacks, {
          clientInstanceId: settings.clientInstanceId,
          customPort: settings.customWsPort ?? undefined,
        }),
      );
      return transports;
    },
  },
});

// Must invoke sidebarAction synchronously inside user-gesture callback for Firefox MV3
if (chrome.action?.onClicked) {
  chrome.action.onClicked.addListener(() => {
    const sidebarAction = getFirefoxSidebarAction();
    if (sidebarAction?.toggle) {
      void sidebarAction.toggle().catch(() => {
        // non-fatal
      });
    } else if (sidebarAction?.open) {
      void sidebarAction.open().catch(() => {
        // non-fatal
      });
    }
  });
}

registerBackgroundUiHandlers(coordinator, tabAdapter, { broadcastToContentTabs: false });

void coordinator.init();
