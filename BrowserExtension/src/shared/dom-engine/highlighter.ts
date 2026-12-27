const HIGHLIGHT_ATTR = 'data-voiceinput-highlight';

export function highlightElement(el: HTMLElement, durationMs = 900): void {
  if (typeof document === 'undefined' || !el.isConnected) return;
  try {
    const rect = el.getBoundingClientRect();
    if (rect.width === 0 && rect.height === 0) return;

    const ring = document.createElement('div');
    ring.setAttribute(HIGHLIGHT_ATTR, 'true');
    ring.setAttribute('data-voiceinput-ext', 'true');
    ring.style.position = 'fixed';
    ring.style.left = `${Math.max(0, rect.left - 3)}px`;
    ring.style.top = `${Math.max(0, rect.top - 3)}px`;
    ring.style.width = `${rect.width + 6}px`;
    ring.style.height = `${rect.height + 6}px`;
    ring.style.border = '2px solid #2563eb';
    ring.style.borderRadius = '6px';
    ring.style.backgroundColor = 'rgba(37, 99, 235, 0.12)';
    ring.style.pointerEvents = 'none';
    ring.style.zIndex = '2147483646';
    ring.style.transition = 'opacity 250ms ease';
    document.documentElement.appendChild(ring);

    window.setTimeout(() => {
      ring.style.opacity = '0';
      window.setTimeout(() => ring.remove(), 260);
    }, durationMs);
  } catch {
    // Non-fatal in headless/test DOM environments
  }
}
