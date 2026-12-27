import type {
  ActiveTargetContext,
  ControlPanelBridge,
  ControlPanelSnapshot,
  ControlTaskState,
  TaskPhase,
} from '@voiceinput/voice-control-ui';
import type { ActiveTaskState, PanelStateSnapshot } from '../background/session-store';
import type { PanelClientBridge } from './bridge';

const TASK_PHASES: Record<ActiveTaskState['phase'], TaskPhase> = {
  idle: 'idle',
  listening: 'listening',
  running: 'running',
  waiting_approval: 'waiting_approval',
  waiting_takeover: 'waiting_takeover',
  interrupted: 'interrupted',
  done: 'completed',
  stopped: 'stopped',
  error: 'failed',
};

function toControlTask(task: ActiveTaskState): ControlTaskState {
  const approval = task.pendingApproval;
  return {
    taskId: task.taskId,
    appId: 'browser',
    phase: TASK_PHASES[task.phase],
    statusText: task.message ?? '',
    undoTier: 'tier3_manual_only',
    canRollback: false,
    steps: task.steps.map((step) => ({
      id: step.stepId,
      title: step.summary,
      status: step.status === 'waiting' ? 'warning' : step.status,
      timestamp: step.updatedAt,
    })),
    pendingApproval: approval
      ? {
          approvalId: approval.requestId,
          title: approval.domain,
          summary: approval.actionSummary,
          riskTier: 'L2_CONFIRM',
          details: approval.impactNote ? [approval.impactNote] : undefined,
        }
      : undefined,
  };
}

export function toControlSnapshot(snapshot: PanelStateSnapshot): ControlPanelSnapshot {
  const browserTarget: ActiveTargetContext = {
    appId: 'browser',
    displayName: '浏览器',
    undoTier: 'tier3_manual_only',
    connected: snapshot.connection.state === 'connected',
  };

  const transport = snapshot.connection.state;
  return {
    connectionState:
      transport === 'connecting' || transport === 'reconnecting'
        ? 'connecting'
        : transport === 'connected'
          ? 'connected'
          : 'disconnected',
    availableTargets: [browserTarget],
    activeTarget: browserTarget,
    availableAgents: snapshot.availableAgents.map((agent) => ({
      id: agent.id,
      label: agent.label,
      available: agent.ready,
    })),
    selectedAgentId: snapshot.settings.preferredAgentId,
    voiceRecording: snapshot.voice.active,
    voiceTranscript: (snapshot.voice.partialText || snapshot.voice.finalText) ?? undefined,
    task: snapshot.task ? toControlTask(snapshot.task) : null,
  };
}

export function adaptBrowserBridgeToControlPanel(
  bridge: PanelClientBridge,
  getWindowId?: () => number,
): ControlPanelBridge {
  return {
    async getSnapshot() {
      return toControlSnapshot(await bridge.getSnapshot());
    },
    subscribe(listener) {
      return bridge.subscribe((next) => listener(toControlSnapshot(next)));
    },
    async selectTarget() {
      // Browser extension host is always bound to the active browser window.
    },
    async selectAgent(agentId) {
      await bridge.updateSettings({ preferredAgentId: agentId });
    },
    async startTask(input) {
      const windowId = getWindowId?.() ?? (await bridge.getCurrentTab())?.windowId ?? 0;
      const agentId = input.agentId ?? (await bridge.getSnapshot()).settings.preferredAgentId;
      return bridge.startTask({
        prompt: input.prompt,
        agentId,
        windowId,
      });
    },
    stopTask: () => bridge.cancelTask(),
    async rollbackTask() {
      return {
        ok: false,
        code: 'MANUAL_UNDO_ONLY',
        message: '浏览器操作请使用页面内撤销或返回上一页。',
      };
    },
    decideApproval: (approvalId, decision) =>
      bridge.respondApproval(approvalId, decision === 'allow' ? 'approve' : 'reject'),
    async decideCheckpointFallback() {
      // Browser extension operates in manual undo mode.
    },
    async toggleVoiceInput() {
      const snapshot = await bridge.getSnapshot();
      const windowId = getWindowId?.() ?? (await bridge.getCurrentTab())?.windowId ?? 0;
      if (snapshot.voice.active) {
        await bridge.stopVoice(windowId);
      } else {
        await bridge.startVoice(windowId);
      }
    },
  };
}
