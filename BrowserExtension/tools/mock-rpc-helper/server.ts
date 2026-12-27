import { WebSocketServer, type WebSocket } from 'ws';
import {
  DEFAULT_WS_PORTS,
  createEnvelope,
  generateId,
  parseEnvelope,
  serializeEnvelope,
  type ActiveTaskSummary,
  type AnyWireEnvelope,
} from '../../src/shared/protocol/schema.ts';

const PORT = Number(process.env.MOCK_RPC_PORT ?? DEFAULT_WS_PORTS[0]);
const REQUIRE_PAIRING = process.env.MOCK_REQUIRE_PAIRING === '1';
const PAIR_CODE = '482913';

let activeTask: ActiveTaskSummary | null = null;
const pairedClients = new Set<string>();
const pendingApprovals = new Map<string, (decision: 'approve' | 'reject' | 'takeover') => void>();
const pendingTakeovers = new Map<string, () => void>();
const cancelledTasks = new Set<string>();

function send(ws: WebSocket, env: AnyWireEnvelope): void {
  if (ws.readyState === ws.OPEN) {
    ws.send(serializeEnvelope(env));
  }
}

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function runMockTask(
  ws: WebSocket,
  payload: Extract<AnyWireEnvelope, { type: 'task.start' }>['payload'],
): Promise<void> {
  const { taskId, sessionId, prompt, clientInstanceId, windowId, activeTabContext } = payload;

  if (activeTask && activeTask.taskId !== taskId) {
    send(
      ws,
      createEnvelope('task.event', {
        taskId,
        sessionId,
        kind: 'error',
        errorCode: 'TASK_BUSY',
        message: `窗口 #${activeTask.windowId} 正在执行任务：${activeTask.summary}`,
      }),
    );
    return;
  }

  activeTask = {
    taskId,
    clientInstanceId,
    browserType: 'chrome',
    windowId,
    summary: prompt.slice(0, 36),
  };

  const emitStep = (stepId: string, summary: string, status: 'running' | 'done' | 'waiting') => {
    send(ws, createEnvelope('task.event', { taskId, sessionId, kind: 'step_update', stepId, summary, status }));
  };

  try {
    emitStep('s1', `正在分析当前页面（${activeTabContext.title || activeTabContext.url}）…`, 'running');
    send(
      ws,
      createEnvelope('task.event', {
        taskId,
        sessionId,
        kind: 'mcp_call',
        toolName: 'browser.snapshot',
        toolArgs: { tabId: activeTabContext.tabId },
        status: 'done',
        durationMs: 110,
      }),
    );
    await wait(500);
    if (cancelledTasks.has(taskId)) return;
    emitStep('s1', `已读取当前页面结构（${activeTabContext.url}）`, 'done');

    // Scenario A: High-risk approval flow
    if (/发送|提交|周报|支付|下单|删除/.test(prompt)) {
      emitStep('s2', '已自动填写表单内容，下一步涉及对外提交，等待你确认', 'waiting');
      const requestId = generateId('req');
      const cmdId = generateId('cmd');
      send(
        ws,
        createEnvelope('approval.request', {
          requestId,
          taskId,
          cmdId,
          riskLevel: 'high',
          domain: new URL(activeTabContext.url || 'https://company.feishu.cn').hostname,
          actionSummary: '点击「确认发送」提交当前内容',
          ref: 42,
          impactNote: '此操作会产生不可静默撤回的外部提交或消息发送',
        }),
      );

      const decision = await new Promise<'approve' | 'reject' | 'takeover'>((resolve) => {
        pendingApprovals.set(requestId, resolve);
      });
      pendingApprovals.delete(requestId);
      if (cancelledTasks.has(taskId)) return;

      if (decision === 'reject') {
        send(
          ws,
          createEnvelope('task.event', {
            taskId,
            sessionId,
            kind: 'done',
            message: '已按你的要求跳过并取消该高风险提交动作。',
          }),
        );
        return;
      }
      if (decision === 'takeover') {
        send(
          ws,
          createEnvelope('task.event', {
            taskId,
            sessionId,
            kind: 'done',
            message: '已将页面交由你亲自操作。',
          }),
        );
        return;
      }
      emitStep('s2', '已获得你的单次授权并完成提交', 'done');
    } else if (/登录|验证|captcha/i.test(prompt)) {
      // Scenario B: Human takeover flow
      emitStep('s2', '检测到安全验证 / 登录弹窗，已自动暂停', 'waiting');
      send(
        ws,
        createEnvelope('takeover.request', {
          taskId,
          reason: '检测到页面弹出登录二维码 / 人机滑块验证，请先亲自完成验证',
          domain: new URL(activeTabContext.url || 'https://www.douyin.com').hostname,
        }),
      );
      await new Promise<void>((resolve) => pendingTakeovers.set(taskId, resolve));
      pendingTakeovers.delete(taskId);
      if (cancelledTasks.has(taskId)) return;
      emitStep('s2', '你已完成验证，继续执行剩余步骤', 'done');
    } else if (/崩溃|中断/.test(prompt)) {
      // Scenario C: Simulated service interruption
      send(
        ws,
        createEnvelope('task.event', {
          taskId,
          sessionId,
          kind: 'interrupted',
          recoverable: true,
          message: '本地服务刚才异常中断，请核对左侧页面当前状态后再决定是否继续。',
        }),
      );
      return;
    } else {
      // Scenario D: Douyin / MrBeast default demo
      emitStep('s2', '正在定位并筛选播放量最高的视频…', 'running');
      send(
        ws,
        createEnvelope('task.event', {
          taskId,
          sessionId,
          kind: 'mcp_call',
          toolName: 'browser.click',
          toolArgs: { ref: 24 },
          status: 'done',
          durationMs: 260,
        }),
      );
      await wait(600);
      if (cancelledTasks.has(taskId)) return;
      emitStep('s2', '已找到播放量最高的视频并开始播放', 'done');
    }

    send(
      ws,
      createEnvelope('task.event', {
        taskId,
        sessionId,
        kind: 'done',
        message: '任务已完成！你可以继续用语音追问下一步操作。',
      }),
    );
  } finally {
    if (activeTask?.taskId === taskId) {
      activeTask = null;
    }
    cancelledTasks.delete(taskId);
  }
}

