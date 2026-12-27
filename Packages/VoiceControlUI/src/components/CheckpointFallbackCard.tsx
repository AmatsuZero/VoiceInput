import type React from 'react';
import type { CheckpointFallbackPrompt } from '../types';

export interface CheckpointFallbackCardProps {
  prompt: CheckpointFallbackPrompt;
  onCancel: () => void;
  onContinueWithoutRollback: () => void;
}

export const CheckpointFallbackCard: React.FC<CheckpointFallbackCardProps> = ({
  prompt,
  onCancel,
  onContinueWithoutRollback,
}) => {
  return (
    <div className="vcu-card vcu-card--warn" data-testid="checkpoint-fallback-card">
      <div className="vcu-card-title">
        <span>无法创建安全回滚快照</span>
        <span className="vcu-badge vcu-badge--warn">{prompt.reasonCode}</span>
      </div>
      <div style={{ fontSize: 12 }}>{prompt.message}</div>
      <div className="vcu-actions">
        <button
          type="button"
          className="vcu-btn"
          onClick={onCancel}
          data-testid="checkpoint-cancel-btn"
        >
          取消任务
        </button>
        <button
          type="button"
          className="vcu-btn vcu-btn--primary"
          onClick={onContinueWithoutRollback}
          data-testid="checkpoint-continue-manual-btn"
        >
          无一键撤销继续（降级为手动 ⌘Z）
        </button>
      </div>
    </div>
  );
};
