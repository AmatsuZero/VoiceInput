export const VOICE_CONTROL_UI_CSS = `
:root {
  color-scheme: light dark;
  --vi-bg: rgba(255, 255, 255, 0.94);
  --vi-surface: #f7f8fa;
  --vi-surface-2: #eef1f6;
  --vi-border: rgba(15, 23, 42, 0.11);
  --vi-text: #0f172a;
  --vi-text-muted: #526074;
  --vi-primary: #2563eb;
  --vi-primary-hover: #1d4ed8;
  --vi-danger: #dc2626;
  --vi-danger-soft: rgba(220, 38, 38, 0.12);
  --vi-warn: #d97706;
  --vi-warn-soft: rgba(217, 119, 6, 0.14);
  --vi-ok: #16a34a;
  --vi-ok-soft: rgba(22, 163, 74, 0.14);
  --vi-radius: 14px;
  --vi-shadow: 0 12px 32px rgba(15, 23, 42, 0.18);
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Segoe UI", sans-serif;
}

@media (prefers-color-scheme: dark) {
  :root {
    --vi-bg: rgba(24, 27, 34, 0.94);
    --vi-surface: #20242e;
    --vi-surface-2: #2a303d;
    --vi-border: rgba(255, 255, 255, 0.11);
    --vi-text: #f1f5f9;
    --vi-text-muted: #9aa7ba;
    --vi-primary: #3b82f6;
    --vi-primary-hover: #60a5fa;
    --vi-shadow: 0 14px 36px rgba(0, 0, 0, 0.45);
  }
}

.vcu-root {
  box-sizing: border-box;
  color: var(--vi-text);
  font-size: 13px;
  line-height: 1.45;
  -webkit-font-smoothing: antialiased;
}

.vcu-root *, .vcu-root *::before, .vcu-root *::after {
  box-sizing: border-box;
}

.vcu-compact-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 340px;
  height: 60px;
  padding: 8px 12px;
  border-radius: 16px;
  background: var(--vi-bg);
  border: 1px solid var(--vi-border);
  box-shadow: var(--vi-shadow);
  backdrop-filter: blur(18px);
}

.vcu-pulse {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  flex-shrink: 0;
  background: var(--vi-ok);
}

.vcu-pulse--running {
  background: var(--vi-primary);
  box-shadow: 0 0 0 4px rgba(37, 99, 235, 0.22);
}

.vcu-pulse--warn {
  background: var(--vi-warn);
}

.vcu-pulse--off {
  background: var(--vi-text-muted);
}

.vcu-compact-meta {
  flex: 1;
  min-width: 0;
}

.vcu-compact-title {
  font-weight: 600;
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vcu-compact-sub {
  font-size: 11px;
  color: var(--vi-text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vcu-shell {
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100%;
  min-height: 440px;
  background: var(--vi-bg);
  border: 1px solid var(--vi-border);
  border-radius: var(--vi-radius);
  overflow: hidden;
}

.vcu-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--vi-border);
  background: var(--vi-surface);
}

.vcu-header-left {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.vcu-select {
  appearance: none;
  background: var(--vi-surface-2);
  color: var(--vi-text);
  border: 1px solid var(--vi-border);
  border-radius: 8px;
  padding: 4px 10px;
  font-size: 12px;
  font-weight: 600;
  max-width: 165px;
}

.vcu-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  padding: 2px 7px;
  border-radius: 999px;
  font-weight: 600;
  background: var(--vi-surface-2);
  color: var(--vi-text-muted);
}

.vcu-badge--ok {
  background: var(--vi-ok-soft);
  color: var(--vi-ok);
}

.vcu-badge--warn {
  background: var(--vi-warn-soft);
  color: var(--vi-warn);
}

.vcu-badge--danger {
  background: var(--vi-danger-soft);
  color: var(--vi-danger);
}

.vcu-body {
  flex: 1;
  overflow-y: auto;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.vcu-card {
  background: var(--vi-surface);
  border: 1px solid var(--vi-border);
  border-radius: 12px;
  padding: 10px 12px;
}

.vcu-card--warn {
  border-color: rgba(217, 119, 6, 0.45);
  background: var(--vi-warn-soft);
}

.vcu-card--danger {
  border-color: rgba(220, 38, 38, 0.45);
  background: var(--vi-danger-soft);
}

.vcu-card-title {
  font-weight: 600;
  font-size: 12.5px;
  margin-bottom: 4px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.vcu-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  border-radius: 8px;
  border: 1px solid var(--vi-border);
  background: var(--vi-surface-2);
  color: var(--vi-text);
  padding: 5px 10px;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.vcu-btn:disabled {
  opacity: 0.52;
  cursor: not-allowed;
}

.vcu-btn--primary {
  background: var(--vi-primary);
  border-color: transparent;
  color: #ffffff;
}

.vcu-btn--danger {
  background: var(--vi-danger);
  border-color: transparent;
  color: #ffffff;
}

.vcu-btn--ghost {
  background: transparent;
  border-color: transparent;
  padding: 4px 6px;
}

.vcu-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}

.vcu-preview-img {
  width: 100%;
  max-height: 170px;
  object-fit: contain;
  border-radius: 8px;
  background: #0b0f17;
  border: 1px solid var(--vi-border);
  display: block;
  margin-top: 6px;
}

.vcu-tabs {
  display: flex;
  gap: 4px;
  margin-top: 6px;
}

.vcu-tab {
  font-size: 11px;
  padding: 3px 8px;
  border-radius: 6px;
  border: 1px solid var(--vi-border);
  background: transparent;
  color: var(--vi-text-muted);
  cursor: pointer;
}

.vcu-tab--active {
  background: var(--vi-primary);
  border-color: transparent;
  color: #fff;
}

.vcu-steps {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.vcu-step-detail {
  font-size: 11px;
  color: var(--vi-text-muted);
}

.vcu-step {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: 12px;
}

.vcu-composer {
  display: flex;
  gap: 6px;
  padding: 10px 12px;
  border-top: 1px solid var(--vi-border);
  background: var(--vi-surface);
}

.vcu-input {
  flex: 1;
  min-width: 0;
  border-radius: 9px;
  border: 1px solid var(--vi-border);
  background: var(--vi-bg);
  color: var(--vi-text);
  padding: 7px 10px;
  font-size: 12.5px;
  outline: none;
}

.vcu-input:focus {
  border-color: var(--vi-primary);
}
`;
