import type React from 'react';
import type { ManualEditGuardPrompt } from '../types';

export interface ManualEditGuardDialogProps {
  prompt: ManualEditGuardPrompt;
  onKeepManualEdits: () => void;
  onForceRollback: () => void;
}

export const ManualEditGuardDialog: React.FC<ManualEditGuardDialogProps> = ({
  prompt,
  onKeepManualEdits,
  onForceRollback,
}) => {
  return (
    <div className="vcu-card vcu-card--danger" data-testid="manual-edit-guard-dialog">
      <div className="vcu-card-title">
        <span>检测到手动修改，请确认回滚</span>
        <span className="vcu-badge vcu-badge--danger">POST_TASK_MANUAL_EDIT</span>
      </div>
      <div style={{ fontSize: 12 }}>
        {prompt.message}
        {prompt.detectedChangeSummary ? `（${prompt.detectedChangeSummary}）` : ''}
      </div>
      <div className="vcu-actions">
        <button
          type="button"
          className="vcu-btn"
          onClick={onKeepManualEdits}
          data-testid="manual-edit-keep-btn"
        >
          保留我的修改
        </button>
        <button
          type="button"
          className="vcu-btn vcu-btn--danger"
          onClick={onForceRollback}
          data-testid="manual-edit-force-rollback-btn"
        >
          连同手动修改一并回滚
        </button>
      </div>
    </div>
  );
};
