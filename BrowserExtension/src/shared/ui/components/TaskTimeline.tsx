import React, { useState } from 'react';
import type { ActiveTaskState } from '../../background/session-store';

interface TaskTimelineProps {
  task: ActiveTaskState;
  onStop: () => void;
  onRetryPrompt?: (prompt: string) => void;
}

const PHASE_LABELS: Record<ActiveTaskState['phase'], { label: string; badgeClass: string }> = {
  idle: { label: '空闲', badgeClass: '' },
  listening: { label: '语音识别中', badgeClass: 'vi-badge-blue' },
  running: { label: '执行中', badgeClass: 'vi-badge-blue' },
  waiting_approval: { label: '等待确认', badgeClass: 'vi-badge-amber' },
  waiting_takeover: { label: '等待人工接管', badgeClass: 'vi-badge-blue' },
  interrupted: { label: '服务中断', badgeClass: 'vi-badge-amber' },
  done: { label: '已完成', badgeClass: 'vi-badge-green' },
  stopped: { label: '已停止', badgeClass: 'vi-badge-red' },
  error: { label: '执行出错', badgeClass: 'vi-badge-red' },
};

function stepSymbol(status: 'running' | 'done' | 'error' | 'waiting'): string {
  switch (status) {
    case 'done':
      return '✓';
    case 'running':
      return '⋯';
    case 'waiting':
      return '!';
    case 'error':
      return '×';
  }
}

export const TaskTimeline: React.FC<TaskTimelineProps> = ({ task, onStop, onRetryPrompt }) => {
  const [showMcp, setShowMcp] = useState(false);
  const phaseInfo = PHASE_LABELS[task.phase];
  const isActive =
    task.phase === 'running' ||
    task.phase === 'waiting_approval' ||
    task.phase === 'waiting_takeover';

  return (
    <div className="vi-card" data-testid="task-timeline">
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <span className={`vi-badge ${phaseInfo.badgeClass}`}>{phaseInfo.label}</span>
          <span className="vi-badge">
            已授权 {task.allowedTabIds.length} 个标签页
          </span>
        </div>
        {isActive && (
          <button
            type="button"
            className="vi-btn vi-btn-danger"
            style={{ height: 26, padding: '0 10px' }}
            onClick={onStop}
            data-testid="stop-task-btn"
          >
            停止
          </button>
        )}
      </div>

      <div className="vi-prompt-bubble">{task.prompt}</div>

      {task.steps.length > 0 && (
        <ul className="vi-step-list" style={{ marginTop: 10 }}>
          {task.steps.map((step) => (
            <li key={step.stepId} className="vi-step-item">
              <span className={`vi-step-icon ${step.status}`}>{stepSymbol(step.status)}</span>
              <span>{step.summary}</span>
            </li>
          ))}
        </ul>
      )}

      {task.message && (
        <p
          className="vi-card-text"
          style={{
            marginTop: 10,
            marginBottom: 0,
            color: task.phase === 'error' || task.phase === 'stopped' ? '#b91c1c' : '#374151',
          }}
        >
          {task.message}
        </p>
      )}

      {task.phase === 'interrupted' && task.recoverable && onRetryPrompt && (
        <div className="vi-btn-row">
          <button
            type="button"
            className="vi-btn vi-btn-primary"
            onClick={() => onRetryPrompt(task.prompt)}
            data-testid="retry-interrupted-btn"
          >
            确认页面无误，重新发起任务
          </button>
        </div>
      )}

      {task.mcpLogs.length > 0 && (
        <div>
          <button
            type="button"
            className="vi-mcp-toggle"
            onClick={() => setShowMcp((v) => !v)}
            data-testid="toggle-mcp-logs"
          >
            {showMcp ? '收起底层 MCP 调用明细' : `查看底层 MCP 调用明细（${task.mcpLogs.length}）`}
          </button>
          {showMcp && (
            <div className="vi-mcp-log" data-testid="mcp-log-box">
              {task.mcpLogs.map((log) => (
                <div key={log.id}>
                  [{log.status}] {log.toolName}
                  {log.durationMs !== undefined ? ` (${log.durationMs}ms)` : ''}
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
};
