import type { PendingApprovalCard } from '@voiceinput/voice-control-ui';
import type React from 'react';
import type { MessagePayloads } from '../../protocol/schema';

interface ApprovalAndTakeoverCardsProps {
  approval: PendingApprovalCard | null;
  takeover: MessagePayloads['takeover.request'] | null;
  onRespondApproval: (requestId: string, decision: 'approve' | 'reject' | 'takeover') => void;
  onResumeTakeover: () => void;
}

export const ApprovalAndTakeoverCards: React.FC<ApprovalAndTakeoverCardsProps> = ({
  approval,
  takeover,
  onRespondApproval,
  onResumeTakeover,
}) => {
  return (
    <>
      {approval && (
        <div className="vi-card vi-card-warn" data-testid="approval-card">
          <div
            style={{
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              marginBottom: 6,
            }}
          >
            <h4 className="vi-card-title" style={{ margin: 0 }}>
              高风险操作，需要你确认
            </h4>
            <span className="vi-badge vi-badge-amber">{approval.title}</span>
          </div>
          <p className="vi-card-text" style={{ color: '#111827', fontWeight: 500 }}>
            {approval.summary}
          </p>
          {approval.details?.map((detail) => (
            <p className="vi-card-text" key={detail}>
              {detail}
            </p>
          ))}
          <div className="vi-btn-row">
            <button
              type="button"
              className="vi-btn vi-btn-amber"
              onClick={() => onRespondApproval(approval.approvalId, 'approve')}
              data-testid="approve-once-btn"
            >
              确认执行这一次
            </button>
            <button
              type="button"
              className="vi-btn"
              onClick={() => onRespondApproval(approval.approvalId, 'takeover')}
              data-testid="takeover-instead-btn"
            >
              我来亲自操作
            </button>
            <button
              type="button"
              className="vi-btn"
              onClick={() => onRespondApproval(approval.approvalId, 'reject')}
              data-testid="reject-action-btn"
            >
              取消此步
            </button>
          </div>
        </div>
      )}

      {takeover && (
        <div className="vi-card vi-card-info" data-testid="takeover-card">
          <div
            style={{
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              marginBottom: 6,
            }}
          >
            <h4 className="vi-card-title" style={{ margin: 0 }}>
              已暂停，等待你亲自完成
            </h4>
            {takeover.domain && <span className="vi-badge vi-badge-blue">{takeover.domain}</span>}
          </div>
          <p className="vi-card-text">{takeover.reason}</p>
          <div className="vi-btn-row">
            <button
              type="button"
              className="vi-btn vi-btn-primary"
              onClick={onResumeTakeover}
              data-testid="resume-takeover-btn"
            >
              我已完成，继续执行
            </button>
          </div>
        </div>
      )}
    </>
  );
};
