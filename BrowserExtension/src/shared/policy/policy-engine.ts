import riskRules from './risk-rules.json';
import type { ExtensionSettings } from './settings-store';
import type { AtomicActionName, ErrorCode } from '../protocol/schema';

export interface ElementRiskHint {
  tag?: string;
  role?: string;
  text?: string;
  ariaLabel?: string;
  inputType?: string;
  name?: string;
  isSubmitButton?: boolean;
}

export interface PolicyEvaluationInput {
  settings: ExtensionSettings;
  activeTaskId: string | null;
  commandTaskId: string;
  cmdId: string;
  action: AtomicActionName;
  targetTabId?: number;
  targetUrl?: string;
  allowedTabIds: ReadonlySet<number>;
  agentCreatedTabIds: ReadonlySet<number>;
  approvedCmdIds: ReadonlySet<string>;
  elementHint?: ElementRiskHint;
  params?: Record<string, unknown>;
  nowMs?: number;
}

export type PolicyDecision =
  | { allowed: true }
  | {
      allowed: false;
      errorCode: ErrorCode;
      reason: string;
      requiresApproval?: boolean;
      impactNote?: string;
      domain?: string;
    };

export function extractHostname(url: string | undefined): { scheme: string; hostname: string } | null {
  if (!url) return null;
  try {
    const parsed = new URL(url);
    return {
      scheme: parsed.protocol.toLowerCase(),
      hostname: parsed.hostname.toLowerCase(),
    };
  } catch {
    return null;
  }
}

export function domainMatchesRule(hostname: string, rule: string): boolean {
  const cleanHost = hostname.toLowerCase().replace(/^\.+|\.+$/g, '');
  const cleanRule = rule.toLowerCase().replace(/^\*\./, '').replace(/^\.+|\.+$/g, '');
  if (!cleanHost || !cleanRule) return false;
  return cleanHost === cleanRule || cleanHost.endsWith(`.${cleanRule}`);
}

export function checkDomainAccess(
  url: string | undefined,
  settings: Pick<ExtensionSettings, 'accessControlMode' | 'blacklistDomains' | 'whitelistDomains'>,
): { allowed: true; hostname: string } | { allowed: false; reason: string; hostname?: string } {
  const info = extractHostname(url);
  if (!info) {
    return { allowed: false, reason: '无效或不可访问的页面地址' };
  }
  if (riskRules.blockedSchemes.includes(info.scheme)) {
    return {
      allowed: false,
      hostname: info.hostname,
      reason: `浏览器受保护页面（${info.scheme}）不支持自动化操作`,
    };
  }
  if (info.scheme !== 'http:' && info.scheme !== 'https:') {
    return {
      allowed: false,
      hostname: info.hostname,
      reason: `不支持对 ${info.scheme} 协议页面执行自动化操作`,
    };
  }

  if (settings.accessControlMode === 'whitelist') {
    const matched = settings.whitelistDomains.some((rule) => domainMatchesRule(info.hostname, rule));
    if (!matched) {
      return {
        allowed: false,
        hostname: info.hostname,
        reason: `当前处于「仅允许白名单站点」模式，${info.hostname} 未在允许列表中`,
      };
    }
    return { allowed: true, hostname: info.hostname };
  }

  const blocked = settings.blacklistDomains.some((rule) => domainMatchesRule(info.hostname, rule));
  if (blocked) {
    return {
      allowed: false,
      hostname: info.hostname,
      reason: `${info.hostname} 已被加入禁止自动化黑名单`,
    };
  }
  return { allowed: true, hostname: info.hostname };
}

