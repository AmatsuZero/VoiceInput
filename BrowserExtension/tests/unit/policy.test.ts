import { describe, it, expect } from 'vitest';
import {
  PolicyEngine,
  checkDomainAccess,
  domainMatchesRule,
} from '../../src/shared/policy/policy-engine';
import {
  CURRENT_DISCLAIMER_VERSION,
  createDefaultSettings,
  normalizeDomainRule,
  type ExtensionSettings,
} from '../../src/shared/policy/settings-store';

function makeAcceptedSettings(overrides: Partial<ExtensionSettings> = {}): ExtensionSettings {
  return {
    ...createDefaultSettings(),
    disclaimerAcceptedVersion: CURRENT_DISCLAIMER_VERSION,
    disclaimerAcceptedAt: Date.now(),
    ...overrides,
  };
}

describe('domain matching & normalization', () => {
  it('normalizes urls, wildcards, and rejects invalid strings', () => {
    expect(normalizeDomainRule('https://www.Douyin.com/user/123')).toBe('www.douyin.com');
    expect(normalizeDomainRule('*.zhihu.com')).toBe('zhihu.com');
    expect(normalizeDomainRule('  feishu.cn  ')).toBe('feishu.cn');
    expect(normalizeDomainRule('localhost')).toBeNull();
    expect(normalizeDomainRule('')).toBeNull();
  });

  it('matches exact domain and subdomains without false positives', () => {
    expect(domainMatchesRule('douyin.com', 'douyin.com')).toBe(true);
    expect(domainMatchesRule('www.douyin.com', 'douyin.com')).toBe(true);
    expect(domainMatchesRule('notdouyin.com', 'douyin.com')).toBe(false);
  });

  it('enforces blacklist mode, strict whitelist mode, and privileged schemes', () => {
    const blackSettings = makeAcceptedSettings({
      accessControlMode: 'blacklist',
      blacklistDomains: ['zhihu.com'],
    });
    expect(checkDomainAccess('https://www.zhihu.com/hot', blackSettings).allowed).toBe(false);
    expect(checkDomainAccess('https://www.douyin.com', blackSettings).allowed).toBe(true);
    expect(checkDomainAccess('chrome://settings', blackSettings).allowed).toBe(false);
    expect(checkDomainAccess('safari-web-extension://abc/popup.html', blackSettings).allowed).toBe(false);

    const whiteSettings = makeAcceptedSettings({
      accessControlMode: 'whitelist',
      whitelistDomains: ['douyin.com'],
    });
    expect(checkDomainAccess('https://www.douyin.com/search', whiteSettings).allowed).toBe(true);
    expect(checkDomainAccess('https://www.bilibili.com', whiteSettings).allowed).toBe(false);
  });
});

