import type { AtomicActionName } from '../protocol/schema';
import type { ContentExecResult } from '../background/command-router';
import { RefStore } from './ref-store';
import { buildPageSnapshot, extractVisibleText } from './snapshot';
import { detectCaptchaOrLoginWall } from './captcha-detector';
import { highlightElement } from './highlighter';

function setNativeInputValue(el: HTMLInputElement | HTMLTextAreaElement, value: string): void {
  const proto =
    el instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype;
  const descriptor = Object.getOwnPropertyDescriptor(proto, 'value');
  if (descriptor?.set) {
    descriptor.set.call(el, value);
  } else {
    el.value = value;
  }
}

export class ActionExecutor {
  readonly refStore: RefStore;

  constructor(refStore = new RefStore()) {
    this.refStore = refStore;
  }

  inspectRef(ref: number) {
    return this.refStore.inspect(ref);
  }

  async execute(
    action: AtomicActionName,
    params: Record<string, unknown> = {},
  ): Promise<ContentExecResult> {
    // Always check for blocking CAPTCHA / QR-login modals on snapshot and interaction
    if (action === 'snapshot' || action === 'click' || action === 'type') {
      const captcha = detectCaptchaOrLoginWall();
      if (captcha.detected) {
        return {
          ok: false,
          errorCode: 'TAKEOVER_REQUIRED',
          errorMessage: captcha.reason,
          captchaDetected: {
            reason: captcha.reason ?? '检测到安全验证弹窗，请亲自完成验证。',
            domain: captcha.domain,
          },
        };
      }
    }

    switch (action) {
      case 'snapshot': {
        const maxElements =
          typeof params.maxElements === 'number' ? params.maxElements : 250;
        const snapshot = buildPageSnapshot(this.refStore, { maxElements });
        return { ok: true, payload: snapshot as unknown as Record<string, unknown> };
      }

      case 'click': {
        const ref = Number(params.ref);
        const resolved = this.refStore.resolve(ref);
        if (!resolved.ok) {
          return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
        }
        const el = resolved.element;
        el.scrollIntoView?.({ block: 'center', inline: 'center' });
        highlightElement(el);
        el.focus?.();
        el.dispatchEvent(new MouseEvent('mouseover', { bubbles: true, cancelable: true }));
        el.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
        el.dispatchEvent(new MouseEvent('mouseup', { bubbles: true, cancelable: true }));
        el.click();
        return {
          ok: true,
          payload: { clickedRef: ref, tag: el.tagName.toLowerCase() },
        };
      }

      case 'type': {
        const ref = Number(params.ref);
        const text = String(params.text ?? '');
        const clear = params.clear !== false;
        const pressEnter = Boolean(params.pressEnter);

        const resolved = this.refStore.resolve(ref);
        if (!resolved.ok) {
          return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
        }
        const el = resolved.element;
        el.scrollIntoView?.({ block: 'center', inline: 'center' });
        highlightElement(el);
        el.focus?.();

        if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
          const nextValue = clear ? text : `${el.value}${text}`;
          setNativeInputValue(el, nextValue);
          el.dispatchEvent(new Event('input', { bubbles: true }));
          el.dispatchEvent(new Event('change', { bubbles: true }));
        } else if (el.isContentEditable || el.getAttribute('contenteditable') === 'true') {
          el.textContent = clear ? text : `${el.textContent ?? ''}${text}`;
          el.dispatchEvent(new Event('input', { bubbles: true }));
        } else {
          return {
            ok: false,
            errorCode: 'EXECUTION_ERROR',
            errorMessage: `目标元素 ref=${ref}（<${el.tagName.toLowerCase()}>）不支持文本输入。`,
          };
        }

        if (pressEnter) {
          el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
          el.dispatchEvent(new KeyboardEvent('keyup', { key: 'Enter', bubbles: true, cancelable: true }));
        }

        return { ok: true, payload: { typedRef: ref, length: text.length } };
      }

      case 'press_key': {
        const key = String(params.key ?? 'Enter');
        let target: Element | null = document.activeElement;
        if (typeof params.ref === 'number') {
          const resolved = this.refStore.resolve(params.ref);
          if (!resolved.ok) {
            return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
          }
          target = resolved.element;
          resolved.element.focus?.();
        }
        const dest = target ?? document.body;
        dest.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
        dest.dispatchEvent(new KeyboardEvent('keypress', { key, bubbles: true, cancelable: true }));
        dest.dispatchEvent(new KeyboardEvent('keyup', { key, bubbles: true, cancelable: true }));
        return { ok: true, payload: { key } };
      }

      case 'scroll': {
        const direction = String(params.direction ?? 'down');
        const amount = typeof params.amount === 'number' ? params.amount : 520;
        if (typeof params.ref === 'number') {
          const resolved = this.refStore.resolve(params.ref);
          if (!resolved.ok) {
            return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
          }
          const el = resolved.element;
          if (direction === 'top') el.scrollTop = 0;
          else if (direction === 'bottom') el.scrollTop = el.scrollHeight;
          else el.scrollTop += direction === 'up' ? -amount : amount;
          return { ok: true, payload: { ref: params.ref, scrollTop: el.scrollTop } };
        }
        if (direction === 'top') window.scrollTo(0, 0);
        else if (direction === 'bottom') window.scrollTo(0, document.body.scrollHeight);
        else window.scrollBy(0, direction === 'up' ? -amount : amount);
        return { ok: true, payload: { scrollY: window.scrollY } };
      }

      case 'select_option': {
        const ref = Number(params.ref);
        const resolved = this.refStore.resolve(ref);
        if (!resolved.ok) {
          return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
        }
        const el = resolved.element;
        if (!(el instanceof HTMLSelectElement)) {
          return {
            ok: false,
            errorCode: 'EXECUTION_ERROR',
            errorMessage: `元素 ref=${ref} 不是下拉选择框（<select>）。`,
          };
        }
        const wantedValue = typeof params.value === 'string' ? params.value : undefined;
        const wantedLabel = typeof params.label === 'string' ? params.label : undefined;
        const match = Array.from(el.options).find(
          (opt) =>
            (wantedValue !== undefined && opt.value === wantedValue) ||
            (wantedLabel !== undefined && opt.text.trim() === wantedLabel.trim()),
        );
        if (!match) {
          return {
            ok: false,
            errorCode: 'ELEMENT_NOT_FOUND',
            errorMessage: `未在下拉框中找到匹配的选项（value=${wantedValue ?? ''}, label=${wantedLabel ?? ''}）。`,
          };
        }
        highlightElement(el);
        el.value = match.value;
        el.dispatchEvent(new Event('input', { bubbles: true }));
        el.dispatchEvent(new Event('change', { bubbles: true }));
        return { ok: true, payload: { ref, value: match.value, label: match.text } };
      }

      case 'hover': {
        const ref = Number(params.ref);
        const resolved = this.refStore.resolve(ref);
        if (!resolved.ok) {
          return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
        }
        const el = resolved.element;
        el.scrollIntoView?.({ block: 'center', inline: 'center' });
        highlightElement(el, 500);
        el.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
        el.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false }));
        return { ok: true, payload: { hoveredRef: ref } };
      }

      case 'wait_for': {
        const timeoutMs = Math.min(typeof params.timeoutMs === 'number' ? params.timeoutMs : 5000, 15000);
        const text = typeof params.text === 'string' ? params.text : undefined;
        const selector = typeof params.selector === 'string' ? params.selector : undefined;
        const deadline = Date.now() + timeoutMs;

        while (Date.now() <= deadline) {
          if (selector && document.querySelector(selector)) {
            return { ok: true, payload: { matched: 'selector', selector } };
          }
          if (text && (document.body?.textContent ?? '').includes(text)) {
            return { ok: true, payload: { matched: 'text', text } };
          }
          await new Promise((r) => setTimeout(r, 80));
        }

        return {
          ok: false,
          errorCode: 'TIMEOUT',
          errorMessage: `等待超时（${timeoutMs}ms）：未出现目标内容。`,
        };
      }

      case 'extract_text': {
        const maxChars = typeof params.maxChars === 'number' ? Math.min(params.maxChars, 12000) : 6000;
        let root: Element = document.body;
        if (typeof params.ref === 'number') {
          const resolved = this.refStore.resolve(params.ref);
          if (!resolved.ok) {
            return { ok: false, errorCode: resolved.errorCode, errorMessage: resolved.message };
          }
          root = resolved.element;
        } else if (typeof params.selector === 'string') {
          const found = document.querySelector(params.selector);
          if (!found) {
            return {
              ok: false,
              errorCode: 'ELEMENT_NOT_FOUND',
              errorMessage: `未找到选择器：${params.selector}`,
            };
          }
          root = found;
        }
        return {
          ok: true,
          payload: { text: extractVisibleText(root, maxChars) },
        };
      }

      default:
        return {
          ok: false,
          errorCode: 'EXECUTION_ERROR',
          errorMessage: `Content script 不支持动作 ${action}`,
        };
    }
  }
}
