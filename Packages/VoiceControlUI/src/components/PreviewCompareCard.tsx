import type React from 'react';
import { useState } from 'react';
import type { PreviewFrame, UndoTier } from '../types';

export interface PreviewCompareCardProps {
  preview?: PreviewFrame;
  undoTier: UndoTier;
  canRollback: boolean;
  isBusy?: boolean;
  isRolledBack?: boolean;
  onRollback?: () => void;
}

type PreviewViewMode = 'after' | 'before' | 'rolled_back';

export const PreviewCompareCard: React.FC<PreviewCompareCardProps> = ({
  preview,
  undoTier,
  canRollback,
  isBusy = false,
  isRolledBack = false,
  onRollback,
}) => {
  const [viewMode, setViewMode] = useState<PreviewViewMode>(
    isRolledBack && preview?.afterRollbackDataUrl ? 'rolled_back' : 'after',
  );
  const [holdingBefore, setHoldingBefore] = useState(false);

  const effectiveMode: PreviewViewMode = holdingBefore ? 'before' : viewMode;

  const activeImage =
    effectiveMode === 'before'
      ? preview?.beforeDataUrl
      : effectiveMode === 'rolled_back'
        ? (preview?.afterRollbackDataUrl ?? preview?.beforeDataUrl)
        : (preview?.afterDataUrl ?? preview?.beforeDataUrl);

  const activeSummary = effectiveMode === 'before' ? preview?.beforeSummary : preview?.afterSummary;

  const tierLabel =
    undoTier === 'tier1_native'
      ? '原生一键撤销'
      : undoTier === 'tier2_checkpoint'
        ? '安全快照一键回滚'
        : '手动撤销模式 · 请按 ⌘Z';

  return (
    <div className="vcu-card" data-testid="preview-compare-card">
      <div className="vcu-card-title">
        <span>效果预览与撤销</span>
        <span
          className={`vcu-badge ${
            undoTier === 'tier3_manual_only' ? 'vcu-badge--warn' : 'vcu-badge--ok'
          }`}
          data-testid="undo-tier-badge"
        >
          {tierLabel}
        </span>
      </div>

      {(preview?.beforeDataUrl || preview?.afterDataUrl || preview?.afterRollbackDataUrl) && (
        <div className="vcu-tabs" role="tablist" aria-label="预览模式切换">
          {preview.afterDataUrl && (
            <button
              type="button"
              className={`vcu-tab ${effectiveMode === 'after' ? 'vcu-tab--active' : ''}`}
              onClick={() => setViewMode('after')}
            >
              修改后
            </button>
          )}
          {preview.beforeDataUrl && (
            <button
              type="button"
              className={`vcu-tab ${effectiveMode === 'before' ? 'vcu-tab--active' : ''}`}
              onClick={() => setViewMode('before')}
            >
              修改前
            </button>
          )}
          {preview.afterRollbackDataUrl && (
            <button
              type="button"
              className={`vcu-tab ${effectiveMode === 'rolled_back' ? 'vcu-tab--active' : ''}`}
              onClick={() => setViewMode('rolled_back')}
            >
              回滚后
            </button>
          )}
          {preview.beforeDataUrl && preview.afterDataUrl && (
            <button
              type="button"
              className="vcu-tab"
              onMouseDown={() => setHoldingBefore(true)}
              onMouseUp={() => setHoldingBefore(false)}
              onMouseLeave={() => setHoldingBefore(false)}
            >
              按住对比原图
            </button>
          )}
        </div>
      )}

      {activeImage ? (
        <img
          className="vcu-preview-img"
          src={activeImage}
          alt={effectiveMode === 'before' ? '修改前预览' : '修改后预览'}
        />
      ) : (
        <div style={{ fontSize: 12, color: 'var(--vi-text-muted)', marginTop: 4 }}>
          {activeSummary ?? '当前目标应用未提供画面预览，仅展示结构化步骤摘要。'}
        </div>
      )}

      {activeSummary && activeImage && (
        <div style={{ fontSize: 11.5, color: 'var(--vi-text-muted)', marginTop: 6 }}>
          {activeSummary}
        </div>
      )}

      <div className="vcu-actions">
        {canRollback && undoTier !== 'tier3_manual_only' && !isRolledBack && (
          <button
            type="button"
            className="vcu-btn vcu-btn--primary"
            disabled={isBusy}
            onClick={onRollback}
            data-testid="one-click-rollback-btn"
          >
            ↩ 一键撤销本轮改动
          </button>
        )}
        {isRolledBack && (
          <span className="vcu-badge vcu-badge--ok" data-testid="rolled-back-badge">
            已回滚至执行前状态
          </span>
        )}
        {undoTier === 'tier3_manual_only' && (
          <span style={{ fontSize: 11.5, color: 'var(--vi-warn)' }}>
            该应用当前处于手动撤销模式，如需恢复请在目标应用内按 ⌘Z / Ctrl+Z。
          </span>
        )}
      </div>
    </div>
  );
};
