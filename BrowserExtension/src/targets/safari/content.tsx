import React, { useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ActionExecutor } from '../../shared/dom-engine/action-executor';
import type { AtomicActionName } from '../../shared/protocol/schema';
import { PanelApp } from '../../shared/ui/PanelApp';
import { createRuntimePanelBridge } from '../../shared/ui/bridge';

const HOST_ID = 'voiceinput-safari-drawer-host';
const executor = new ActionExecutor();

const DRAWER_WRAPPER_CSS = `
.vi-safari-backdrop-shell {
  position: fixed;
  top: 0;
  right: 0;
  height: 100vh;
  z-index: 2147483645;
  display: flex;
  align-items: stretch;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", sans-serif;
}

.vi-safari-resize-handle {
  width: 6px;
  cursor: col-resize;
  background: transparent;
  transition: background 120ms ease;
}
.vi-safari-resize-handle:hover {
  background: rgba(37, 99, 235, 0.28);
}

.vi-safari-drawer-frame {
  height: 100%;
  background: #f8fafc;
  border-left: 1px solid #cbd5e1;
  box-shadow: -8px 0 28px rgba(15, 23, 42, 0.16);
  overflow: hidden;
}

.vi-safari-fab {
  position: fixed;
  right: 0;
  top: 42%;
  z-index: 2147483645;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 9px 11px 9px 12px;
  border-radius: 10px 0 0 10px;
  border: 1px solid #c7d2fe;
  border-right: none;
  background: linear-gradient(135deg, #2563eb, #4f46e5);
  color: #ffffff;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", sans-serif;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  box-shadow: -4px 4px 16px rgba(37, 99, 235, 0.28);
}
.vi-safari-fab:hover {
  filter: brightness(1.06);
}
`;

const SafariOverlayDrawer: React.FC = () => {
  const [open, setOpen] = useState(false);
  const [width, setWidth] = useState(380);
  const bridgeRef = useRef(createRuntimePanelBridge());
  const draggingRef = useRef(false);

  useEffect(() => {
    const onMessage = (message: unknown, _sender: chrome.runtime.MessageSender, sendResponse: (r?: unknown) => void) => {
      if (!message || typeof message !== 'object') return false;
      const msg = message as { type?: string; open?: boolean };
      if (msg.type === 'bg.toggle_safari_drawer') {
        setOpen((prev) => (typeof msg.open === 'boolean' ? msg.open : !prev));
        sendResponse({ ok: true });
        return false;
      }
      return false;
    };

    chrome.runtime.onMessage.addListener(onMessage);
    return () => chrome.runtime.onMessage.removeListener(onMessage);
  }, []);

  useEffect(() => {
    const onMouseMove = (e: MouseEvent) => {
      if (!draggingRef.current) return;
      const next = Math.min(560, Math.max(320, window.innerWidth - e.clientX));
      setWidth(next);
    };
    const onMouseUp = () => {
      if (!draggingRef.current) return;
      draggingRef.current = false;
      void bridgeRef.current.updateSettings({ safariDrawerWidth: width });
    };
    window.addEventListener('mousemove', onMouseMove);
    window.addEventListener('mouseup', onMouseUp);
    return () => {
      window.removeEventListener('mousemove', onMouseMove);
      window.removeEventListener('mouseup', onMouseUp);
    };
  }, [width]);

  return (
    <>
      <style>{DRAWER_WRAPPER_CSS}</style>
      {open ? (
        <div className="vi-safari-backdrop-shell">
          <div
            className="vi-safari-resize-handle"
            title="拖拽调整右侧抽屉宽度"
            onMouseDown={() => {
              draggingRef.current = true;
            }}
          />
          <div className="vi-safari-drawer-frame" style={{ width }}>
            <PanelApp
              bridge={bridgeRef.current}
              onCollapseDrawer={() => setOpen(false)}
            />
          </div>
        </div>
      ) : (
        <button
          type="button"
          className="vi-safari-fab"
          onClick={() => setOpen(true)}
          title="展开 VoiceInput 语音助手"
        >
          <span>V</span>
          <span>助手</span>
        </button>
      )}
    </>
  );
};

function mountSafariDrawer(): void {
  if (window.top !== window) return; // top-frame only
  if (document.getElementById(HOST_ID)) return;

  const host = document.createElement('div');
  host.id = HOST_ID;
  host.setAttribute('data-voiceinput-ext', 'true');
  document.documentElement.appendChild(host);

  const shadow = host.attachShadow({ mode: 'open' });
  const mountNode = document.createElement('div');
  shadow.appendChild(mountNode);

  createRoot(mountNode).render(
    <React.StrictMode>
      <SafariOverlayDrawer />
    </React.StrictMode>,
  );
}

// Wire unified DOM Execution Engine messages
chrome.runtime.onMessage.addListener((message: unknown, _sender, sendResponse) => {
  if (!message || typeof message !== 'object') return false;
  const msg = message as {
    type?: string;
    ref?: number;
    action?: AtomicActionName;
    params?: Record<string, unknown>;
  };

  if (msg.type === 'bg.inspect_ref' && typeof msg.ref === 'number') {
    sendResponse({ hint: executor.inspectRef(msg.ref) });
    return false;
  }

  if (msg.type === 'bg.dom_exec' && msg.action) {
    executor
      .execute(msg.action, msg.params ?? {})
      .then((res) => sendResponse(res))
      .catch((err) =>
        sendResponse({
          ok: false,
          errorCode: 'EXECUTION_ERROR',
          errorMessage: err instanceof Error ? err.message : String(err),
        }),
      );
    return true;
  }

  return false;
});

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', mountSafariDrawer, { once: true });
} else {
  mountSafariDrawer();
}
