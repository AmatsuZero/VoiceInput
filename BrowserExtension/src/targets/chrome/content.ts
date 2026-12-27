import { ActionExecutor } from '../../shared/dom-engine/action-executor';
import type { AtomicActionName } from '../../shared/protocol/schema';

const executor = new ActionExecutor();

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
