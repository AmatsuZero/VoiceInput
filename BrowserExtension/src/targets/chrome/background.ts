import { NativeMessagingTransport } from '../../shared/protocol/native-transport';
import { LocalWSTransport } from '../../shared/protocol/ws-transport';
import { SettingsStore } from '../../shared/policy/settings-store';
import { ServiceCoordinator } from '../../shared/background/service-coordinator';
import {
  createBrowserNativeRuntime,
  createWebExtensionTabAdapter,
  registerBackgroundUiHandlers,
} from '../../shared/background/browser-runtime';

const settingsStore = new SettingsStore();
const tabAdapter = createWebExtensionTabAdapter();

const coordinator = new ServiceCoordinator({
  browserType: 'chrome',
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

if (chrome.sidePanel?.setPanelBehavior) {
  chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(() => {
    // non-fatal
  });
}

registerBackgroundUiHandlers(coordinator, tabAdapter, { broadcastToContentTabs: false });

void coordinator.init();
