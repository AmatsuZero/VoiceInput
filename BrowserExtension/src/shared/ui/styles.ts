export const PANEL_CSS = `
:host, .vi-root {
  all: initial;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Helvetica Neue", sans-serif;
  font-size: 13px;
  line-height: 1.5;
  color: #111827;
  box-sizing: border-box;
  -webkit-font-smoothing: antialiased;
}

.vi-root *, .vi-root *::before, .vi-root *::after {
  box-sizing: border-box;
}

.vi-shell {
  display: flex;
  flex-direction: column;
  height: 100%;
  width: 100%;
  background: #f8fafc;
  color: #111827;
  overflow: hidden;
}

.vi-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  background: #ffffff;
  border-bottom: 1px solid #e5e7eb;
  flex-shrink: 0;
}

.vi-brand {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.vi-logo {
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: linear-gradient(135deg, #2563eb, #4f46e5);
  color: #ffffff;
  font-weight: 700;
  font-size: 12px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.vi-title-wrap {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.vi-title {
  font-size: 13px;
  font-weight: 600;
  color: #111827;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vi-conn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11px;
  color: #6b7280;
}

.vi-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  display: inline-block;
  flex-shrink: 0;
}
.vi-dot.connected { background: #10b981; }
.vi-dot.reconnecting, .vi-dot.connecting, .vi-dot.pairing { background: #f59e0b; }
.vi-dot.failed, .vi-dot.disconnected { background: #ef4444; }

.vi-header-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.vi-select {
  height: 26px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid #d1d5db;
  background: #ffffff;
  color: #111827;
  font-size: 12px;
  cursor: pointer;
}

.vi-icon-btn {
  height: 26px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid #e5e7eb;
  background: #ffffff;
  color: #374151;
  font-size: 12px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.vi-icon-btn:hover { background: #f3f4f6; }

.vi-body {
  flex: 1;
  overflow-y: auto;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.vi-card {
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  padding: 12px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.04);
}

.vi-card-warn {
  background: #fffbeb;
  border-color: #f59e0b;
}

.vi-card-danger {
  background: #fef2f2;
  border-color: #ef4444;
}

.vi-card-info {
  background: #eff6ff;
  border-color: #3b82f6;
}

.vi-card-title {
  font-size: 13px;
  font-weight: 600;
  color: #111827;
  margin: 0 0 6px 0;
}

.vi-card-text {
  font-size: 12px;
  color: #4b5563;
  margin: 0 0 8px 0;
}

.vi-btn-row {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}

.vi-btn {
  height: 32px;
  padding: 0 12px;
  border-radius: 7px;
  border: 1px solid #d1d5db;
  background: #ffffff;
  color: #1f2937;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
}
.vi-btn:hover:not(:disabled) { background: #f3f4f6; }
.vi-btn:disabled { opacity: 0.5; cursor: not-allowed; }

.vi-btn-primary {
  background: #2563eb;
  border-color: #2563eb;
  color: #ffffff;
}
.vi-btn-primary:hover:not(:disabled) { background: #1d4ed8; }

.vi-btn-danger {
  background: #dc2626;
  border-color: #dc2626;
  color: #ffffff;
}
.vi-btn-danger:hover:not(:disabled) { background: #b91c1c; }

.vi-btn-amber {
  background: #d97706;
  border-color: #d97706;
  color: #ffffff;
}
.vi-btn-amber:hover:not(:disabled) { background: #b45309; }

.vi-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
  background: #e5e7eb;
  color: #374151;
}
.vi-badge-blue { background: #dbeafe; color: #1d4ed8; }
.vi-badge-green { background: #d1fae5; color: #047857; }
.vi-badge-amber { background: #fef3c7; color: #b45309; }
.vi-badge-red { background: #fee2e2; color: #b91c1c; }

.vi-prompt-bubble {
  background: #eef2ff;
  border: 1px solid #c7d2fe;
  color: #1e1b4b;
  border-radius: 10px;
  padding: 9px 11px;
  font-size: 13px;
  font-weight: 500;
}

.vi-step-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.vi-step-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: 12px;
  color: #1f2937;
}

.vi-step-icon {
  width: 16px;
  height: 16px;
  border-radius: 50%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 10px;
  font-weight: 700;
  flex-shrink: 0;
  margin-top: 2px;
}
.vi-step-icon.done { background: #10b981; color: #fff; }
.vi-step-icon.running { background: #2563eb; color: #fff; }
.vi-step-icon.waiting { background: #f59e0b; color: #fff; }
.vi-step-icon.error { background: #ef4444; color: #fff; }

.vi-mcp-toggle {
  margin-top: 8px;
  background: none;
  border: none;
  padding: 0;
  color: #2563eb;
  font-size: 11px;
  cursor: pointer;
}

.vi-mcp-log {
  margin-top: 6px;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 7px;
  padding: 8px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  max-height: 140px;
  overflow-y: auto;
}

.vi-composer {
  padding: 10px 12px 12px;
  background: #ffffff;
  border-top: 1px solid #e5e7eb;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.vi-textarea {
  width: 100%;
  min-height: 58px;
  max-height: 130px;
  resize: vertical;
  padding: 8px 10px;
  border-radius: 8px;
  border: 1px solid #d1d5db;
  font-family: inherit;
  font-size: 13px;
  color: #111827;
  background: #ffffff;
  outline: none;
}
.vi-textarea:focus { border-color: #2563eb; box-shadow: 0 0 0 2px rgba(37, 99, 235, 0.14); }

.vi-countdown-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 7px;
  background: #eff6ff;
  border: 1px solid #93c5fd;
  font-size: 12px;
  color: #1e40af;
}

.vi-voice-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 7px 10px;
  border-radius: 7px;
  background: #fef2f2;
  border: 1px solid #fca5a5;
  color: #991b1b;
  font-size: 12px;
}

.vi-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.vi-chip {
  padding: 4px 9px;
  border-radius: 999px;
  border: 1px solid #dbeafe;
  background: #eff6ff;
  color: #1d4ed8;
  font-size: 11px;
  cursor: pointer;
}
.vi-chip:hover { background: #dbeafe; }

.vi-composer-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.vi-disclaimer-box {
  background: #fffbeb;
  border: 1px solid #f59e0b;
  border-radius: 10px;
  padding: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.vi-disclaimer-list {
  margin: 0;
  padding-left: 18px;
  font-size: 12px;
  color: #374151;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.vi-checkbox-label {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: 12px;
  color: #111827;
  cursor: pointer;
  user-select: none;
}

.vi-input {
  height: 30px;
  padding: 0 9px;
  border-radius: 6px;
  border: 1px solid #d1d5db;
  font-size: 12px;
  color: #111827;
  background: #ffffff;
  flex: 1;
}

.vi-domain-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 6px;
}

.vi-domain-tag {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 8px;
  border-radius: 6px;
  background: #f3f4f6;
  border: 1px solid #e5e7eb;
  font-size: 11px;
  color: #1f2937;
}

.vi-domain-remove {
  border: none;
  background: none;
  color: #6b7280;
  cursor: pointer;
  padding: 0 2px;
  font-size: 12px;
}
.vi-domain-remove:hover { color: #dc2626; }

.vi-pair-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 22px;
  font-weight: 700;
  letter-spacing: 5px;
  color: #1d4ed8;
  text-align: center;
  padding: 8px;
  background: #ffffff;
  border-radius: 8px;
  border: 1px dashed #93c5fd;
  margin: 6px 0;
}

.vi-hint {
  font-size: 11px;
  color: #6b7280;
}
`;