export function classifyHighRiskAction(input: {
  action: AtomicActionName;
  url?: string;
  elementHint?: ElementRiskHint;
  params?: Record<string, unknown>;
  targetTabId?: number;
  agentCreatedTabIds: ReadonlySet<number>;
}): { highRisk: boolean; reason?: string; impactNote?: string } {
  const { action, url, elementHint, params, targetTabId, agentCreatedTabIds } = input;

  // Read-only / passive observation actions never require high-risk approval
  if (
    action === 'snapshot' ||
    action === 'screenshot' ||
    action === 'scroll' ||
    action === 'hover' ||
    action === 'wait_for' ||
    action === 'extract_text' ||
    action === 'switch_tab' ||
    action === 'go_back'
  ) {
    return { highRisk: false };
  }

  // Closing a user's own pre-existing tab requires approval
  if (action === 'close_tab' && targetTabId !== undefined && !agentCreatedTabIds.has(targetTabId)) {
    return {
      highRisk: true,
      reason: '准备关闭你原有打开的标签页',
      impactNote: '关闭非 Agent 新建的标签页可能导致未保存的页面内容丢失',
    };
  }

  // Navigating directly to checkout/payment/delete endpoints requires approval
  if (action === 'navigate' || action === 'open_tab') {
    const destUrl = typeof params?.url === 'string' ? params.url : url;
    if (destUrl) {
      const lower = destUrl.toLowerCase();
      const matchedPath = riskRules.highRiskUrlPatterns.find((p) => lower.includes(p));
      if (matchedPath) {
        return {
          highRisk: true,
          reason: `准备访问敏感路径（${matchedPath}）`,
          impactNote: '该页面可能涉及支付结算、资金转账或账号注销',
        };
      }
    }
    return { highRisk: false };
  }

  // Typing into password or payment/OTP inputs requires approval
  if (action === 'type') {
    const inputType = elementHint?.inputType?.toLowerCase() ?? '';
    const fieldLabel = `${elementHint?.ariaLabel ?? ''} ${elementHint?.name ?? ''} ${elementHint?.text ?? ''}`.toLowerCase();
    if (riskRules.sensitiveInputTypes.includes(inputType)) {
      return {
        highRisk: true,
        reason: '准备向密码输入框填写内容',
        impactNote: '涉及密码或敏感凭据输入，建议确认或由你亲自接管输入',
      };
    }
    const matchedSens = riskRules.sensitiveInputKeywords.find((kw) => fieldLabel.includes(kw.toLowerCase()));
    if (matchedSens) {
      return {
        highRisk: true,
        reason: `准备向敏感字段（${matchedSens}）填写内容`,
        impactNote: '该字段可能涉及验证码、密码或银行卡信息',
      };
    }
    return { highRisk: false };
  }

  // Pressing Enter on a submit/sensitive form or clicking submit/send/pay/delete buttons
  if (action === 'click' || action === 'press_key') {
    const combinedText = `${elementHint?.text ?? ''} ${elementHint?.ariaLabel ?? ''} ${elementHint?.name ?? ''}`
      .trim()
      .toLowerCase();

    if (elementHint?.isSubmitButton) {
      return {
        highRisk: true,
        reason: `准备提交表单（${elementHint.text || elementHint.ariaLabel || '提交按钮'}）`,
        impactNote: '提交表单可能会向外部网站写入数据或触发不可撤回操作',
      };
    }

    const matchedKeyword = riskRules.highRiskTextKeywords.find((kw) =>
      combinedText.includes(kw.toLowerCase()),
    );
    if (matchedKeyword) {
      return {
        highRisk: true,
        reason: `准备执行高风险操作（命中关键词「${matchedKeyword}」）`,
        impactNote: '此操作可能触发消息发送、内容发布、订单支付或数据删除',
      };
    }
  }

  return { highRisk: false };
}

export class PolicyEngine {
  private readonly taskTotalCounts = new Map<string, number>();
  private readonly taskTimestamps = new Map<string, number[]>();

  resetTask(taskId: string): void {
    this.taskTotalCounts.delete(taskId);
    this.taskTimestamps.delete(taskId);
  }

