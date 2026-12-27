export type UndoTier = 'tier1_native' | 'tier2_checkpoint' | 'tier3_manual_only';

export type TaskPhase =
  | 'idle'
  | 'listening'
  | 'running'
  | 'waiting_approval'
  | 'waiting_takeover'
  | 'waiting_checkpoint_decision'
  | 'stopping_host_op'
  | 'interrupted'
  | 'completed'
  | 'rolled_back'
  | 'stopped'
  | 'failed';

export interface ActiveTargetContext {
  appId: string;
  displayName: string;
  icon?: string;
  documentName?: string;
  selectionSummary?: string;
  undoTier: UndoTier;
  connected: boolean;
}

export interface PreviewFrame {
  beforeDataUrl?: string;
  afterDataUrl?: string;
  afterRollbackDataUrl?: string;
  beforeSummary?: string;
  afterSummary?: string;
  capturedAt?: number;
}

export interface ControlStepItem {
  id: string;
  title: string;
  detail?: string;
  status: 'running' | 'done' | 'warning' | 'error';
  timestamp: number;
}

export interface PendingApprovalCard {
  approvalId: string;
  title: string;
  summary: string;
  riskTier: 'L2_CONFIRM' | 'L3_BLOCK';
  details?: string[];
}

export interface CheckpointFallbackPrompt {
  taskId: string;
  reasonCode: 'CHECKPOINT_FAILED' | 'CHECKPOINT_TOO_LARGE' | 'UNSAVED_DOCUMENT';
  message: string;
}

export interface ManualEditGuardPrompt {
  taskId: string;
  checkpointId: string;
  message: string;
  detectedChangeSummary?: string;
}

export interface ControlTaskState {
  taskId: string;
  appId: string;
  phase: TaskPhase;
  statusText: string;
  undoTier: UndoTier;
  canRollback: boolean;
  checkpointId?: string;
  steps: ControlStepItem[];
  preview?: PreviewFrame;
  pendingApproval?: PendingApprovalCard;
  checkpointFallback?: CheckpointFallbackPrompt;
  manualEditGuard?: ManualEditGuardPrompt;
  errorMessage?: string;
}

export interface ControlPanelSnapshot {
  connectionState: 'connected' | 'connecting' | 'disconnected';
  availableTargets: ActiveTargetContext[];
  activeTarget: ActiveTargetContext | null;
  availableAgents: Array<{ id: string; label: string; available: boolean }>;
  selectedAgentId: string;
  voiceRecording: boolean;
  voiceTranscript?: string;
  task: ControlTaskState | null;
}

export interface ControlPanelBridge {
  getSnapshot(): Promise<ControlPanelSnapshot>;
  subscribe(listener: (snapshot: ControlPanelSnapshot) => void): () => void;
  selectTarget(appId: string): Promise<void>;
  selectAgent(agentId: string): Promise<void>;
  startTask(input: { appId: string; prompt: string; agentId?: string }): Promise<{
    ok: boolean;
    message?: string;
  }>;
  stopTask(taskId: string): Promise<void>;
  rollbackTask(
    taskId: string,
    options?: { force?: boolean },
  ): Promise<{
    ok: boolean;
    code?: string;
    message?: string;
  }>;
  decideApproval(approvalId: string, decision: 'allow' | 'deny'): Promise<void>;
  decideCheckpointFallback(
    taskId: string,
    decision: 'continue_manual_undo' | 'cancel',
  ): Promise<void>;
  toggleVoiceInput(): Promise<void>;
  setInputFocus?(focused: boolean): void;
  setDisplayMode?(mode: 'compact' | 'drawer'): void;
}
