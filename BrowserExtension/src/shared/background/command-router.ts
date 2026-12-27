import {
  MAX_MESSAGE_BYTES,
  generateId,
  type ErrorCode,
  type MessagePayloads,
} from '../protocol/schema';
import { PolicyEngine, type ElementRiskHint } from '../policy/policy-engine';
import type { SessionStore } from './session-store';

export interface TabMeta {
  tabId: number;
  windowId: number;
  url?: string;
  title?: string;
}

export interface ContentExecResult {
  ok: boolean;
  payload?: Record<string, unknown>;
  errorCode?: ErrorCode;
  errorMessage?: string;
  captchaDetected?: { reason: string; domain?: string };
}

export interface TabExecutionAdapter {
  getTab(tabId: number): Promise<TabMeta | null>;
  getActiveTab(windowId?: number): Promise<TabMeta | null>;
  openTab(url: string, windowId?: number): Promise<TabMeta>;
  switchTab(tabId: number): Promise<void>;
  closeTab(tabId: number): Promise<void>;
  navigateTab(tabId: number, url: string): Promise<void>;
  goBack(tabId: number): Promise<void>;
  captureVisibleTab(windowId: number): Promise<string>;
  inspectElementRef(tabId: number, ref: number): Promise<ElementRiskHint | undefined>;
  executeInTab(
    tabId: number,
    action: MessagePayloads['command.exec']['action'],
    params: Record<string, unknown>,
  ): Promise<ContentExecResult>;
}

interface PendingApprovalResolver {
  cmdId: string;
  taskId: string;
  resolve: (decision: 'approve' | 'reject' | 'takeover' | 'stopped') => void;
}

function failResult(
  cmdId: string,
  taskId: string,
  code: ErrorCode,
  message: string,
): MessagePayloads['command.result'] {
  return {
    cmdId,
    taskId,
    ok: false,
    error: { code, message },
  };
}

export class CommandRouter {
  private readonly policy: PolicyEngine;
  private readonly store: SessionStore;
  private readonly adapter: TabExecutionAdapter;
  private readonly pendingApprovals = new Map<string, PendingApprovalResolver>();

  constructor(policy: PolicyEngine, store: SessionStore, adapter: TabExecutionAdapter) {
    this.policy = policy;
    this.store = store;
    this.adapter = adapter;
  }

  resolveApproval(requestId: string, decision: 'approve' | 'reject' | 'takeover'): boolean {
    const entry = this.pendingApprovals.get(requestId);
    if (!entry) return false;
    this.pendingApprovals.delete(requestId);
    this.store.setPendingApproval(null);
    entry.resolve(decision);
    return true;
  }

  abortTaskApprovals(taskId: string): void {
    for (const [reqId, entry] of this.pendingApprovals.entries()) {
      if (entry.taskId === taskId) {
        this.pendingApprovals.delete(reqId);
        entry.resolve('stopped');
      }
    }
    this.policy.resetTask(taskId);
  }

  async handleCommand(
    cmd: MessagePayloads['command.exec'],
  ): Promise<MessagePayloads['command.result']> {
    const snap = this.store.getSnapshot();
    const activeTaskId = this.store.getActiveTaskId();

    let resolvedTabId = cmd.tabId;
    let tabMeta: TabMeta | null = null;

    if (cmd.action !== 'open_tab') {
      if (resolvedTabId !== undefined) {
        tabMeta = await this.adapter.getTab(resolvedTabId);
      } else if (snap.task) {
        tabMeta = await this.adapter.getActiveTab(snap.task.windowId);
        resolvedTabId = tabMeta?.tabId;
      }
    }

    let elementHint: ElementRiskHint | undefined;
    if (
      resolvedTabId !== undefined &&
      typeof cmd.params.ref === 'number' &&
      (cmd.action === 'click' || cmd.action === 'type' || cmd.action === 'press_key')
    ) {
      try {
        elementHint = await this.adapter.inspectElementRef(resolvedTabId, cmd.params.ref);
      } catch {
        // Let content script return STALE_REF if ref expired
      }
    }

    const decision = this.policy.evaluate({
      settings: snap.settings,
      activeTaskId,
      commandTaskId: cmd.taskId,
      cmdId: cmd.cmdId,
      action: cmd.action,
      targetTabId: resolvedTabId,
      targetUrl: tabMeta?.url,
      allowedTabIds: this.store.getAllowedTabIds(),
      agentCreatedTabIds: this.store.getAgentCreatedTabIds(),
      approvedCmdIds: this.store.getApprovedCmdIds(),
      elementHint,
      params: cmd.params,
    });

    if (!decision.allowed) {
      if (decision.requiresApproval) {
        const requestId = generateId('apr');
        const approvalCard: MessagePayloads['approval.request'] = {
          requestId,
          taskId: cmd.taskId,
          cmdId: cmd.cmdId,
          riskLevel: 'high',
          domain: decision.domain ?? '当前网站',
          actionSummary: decision.reason,
          ref: typeof cmd.params.ref === 'number' ? cmd.params.ref : undefined,
          impactNote: decision.impactNote ?? '该操作可能产生不可撤回的外部提交或变更',
        };
        this.store.setPendingApproval(approvalCard);

        const userChoice = await new Promise<'approve' | 'reject' | 'takeover' | 'stopped'>(
          (resolve) => {
            this.pendingApprovals.set(requestId, {
              cmdId: cmd.cmdId,
              taskId: cmd.taskId,
              resolve,
            });
          },
        );

        if (userChoice === 'stopped') {
          return failResult(cmd.cmdId, cmd.taskId, 'STOPPED', '用户已停止当前任务。');
        }
        if (userChoice === 'reject') {
          return failResult(
            cmd.cmdId,
            cmd.taskId,
            'APPROVAL_REQUIRED',
            '用户拒绝了该高风险操作，请跳过或询问下一步。',
          );
        }
        if (userChoice === 'takeover') {
          this.store.setPendingTakeover({
            taskId: cmd.taskId,
            reason: `你选择了亲自接管：${decision.reason}`,
            domain: decision.domain,
          });
          return failResult(
            cmd.cmdId,
            cmd.taskId,
            'TAKEOVER_REQUIRED',
            '用户已接管当前页面，请等待用户完成并点击继续。',
          );
        }

        this.store.approveCommand(cmd.cmdId);
        return this.handleCommand(cmd);
      }

      return failResult(cmd.cmdId, cmd.taskId, decision.errorCode, decision.reason);
    }

    if (this.store.getActiveTaskId() !== cmd.taskId) {
      return failResult(cmd.cmdId, cmd.taskId, 'STOPPED', '任务已停止。');
    }

    try {
      return await this.executeApproved(cmd, resolvedTabId, tabMeta);
    } catch (err) {
      return failResult(
        cmd.cmdId,
        cmd.taskId,
        'EXECUTION_ERROR',
        err instanceof Error ? err.message : String(err),
      );
    }
  }