describe('PolicyEngine 6 hard safety gates', () => {
  it('Gate 0: blocks all commands with DISCLAIMER_REQUIRED until disclaimer accepted', () => {
    const engine = new PolicyEngine();
    const res = engine.evaluate({
      settings: createDefaultSettings(),
      activeTaskId: 'task_1',
      commandTaskId: 'task_1',
      cmdId: 'cmd_1',
      action: 'snapshot',
      targetTabId: 10,
      targetUrl: 'https://www.douyin.com',
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set(),
      approvedCmdIds: new Set(),
    });
    expect(res.allowed).toBe(false);
    if (!res.allowed) expect(res.errorCode).toBe('DISCLAIMER_REQUIRED');
  });

  it('Gate 1: rejects unsolicited terminal commands without matching active extension taskId', () => {
    const engine = new PolicyEngine();
    const res = engine.evaluate({
      settings: makeAcceptedSettings(),
      activeTaskId: 'task_ext_1',
      commandTaskId: 'task_terminal_injected',
      cmdId: 'cmd_1',
      action: 'snapshot',
      targetTabId: 10,
      targetUrl: 'https://www.douyin.com',
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set(),
      approvedCmdIds: new Set(),
    });
    expect(res.allowed).toBe(false);
    if (!res.allowed) expect(res.errorCode).toBe('UNSOLICITED_TASK_REJECTED');
  });

  it('Gate 2: blocks blacklisted domain on navigate / open_tab', () => {
    const engine = new PolicyEngine();
    const res = engine.evaluate({
      settings: makeAcceptedSettings({ blacklistDomains: ['douyin.com'] }),
      activeTaskId: 'task_1',
      commandTaskId: 'task_1',
      cmdId: 'cmd_1',
      action: 'open_tab',
      params: { url: 'https://www.douyin.com' },
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set(),
      approvedCmdIds: new Set(),
    });
    expect(res.allowed).toBe(false);
    if (!res.allowed) expect(res.errorCode).toBe('DOMAIN_BLOCKED');
  });

  it('Gate 3: enforces Mode A tab isolation (rejects tabs outside allowedTabIds)', () => {
    const engine = new PolicyEngine();
    const res = engine.evaluate({
      settings: makeAcceptedSettings(),
      activeTaskId: 'task_1',
      commandTaskId: 'task_1',
      cmdId: 'cmd_1',
      action: 'click',
      targetTabId: 99,
      targetUrl: 'https://mail.company.com',
      allowedTabIds: new Set([10, 11]),
      agentCreatedTabIds: new Set([11]),
      approvedCmdIds: new Set(),
    });
    expect(res.allowed).toBe(false);
    if (!res.allowed) expect(res.errorCode).toBe('TAB_OUT_OF_SCOPE');
  });

  it('Gate 4: pauses on high-risk actions and passes once exact cmdId is approved', () => {
    const engine = new PolicyEngine();
    const base = {
      settings: makeAcceptedSettings(),
      activeTaskId: 'task_1',
      commandTaskId: 'task_1',
      cmdId: 'cmd_submit',
      action: 'click' as const,
      targetTabId: 10,
      targetUrl: 'https://company.feishu.cn/docs/1',
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set<number>(),
      elementHint: { tag: 'button', text: '确认发送', isSubmitButton: true },
    };

    const blocked = engine.evaluate({ ...base, approvedCmdIds: new Set() });
    expect(blocked.allowed).toBe(false);
    if (!blocked.allowed) {
      expect(blocked.errorCode).toBe('APPROVAL_REQUIRED');
      expect(blocked.requiresApproval).toBe(true);
    }

    const approved = engine.evaluate({ ...base, approvedCmdIds: new Set(['cmd_submit']) });
    expect(approved.allowed).toBe(true);
  });

  it('Gate 4: triggers approval on password typing and closing user pre-existing tabs', () => {
    const engine = new PolicyEngine();

    const pwd = engine.evaluate({
      settings: makeAcceptedSettings(),
      activeTaskId: 'task_1',
      commandTaskId: 'task_1',
      cmdId: 'cmd_pwd',
      action: 'type',
      targetTabId: 10,
      targetUrl: 'https://example.com/login',
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set(),
      approvedCmdIds: new Set(),
      elementHint: { tag: 'input', inputType: 'password' },
    });
    expect(pwd.allowed).toBe(false);
    if (!pwd.allowed) expect(pwd.errorCode).toBe('APPROVAL_REQUIRED');

    const closeUserTab = engine.evaluate({
      settings: makeAcceptedSettings(),
      activeTaskId: 'task_1',
      commandTaskId: 'task_1',
      cmdId: 'cmd_close',
      action: 'close_tab',
      targetTabId: 10,
      targetUrl: 'https://example.com',
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set(),
      approvedCmdIds: new Set(),
    });
    expect(closeUserTab.allowed).toBe(false);
    if (!closeUserTab.allowed) expect(closeUserTab.errorCode).toBe('APPROVAL_REQUIRED');
  });

  it('Gate 5: enforces burst rate limit to prevent loops and bot triggers', () => {
    const engine = new PolicyEngine();
    const t0 = 1_000_000;
    for (let i = 0; i < 8; i++) {
      const ok = engine.evaluate({
        settings: makeAcceptedSettings(),
        activeTaskId: 'task_burst',
        commandTaskId: 'task_burst',
        cmdId: `cmd_${i}`,
        action: 'scroll',
        targetTabId: 10,
        targetUrl: 'https://www.douyin.com',
        allowedTabIds: new Set([10]),
        agentCreatedTabIds: new Set(),
        approvedCmdIds: new Set(),
        nowMs: t0 + i * 50,
      });
      expect(ok.allowed).toBe(true);
    }

    const throttled = engine.evaluate({
      settings: makeAcceptedSettings(),
      activeTaskId: 'task_burst',
      commandTaskId: 'task_burst',
      cmdId: 'cmd_9',
      action: 'scroll',
      targetTabId: 10,
      targetUrl: 'https://www.douyin.com',
      allowedTabIds: new Set([10]),
      agentCreatedTabIds: new Set(),
      approvedCmdIds: new Set(),
      nowMs: t0 + 500,
    });
    expect(throttled.allowed).toBe(false);
    if (!throttled.allowed) expect(throttled.errorCode).toBe('RATE_LIMITED');
  });
});
