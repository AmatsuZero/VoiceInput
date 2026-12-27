import type { ElementRiskHint } from '../policy/policy-engine';

export type RefResolution =
  | { ok: true; element: HTMLElement }
  | { ok: false; errorCode: 'STALE_REF' | 'ELEMENT_NOT_FOUND'; message: string };

export class RefStore {
  private generation = 0;
  private nextId = 1;
  private readonly refs = new Map<number, HTMLElement>();

  reset(): number {
    this.generation += 1;
    this.nextId = 1;
    this.refs.clear();
    return this.generation;
  }

  getGeneration(): number {
    return this.generation;
  }

  register(el: HTMLElement): number {
    const id = this.nextId++;
    this.refs.set(id, el);
    return id;
  }

  resolve(ref: number): RefResolution {
    const el = this.refs.get(ref);
    if (!el) {
      return {
        ok: false,
        errorCode: 'STALE_REF',
        message: `元素引用 ref=${ref} 不存在或已被新的页面快照覆盖，请先重新执行 snapshot。`,
      };
    }
    if (!el.isConnected) {
      this.refs.delete(ref);
      return {
        ok: false,
        errorCode: 'STALE_REF',
        message: `元素引用 ref=${ref} 已从当前 DOM 移除（页面已更新），请先重新执行 snapshot。`,
      };
    }
    return { ok: true, element: el };
  }

  inspect(ref: number): ElementRiskHint | undefined {
    const resolved = this.resolve(ref);
    if (!resolved.ok) return undefined;
    const el = resolved.element;
    const tag = el.tagName.toLowerCase();
    const inputEl = el as HTMLInputElement;
    const inputType = tag === 'input' ? (inputEl.type || 'text').toLowerCase() : undefined;
    const btnType = tag === 'button' ? (el.getAttribute('type') || 'submit').toLowerCase() : undefined;
    const isInForm = Boolean(el.closest('form'));
    const isSubmitButton =
      (tag === 'input' && inputType === 'submit') ||
      (tag === 'button' && btnType === 'submit' && isInForm);

    const text = (el.innerText || el.textContent || inputEl.value || '').trim().slice(0, 120);
    return {
      tag,
      role: el.getAttribute('role') ?? undefined,
      text,
      ariaLabel: el.getAttribute('aria-label') ?? el.getAttribute('title') ?? undefined,
      inputType,
      name: el.getAttribute('name') ?? el.getAttribute('placeholder') ?? undefined,
      isSubmitButton,
    };
  }
}
