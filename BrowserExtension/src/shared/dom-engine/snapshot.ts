import type { RefStore } from './ref-store';

export interface SnapshotElement {
  ref: number;
  tag: string;
  role?: string;
  text?: string;
  ariaLabel?: string;
  placeholder?: string;
  inputType?: string;
  value?: string;
  href?: string;
  disabled?: boolean;
  checked?: boolean;
}

export interface PageSnapshot {
  generation: number;
  url: string;
  title: string;
  viewport: { width: number; height: number; scrollY: number };
  elements: SnapshotElement[];
  truncated: boolean;
  textExcerpt: string;
}

const INTERACTIVE_TAGS = new Set(['a', 'button', 'input', 'textarea', 'select', 'option', 'summary']);
const INTERACTIVE_ROLES = new Set([
  'button',
  'link',
  'textbox',
  'searchbox',
  'combobox',
  'listbox',
  'option',
  'tab',
  'menuitem',
  'checkbox',
  'radio',
  'switch',
]);

function isVisible(el: HTMLElement): boolean {
  if (el.hidden) return false;
  if (el.getAttribute('aria-hidden') === 'true') return false;
  const style = window.getComputedStyle(el);
  if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') {
    return false;
  }
  return true;
}

function isInteractive(el: HTMLElement): boolean {
  const tag = el.tagName.toLowerCase();
  if (tag === 'input' && (el as HTMLInputElement).type.toLowerCase() === 'hidden') {
    return false;
  }
  if (INTERACTIVE_TAGS.has(tag)) {
    if (tag === 'a' && !el.hasAttribute('href') && !el.hasAttribute('onclick')) {
      return false;
    }
    return true;
  }
  const role = (el.getAttribute('role') || '').toLowerCase();
  if (INTERACTIVE_ROLES.has(role)) return true;
  if (el.isContentEditable || el.getAttribute('contenteditable') === 'true') return true;
  if (el.hasAttribute('onclick')) return true;
  const tabIndex = el.getAttribute('tabindex');
  if (tabIndex !== null && tabIndex !== '-1') return true;
  return false;
}

function compactText(raw: string | null | undefined, maxLen = 100): string | undefined {
  if (!raw) return undefined;
  const cleaned = raw.replace(/\s+/g, ' ').trim();
  if (!cleaned) return undefined;
  return cleaned.length > maxLen ? `${cleaned.slice(0, maxLen)}…` : cleaned;
}

function collectRoots(root: ParentNode, out: HTMLElement[], maxElements: number, state: { truncated: boolean }): void {
  const children = root.children;
  for (let i = 0; i < children.length; i++) {
    const child = children[i] as HTMLElement;
    if (!child || child.nodeType !== 1) continue;
    // Always skip our own Safari floating drawer / highlight overlays
    if (child.getAttribute('data-voiceinput-ext') === 'true') continue;
    const tag = child.tagName.toLowerCase();
    if (tag === 'script' || tag === 'style' || tag === 'noscript' || tag === 'template') continue;

    if (isInteractive(child) && isVisible(child)) {
      if (out.length < maxElements) {
        out.push(child);
      } else {
        state.truncated = true;
        return;
      }
    }

    if (child.shadowRoot) {
      collectRoots(child.shadowRoot, out, maxElements, state);
      if (state.truncated) return;
    }
    if (child.children.length > 0) {
      collectRoots(child, out, maxElements, state);
      if (state.truncated) return;
    }
  }
}

export function extractVisibleText(root: Element = document.body, maxChars = 4000): string {
  if (!root) return '';
  const chunks: string[] = [];
  let length = 0;

  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent) return NodeFilter.FILTER_REJECT;
      if (parent.closest('[data-voiceinput-ext="true"], script, style, noscript')) {
        return NodeFilter.FILTER_REJECT;
      }
      const style = window.getComputedStyle(parent);
      if (style.display === 'none' || style.visibility === 'hidden') {
        return NodeFilter.FILTER_REJECT;
      }
      return NodeFilter.FILTER_ACCEPT;
    },
  });

  let current = walker.nextNode();
  while (current && length < maxChars) {
    const txt = (current.textContent || '').replace(/\s+/g, ' ').trim();
    if (txt) {
      chunks.push(txt);
      length += txt.length + 1;
    }
    current = walker.nextNode();
  }

  const joined = chunks.join(' ');
  return joined.length > maxChars ? `${joined.slice(0, maxChars)}…` : joined;
}

export function buildPageSnapshot(
  refStore: RefStore,
  options: { maxElements?: number; maxTextChars?: number; doc?: Document } = {},
): PageSnapshot {
  const doc = options.doc ?? document;
  const maxElements = options.maxElements ?? 250;
  const maxTextChars = options.maxTextChars ?? 1600;

  const generation = refStore.reset();
  const candidates: HTMLElement[] = [];
  const state = { truncated: false };

  if (doc.body) {
    collectRoots(doc.body, candidates, maxElements, state);
  }

  const elements: SnapshotElement[] = candidates.map((el) => {
    const ref = refStore.register(el);
    const tag = el.tagName.toLowerCase();
    const role = el.getAttribute('role') ?? undefined;
    const ariaLabel = compactText(el.getAttribute('aria-label') || el.getAttribute('title'), 80);
    const placeholder = compactText(el.getAttribute('placeholder'), 60);
    const text = compactText(el.innerText || el.textContent, 100);

    const item: SnapshotElement = { ref, tag };
    if (role) item.role = role;
    if (text) item.text = text;
    if (ariaLabel && ariaLabel !== text) item.ariaLabel = ariaLabel;
    if (placeholder) item.placeholder = placeholder;

    if (tag === 'input' || tag === 'textarea' || tag === 'select') {
      const inputEl = el as HTMLInputElement;
      const inputType = tag === 'input' ? (inputEl.type || 'text').toLowerCase() : tag;
      item.inputType = inputType;
      if (inputType === 'password') {
        item.value = inputEl.value ? '••••••' : '';
      } else if (inputType === 'checkbox' || inputType === 'radio') {
        item.checked = Boolean(inputEl.checked);
      } else if (inputEl.value) {
        item.value = compactText(inputEl.value, 80);
      }
      if (inputEl.disabled) item.disabled = true;
    }

    if (tag === 'a') {
      const href = el.getAttribute('href');
      if (href) item.href = href.slice(0, 160);
    }

    if (tag === 'button' && (el as HTMLButtonElement).disabled) {
      item.disabled = true;
    }

    return item;
  });

  return {
    generation,
    url: typeof window !== 'undefined' ? window.location.href : '',
    title: doc.title || '',
    viewport: {
      width: typeof window !== 'undefined' ? window.innerWidth : 0,
      height: typeof window !== 'undefined' ? window.innerHeight : 0,
      scrollY: typeof window !== 'undefined' ? window.scrollY : 0,
    },
    elements,
    truncated: state.truncated,
    textExcerpt: doc.body ? extractVisibleText(doc.body, maxTextChars) : '',
  };
}