  private async executeApproved(
    cmd: MessagePayloads['command.exec'],
    tabId: number | undefined,
    tabMeta: TabMeta | null,
  ): Promise<MessagePayloads['command.result']> {
    const snap = this.store.getSnapshot();

    switch (cmd.action) {
      case 'open_tab': {
        const url = String(cmd.params.url ?? '');
        const created = await this.adapter.openTab(url, snap.task?.windowId);
        this.store.addAgentTab(created.tabId);
        return {
          cmdId: cmd.cmdId,
          taskId: cmd.taskId,
          ok: true,
          payload: { tabId: created.tabId, url: created.url ?? url, title: created.title ?? '' },
        };
      }
      case 'switch_tab': {
        await this.adapter.switchTab(tabId!);
        return { cmdId: cmd.cmdId, taskId: cmd.taskId, ok: true, payload: { tabId } };
      }
      case 'close_tab': {
        await this.adapter.closeTab(tabId!);
        this.store.removeTab(tabId!);
        return { cmdId: cmd.cmdId, taskId: cmd.taskId, ok: true, payload: { closedTabId: tabId } };
      }
      case 'navigate': {
        const url = String(cmd.params.url ?? '');
        await this.adapter.navigateTab(tabId!, url);
        return { cmdId: cmd.cmdId, taskId: cmd.taskId, ok: true, payload: { tabId, url } };
      }
      case 'go_back': {
        await this.adapter.goBack(tabId!);
        return { cmdId: cmd.cmdId, taskId: cmd.taskId, ok: true, payload: { tabId } };
      }
      case 'screenshot': {
        const winId = tabMeta?.windowId ?? snap.task?.windowId ?? 0;
        const dataUrl = await this.adapter.captureVisibleTab(winId);
        const bytes = new TextEncoder().encode(dataUrl).byteLength;
        if (bytes > MAX_MESSAGE_BYTES - 16 * 1024) {
          return failResult(
            cmd.cmdId,
            cmd.taskId,
            'PAYLOAD_TOO_LARGE',
            '截图体积超过单帧 800 KB 限制，请改用 snapshot 或降低缩放后重试。',
          );
        }
        return {
          cmdId: cmd.cmdId,
          taskId: cmd.taskId,
          ok: true,
          payload: { dataUrl, bytes },
        };
      }
      default: {
        const res = await this.adapter.executeInTab(tabId!, cmd.action, cmd.params);
        if (res.captchaDetected) {
          this.store.setPendingTakeover({
            taskId: cmd.taskId,
            reason: res.captchaDetected.reason,
            domain: res.captchaDetected.domain,
          });
          return failResult(
            cmd.cmdId,
            cmd.taskId,
            'TAKEOVER_REQUIRED',
            res.captchaDetected.reason,
          );
        }
        if (!res.ok) {
          return failResult(
            cmd.cmdId,
            cmd.taskId,
            res.errorCode ?? 'EXECUTION_ERROR',
            res.errorMessage ?? '页面动作执行失败',
          );
        }
        return {
          cmdId: cmd.cmdId,
          taskId: cmd.taskId,
          ok: true,
          payload: res.payload,
        };
      }
    }
  }
}
