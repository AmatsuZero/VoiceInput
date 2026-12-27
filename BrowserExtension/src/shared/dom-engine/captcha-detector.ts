export interface CaptchaDetectionResult {
  detected: boolean;
  reason?: string;
  domain?: string;
}

const CAPTCHA_IFRAME_PATTERNS = [
  'recaptcha',
  'hcaptcha',
  'challenges.cloudflare.com',
  'turnstile',
  'geetest',
  'captcha',
  'verify.snssdk',
  'verifycenter',
  'turing.captcha',
];

const CAPTCHA_TEXT_PATTERNS = [
  '请完成安全验证',
  '拖动下方滑块',
  '向右滑动完成验证',
  '请按顺序点击',
  '人机验证',
  '安全验证',
  '扫码登录',
  'verify you are human',
  'complete the security check',
];

function isElementVisible(el: Element): boolean {
  const htmlEl = el as HTMLElement;
  if (htmlEl.closest('[data-voiceinput-ext="true"]')) return false;
  if (htmlEl.hidden) return false;
  const style = window.getComputedStyle(htmlEl);
  if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') {
    return false;
  }
  return true;
}

export function detectCaptchaOrLoginWall(doc: Document = document): CaptchaDetectionResult {
  const domain = typeof window !== 'undefined' ? window.location.hostname : undefined;

  // 1. Check visible CAPTCHA iframes
  const iframes = doc.querySelectorAll('iframe[src]');
  for (const iframe of iframes) {
    const src = (iframe.getAttribute('src') || '').toLowerCase();
    if (CAPTCHA_IFRAME_PATTERNS.some((p) => src.includes(p)) && isElementVisible(iframe)) {
      return {
        detected: true,
        reason: '检测到页面弹出人机验证码 / 安全校验框架，请亲自完成后再点击继续。',
        domain,
      };
    }
  }

  // 2. Check visible high-priority verification dialogs / overlays
  const modals = doc.querySelectorAll(
    '[role="dialog"], [aria-modal="true"], [class*="captcha" i], [id*="captcha" i], [class*="verify" i], [class*="geetest" i]',
  );
  for (const modal of modals) {
    if (!isElementVisible(modal)) continue;
    const text = (modal.textContent || '').trim().toLowerCase();
    if (!text) continue;
    const hit = CAPTCHA_TEXT_PATTERNS.find((p) => text.includes(p.toLowerCase()));
    if (hit) {
      return {
        detected: true,
        reason: `检测到页面弹出安全验证 / 登录弹窗（${hit}），已暂停等待你亲自接管。`,
        domain,
      };
    }
  }

  return { detected: false };
}
