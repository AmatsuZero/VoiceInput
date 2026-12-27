import { describe, it, expect, beforeEach, vi } from 'vitest';
import { ActionExecutor } from '../../src/shared/dom-engine/action-executor';
import type { PageSnapshot } from '../../src/shared/dom-engine/snapshot';

describe('Unified DOM Execution Engine', () => {
  beforeEach(() => {
    document.body.innerHTML = '';
    document.title = '抖音搜索 - MrBeast';
  });

  it('builds interactive snapshot, masks password values, and skips extension Shadow DOM drawer', async () => {
    document.body.innerHTML = `
      <main>
        <h1>MrBeast 热门视频</h1>
        <input id="q" type="text" placeholder="搜索视频" value="MrBeast" />
        <input id="pwd" type="password" value="supersecret123" />
        <button id="search-btn">搜索</button>
        <a id="top-video" href="https://www.douyin.com/video/123">播放量最高视频 9800万</a>
        <div data-voiceinput-ext="true">
          <button>不应该出现在快照中的插件按钮</button>
        </div>
      </main>
    `;

    const exec = new ActionExecutor();
    const res = await exec.execute('snapshot');
    expect(res.ok).toBe(true);
    const snap = res.payload as unknown as PageSnapshot;

    expect(snap.title).toBe('抖音搜索 - MrBeast');
    expect(snap.elements).toHaveLength(4);
    expect(snap.elements.some((e) => e.text?.includes('插件按钮'))).toBe(false);

    const pwdItem = snap.elements.find((e) => e.inputType === 'password');
    expect(pwdItem?.value).toBe('••••••');

    const linkItem = snap.elements.find((e) => e.tag === 'a');
    expect(linkItem?.href).toBe('https://www.douyin.com/video/123');
    expect(snap.textExcerpt).toContain('MrBeast 热门视频');
  });

  it('executes click, controlled input type, select_option, and returns STALE_REF after DOM removal', async () => {
    document.body.innerHTML = `
      <form id="f">
        <input id="search" type="text" placeholder="输入关键词" />
        <select id="sort">
          <option value="default">综合排序</option>
          <option value="most_liked">最多点赞</option>
        </select>
        <button id="go" type="button">筛选</button>
      </form>
    `;

    const onInput = vi.fn();
    const onChange = vi.fn();
    const onClick = vi.fn();

    const searchInput = document.getElementById('search') as HTMLInputElement;
    const sortSelect = document.getElementById('sort') as HTMLSelectElement;
    const goBtn = document.getElementById('go') as HTMLButtonElement;

    searchInput.addEventListener('input', onInput);
    sortSelect.addEventListener('change', onChange);
    goBtn.addEventListener('click', onClick);

    const exec = new ActionExecutor();
    const snapRes = await exec.execute('snapshot');
    const snap = snapRes.payload as unknown as PageSnapshot;

    const inputRef = snap.elements.find((e) => e.tag === 'input')!.ref;
    const selectRef = snap.elements.find((e) => e.tag === 'select')!.ref;
    const btnRef = snap.elements.find((e) => e.tag === 'button')!.ref;

    const typeRes = await exec.execute('type', { ref: inputRef, text: 'MrBeast', clear: true });
    expect(typeRes.ok).toBe(true);
    expect(searchInput.value).toBe('MrBeast');
    expect(onInput).toHaveBeenCalledTimes(1);

    const selectRes = await exec.execute('select_option', { ref: selectRef, label: '最多点赞' });
    expect(selectRes.ok).toBe(true);
    expect(sortSelect.value).toBe('most_liked');
    expect(onChange).toHaveBeenCalledTimes(1);

    const clickRes = await exec.execute('click', { ref: btnRef });
    expect(clickRes.ok).toBe(true);
    expect(onClick).toHaveBeenCalledTimes(1);

    // Detach button -> next click must return STALE_REF
    goBtn.remove();
    const staleRes = await exec.execute('click', { ref: btnRef });
    expect(staleRes.ok).toBe(false);
    expect(staleRes.errorCode).toBe('STALE_REF');
  });

  it('detects visible CAPTCHA / slider modal and pauses with TAKEOVER_REQUIRED', async () => {
    document.body.innerHTML = `
      <div role="dialog" class="verify-modal">
        <p>请完成安全验证：拖动下方滑块拼图</p>
      </div>
      <button>继续</button>
    `;

    const exec = new ActionExecutor();
    const res = await exec.execute('snapshot');
    expect(res.ok).toBe(false);
    expect(res.errorCode).toBe('TAKEOVER_REQUIRED');
    expect(res.captchaDetected?.reason).toContain('安全验证');
  });

  it('waits for dynamically added content via wait_for and extracts text via extract_text', async () => {
    document.body.innerHTML = `<div id="feed">加载中…</div>`;
    const exec = new ActionExecutor();

    setTimeout(() => {
      const feed = document.getElementById('feed')!;
      feed.innerHTML = `<article class="video-card">MrBeast 挑战 100 天孤岛生存 - 2.4亿播放</article>`;
    }, 60);

    const waitRes = await exec.execute('wait_for', { text: '2.4亿播放', timeoutMs: 1000 });
    expect(waitRes.ok).toBe(true);

    const extractRes = await exec.execute('extract_text', { selector: '.video-card' });
    expect(extractRes.ok).toBe(true);
    expect(String(extractRes.payload?.text)).toContain('2.4亿播放');
  });
});
