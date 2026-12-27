import riskRules from './risk-rules.json';
import { generateId } from '../protocol/schema';

export type AccessControlMode = 'blacklist' | 'whitelist';
export type VoiceAutoSendMode = 'countdown_2s' | 'manual';

export interface ExtensionSettings {
  clientInstanceId: string;
  disclaimerAcceptedVersion: string | null;
  disclaimerAcceptedAt: number | null;
  accessControlMode: AccessControlMode;
  blacklistDomains: string[];
  whitelistDomains: string[];
  voiceAutoSendMode: VoiceAutoSendMode;
  customWsPort: number | null;
  preferredAgentId: string;
  pairToken: string | null;
  safariDrawerWidth: number;
}

export interface StorageBackend {
  get(keys: string[]): Promise<Record<string, unknown>>;
  set(items: Record<string, unknown>): Promise<void>;
}

const SETTINGS_KEY = 'voiceinput_ext_settings_v1';

export function createDefaultSettings(): ExtensionSettings {
  return {
    clientInstanceId: generateId('ext'),
    disclaimerAcceptedVersion: null,
    disclaimerAcceptedAt: null,
    accessControlMode: 'blacklist',
    blacklistDomains: [...riskRules.defaultBlacklistDomains],
    whitelistDomains: [],
    voiceAutoSendMode: 'countdown_2s',
    customWsPort: null,
    preferredAgentId: 'claude-code',
    pairToken: null,
    safariDrawerWidth: 380,
  };
}

export function createChromeStorageBackend(): StorageBackend {
  if (typeof chrome !== 'undefined' && chrome.storage?.local) {
    return {
      get: (keys) =>
        new Promise((resolve, reject) => {
          chrome.storage.local.get(keys, (items) => {
            if (chrome.runtime?.lastError) {
              reject(new Error(chrome.runtime.lastError.message));
            } else {
              resolve(items);
            }
          });
        }),
      set: (items) =>
        new Promise((resolve, reject) => {
          chrome.storage.local.set(items, () => {
            if (chrome.runtime?.lastError) {
              reject(new Error(chrome.runtime.lastError.message));
            } else {
              resolve();
            }
          });
        }),
    };
  }

  // Fallback in-memory backend for tests / non-extension contexts
  const mem = new Map<string, unknown>();
  return {
    async get(keys) {
      const out: Record<string, unknown> = {};
      for (const k of keys) {
        if (mem.has(k)) out[k] = mem.get(k);
      }
      return out;
    },
    async set(items) {
      for (const [k, v] of Object.entries(items)) {
        mem.set(k, v);
      }
    },
  };
}

export function normalizeDomainRule(raw: string): string | null {
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed) return null;
  let host = trimmed;
  try {
    if (host.includes('://')) {
      host = new URL(host).hostname.toLowerCase();
    } else {
      host = host.split('/')[0].split(':')[0];
    }
  } catch {
    return null;
  }
  host = host.replace(/^\*\./, '').replace(/^\.+|\.+$/g, '');
  if (!host || !/^[a-z0-9.-]+$/.test(host) || !host.includes('.')) {
    return null;
  }
  return host;
}

export class SettingsStore {
  private readonly backend: StorageBackend;
  private cached: ExtensionSettings | null = null;
  private readonly listeners = new Set<(settings: ExtensionSettings) => void>();

  constructor(backend: StorageBackend = createChromeStorageBackend()) {
    this.backend = backend;
  }

  async load(): Promise<ExtensionSettings> {
    if (this.cached) return this.cached;
    const raw = await this.backend.get([SETTINGS_KEY]);
    const saved = raw[SETTINGS_KEY] as Partial<ExtensionSettings> | undefined;
    const defaults = createDefaultSettings();
    const merged: ExtensionSettings = {
      ...defaults,
      ...(saved ?? {}),
      clientInstanceId: saved?.clientInstanceId || defaults.clientInstanceId,
      blacklistDomains: Array.isArray(saved?.blacklistDomains)
        ? saved.blacklistDomains
        : defaults.blacklistDomains,
      whitelistDomains: Array.isArray(saved?.whitelistDomains)
        ? saved.whitelistDomains
        : defaults.whitelistDomains,
    };
    this.cached = merged;
    if (!saved?.clientInstanceId) {
      await this.backend.set({ [SETTINGS_KEY]: merged });
    }
    return merged;
  }

  async update(patch: Partial<ExtensionSettings>): Promise<ExtensionSettings> {
    const current = await this.load();
    const next: ExtensionSettings = {
      ...current,
      ...patch,
      clientInstanceId: current.clientInstanceId, // immutable per install
    };
    this.cached = next;
    await this.backend.set({ [SETTINGS_KEY]: next });
    for (const listener of this.listeners) {
      listener(next);
    }
    return next;
  }

  async acceptDisclaimer(): Promise<ExtensionSettings> {
    return this.update({
      disclaimerAcceptedVersion: riskRules.currentDisclaimerVersion,
      disclaimerAcceptedAt: Date.now(),
    });
  }

  isDisclaimerAccepted(settings: ExtensionSettings): boolean {
    return settings.disclaimerAcceptedVersion === riskRules.currentDisclaimerVersion;
  }

  subscribe(listener: (settings: ExtensionSettings) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
}

export const CURRENT_DISCLAIMER_VERSION = riskRules.currentDisclaimerVersion;