const wss = new WebSocketServer({ host: '127.0.0.1', port: PORT, path: '/ws' });
console.log(`[mock-rpc-helper] listening on ws://127.0.0.1:${PORT}/ws (pairing=${REQUIRE_PAIRING})`);

wss.on('connection', (ws) => {
  ws.on('message', (data) => {
    let env: AnyWireEnvelope;
    try {
      env = parseEnvelope(data.toString('utf8'));
    } catch (err) {
      console.error('[mock-rpc-helper] invalid message:', err);
      return;
    }

    switch (env.type) {
      case 'hello': {
        const cid = env.payload.clientInstanceId;
        if (REQUIRE_PAIRING && !pairedClients.has(cid) && env.payload.pairToken !== 'mock_pair_ok') {
          send(
            ws,
            createEnvelope('pair.challenge', {
              code: PAIR_CODE,
              helperFingerprint: 'mock_helper_fp_v1',
            }),
          );
          return;
        }
        send(
          ws,
          createEnvelope('hello.ack', {
            helperVersion: '0.1.0-mock',
            protocolVersion: '1.0',
            availableAgents: [
              { id: 'claude-code', label: 'Claude Code', ready: true },
              { id: 'codex', label: 'Codex', ready: true },
            ],
            voiceAvailable: true,
            activeTask,
            pairToken: 'mock_pair_ok',
          }),
        );
        break;
      }
      case 'pair.confirm': {
        if (env.payload.accepted && env.payload.code === PAIR_CODE) {
          pairedClients.add(env.payload.clientInstanceId);
          send(
            ws,
            createEnvelope('hello.ack', {
              helperVersion: '0.1.0-mock',
              protocolVersion: '1.0',
              availableAgents: [
                { id: 'claude-code', label: 'Claude Code', ready: true },
                { id: 'codex', label: 'Codex', ready: true },
              ],
              voiceAvailable: true,
              activeTask,
              pairToken: 'mock_pair_ok',
            }),
          );
        }
        break;
      }
      case 'ping': {
        send(ws, createEnvelope('pong', { serverTime: Date.now() }));
        break;
      }
      case 'task.start': {
        void runMockTask(ws, env.payload);
        break;
      }
      case 'task.cancel': {
        cancelledTasks.add(env.payload.taskId);
        if (activeTask?.taskId === env.payload.taskId) {
          activeTask = null;
        }
        send(
          ws,
          createEnvelope('task.event', {
            taskId: env.payload.taskId,
            kind: 'cancelled',
            message: '已立即停止当前任务。',
          }),
        );
        break;
      }
      case 'approval.respond': {
        pendingApprovals.get(env.payload.requestId)?.(env.payload.decision);
        break;
      }
      case 'takeover.resume': {
        pendingTakeovers.get(env.payload.taskId)?.();
        break;
      }
      case 'voice.start': {
        const winId = env.payload.windowId;
        setTimeout(() => {
          send(
            ws,
            createEnvelope('voice.transcript', {
              windowId: winId,
              kind: 'partial',
              text: '帮我打开抖音，找到 MrBeast 的视频…',
              audioLevel: 0.72,
            }),
          );
        }, 350);
        setTimeout(() => {
          send(
            ws,
            createEnvelope('voice.transcript', {
              windowId: winId,
              kind: 'final',
              text: '帮我打开抖音，找到 MrBeast 的视频，找到播放量最火的一个视频看一下',
            }),
          );
        }, 1200);
        break;
      }
      case 'voice.stop': {
        break;
      }
      default:
        break;
    }
  });
});
