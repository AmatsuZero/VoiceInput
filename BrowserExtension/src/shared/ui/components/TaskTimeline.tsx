import { ControlStepList, type ControlTaskState } from '@voiceinput/voice-control-ui';
import type React from 'react';
import { useState } from 'react';
import type { ActiveTaskState } from '../../background/session-store';

interface TaskTimelineProps {
  task: ControlTaskState;
  browserTask: Pick<ActiveTaskState, 'allowedTabIds' | 'prompt' | 'recoverable' | 'mcpLogs'>;
  onStop: () => void;
  onRetryPrompt?: (prompt: string) => void;
}

const PHASE_LABELS: Record<ControlTaskState['phase'], { label: string; badgeClass: string }> = {
  idle: { label: '空闲', badgeClass: '' },
  listening: { label: '语音识别中', badgeClass: 'vi-badge-blue' },
  running: { label: '执行中', badgeClass: 'vi-badge-blue' },
  waiting_approval: { label: '等待确认', badgeClass: 'vi-badge-amber' },
  waiting_takeover: { label: '等待人工接管', badgeClass: 'vi-badge-blue' },
  interrupted: { label: '服务中断', badgeClass: 'vi-badge-amber' },
  waiting_checkpoint_decision: { label: '等待确认', badgeClass: 'vi-badge-amber' },
  stopping_host_op: { label: '正在停止', badgeClass: 'vi-badge-amber' },
  rolled_back: { label: '已撤销', badgeClass: 'vi-badge-green' },
  completed: { label: '已完成', badgeClass: 'vi-badge-green' },
  stopped: { label: '已停止', badgeClass: 'vi-badge-red' },
  failed: { label: '执行出错', badgeClass: 'vi-badge-red' },
};

export const TaskTimeline: React.FC<TaskTimelineProps> = ({
  task,
  browserTask,
  onStop,
  onRetryPrompt,
}) => {
  const [showMcp, setShowMcp] = useState(false);
  const phaseInfo = PHASE_LABELS[task.phase];
  const isActive =
    task.phase === 'running' ||
    task.phase === 'waiting_approval' ||
    task.phase === 'waiting_takeover';

  return (
    <div className="vi-card" data-testid="task-timeline">
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          marginBottom: 8,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <span className={`vi-badge ${phaseInfo.badgeClass}`}>{phaseInfo.label}</span>
          <span className="vi-badge">已授权 {browserTask.allowedTabIds.length} 个标签页</span>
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

      <div className="vi-prompt-bubble">{browserTask.prompt}</div>

      <ControlStepList host="browser" steps={task.steps} />

      {task.phase === 'completed' && task.undoTier === 'tier3_manual_only' && (
        <p className="vi-card-text" data-testid="browser-manual-undo">
          浏览器操作请使用页面内撤销或返回上一页。
        </p>
      )}

      {task.statusText && (
        <p
          className="vi-card-text"
          style={{
            marginTop: 10,
            marginBottom: 0,
            color: task.phase === 'failed' || task.phase === 'stopped' ? '#b91c1c' : '#374151',
          }}
        >
          {task.statusText}
        </p>
      )}

      {task.phase === 'interrupted' && browserTask.recoverable && onRetryPrompt && (
        <div className="vi-btn-row">
          <button
            type="button"
            className="vi-btn vi-btn-primary"
            onClick={() => onRetryPrompt(browserTask.prompt)}
            data-testid="retry-interrupted-btn"
          >
            确认页面无误，重新发起任务
          </button>
        </div>
      )}

      {browserTask.mcpLogs.length > 0 && (
        <div>
          <button
            type="button"
            className="vi-mcp-toggle"
            onClick={() => setShowMcp((v) => !v)}
            data-testid="toggle-mcp-logs"
          >
            {showMcp
              ? '收起底层 MCP 调用明细'
              : `查看底层 MCP 调用明细（${browserTask.mcpLogs.length}）`}
          </button>
          {showMcp && (
            <div className="vi-mcp-log" data-testid="mcp-log-box">
              {browserTask.mcpLogs.map((log) => (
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