  evaluate(input: PolicyEvaluationInput): PolicyDecision {
    const now = input.nowMs ?? Date.now();

    // Gate 0: First-run risk disclaimer must be accepted
    if (input.settings.disclaimerAcceptedVersion !== riskRules.currentDisclaimerVersion) {
      return {
        allowed: false,
        errorCode: 'DISCLAIMER_REQUIRED',
        reason: '请先阅读并同意自动化风险提示与免责声明后再启用浏览器操作。',
      };
    }

    // Gate 1: Every command must bind to an active extension-initiated taskId
    if (!input.activeTaskId || input.commandTaskId !== input.activeTaskId) {
      return {
        allowed: false,
        errorCode: 'UNSOLICITED_TASK_REJECTED',
        reason: 'v1 仅接受由插件面板主动发起的任务指令，已拒绝未绑定活动 taskId 的命令。',
      };
    }

    // Gate 2: Site access control (blacklist default or strict whitelist + privileged schemes)
    const effectiveUrl =
      (input.action === 'open_tab' || input.action === 'navigate') &&
      typeof input.params?.url === 'string'
        ? input.params.url
        : input.targetUrl;

    if (effectiveUrl) {
      const domainResult = checkDomainAccess(effectiveUrl, input.settings);
      if (!domainResult.allowed) {
        return {
          allowed: false,
          errorCode: 'DOMAIN_BLOCKED',
          reason: domainResult.reason,
          domain: domainResult.hostname,
        };
      }
    } else if (input.action === 'open_tab' || input.action === 'navigate') {
      return {
        allowed: false,
        errorCode: 'DOMAIN_BLOCKED',
        reason: '缺少合法的 http/https 目标网址',
      };
    }

    // Gate 3: Tab scope isolation (Mode A: active tab + agent-created tabs only)
    if (input.action !== 'open_tab') {
      if (input.targetTabId === undefined || !input.allowedTabIds.has(input.targetTabId)) {
        return {
          allowed: false,
          errorCode: 'TAB_OUT_OF_SCOPE',
          reason: '目标标签页不在本次任务的授权范围内（仅允许当前标签页及本任务新建标签页）。',
        };
      }
    }

    // Gate 4: High-risk action explicit confirmation gate
    if (!input.approvedCmdIds.has(input.cmdId)) {
      const risk = classifyHighRiskAction({
        action: input.action,
        url: effectiveUrl,
        elementHint: input.elementHint,
        params: input.params,
        targetTabId: input.targetTabId,
        agentCreatedTabIds: input.agentCreatedTabIds,
      });
      if (risk.highRisk) {
        const hostInfo = extractHostname(effectiveUrl);
        return {
          allowed: false,
          errorCode: 'APPROVAL_REQUIRED',
          requiresApproval: true,
          reason: risk.reason ?? '高风险操作需要你亲自确认',
          impactNote: risk.impactNote,
          domain: hostInfo?.hostname,
        };
      }
    }

    // Gate 5: Rate limit / anti-loop guard
    const total = this.taskTotalCounts.get(input.commandTaskId) ?? 0;
    if (total >= riskRules.rateLimit.maxActionsPerTask) {
      return {
        allowed: false,
        errorCode: 'RATE_LIMITED',
        reason: `单次任务已达最大操作步数上限（${riskRules.rateLimit.maxActionsPerTask} 步），已自动中止以防死循环或风控。`,
      };
    }

    const windowStart = now - riskRules.rateLimit.windowMs;
    const recent = (this.taskTimestamps.get(input.commandTaskId) ?? []).filter((t) => t > windowStart);
    if (recent.length >= riskRules.rateLimit.maxActionsPerWindow) {
      return {
        allowed: false,
        errorCode: 'RATE_LIMITED',
        reason: '短时间内连续操作过于频繁，已触发频率保护以降低站点风控风险。',
      };
    }

    recent.push(now);
    this.taskTimestamps.set(input.commandTaskId, recent);
    this.taskTotalCounts.set(input.commandTaskId, total + 1);

    return { allowed: true };
  }
}
