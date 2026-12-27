(() => {
  'use strict';

  const CDN_BASE = 'https://cdn.jsdelivr.net/gh/AmatsuZero/VoiceInput-assets@main';

  const VIDEOS = {
    website: {
      aspect: 'landscape',
      ratio: '1080p · 16:9',
      duration: '73 秒',
      size: 'macOS & Windows',
      title: '官网跨平台完整宣传片',
      desc: '采用中性跨平台视觉（支持 macOS 与 Windows），系统展示一键唤起全局听写、口语自动去口癖润色、支持所有主流浏览器的本地 Agent 控页与高风险逐次确认、多人会议实时声纹分离、粤语及多地方言精准转写与 100% 离线隐私闭环。',
      src: `${CDN_BASE}/videos/VoiceInput_Website_Promo_16x9_zh.mp4`,
      poster: `${CDN_BASE}/posters/poster_website_16x9.jpg`,
      highlights: [
        '双平台热键 ⌥ Space / Ctrl + Win 毫秒级唤起',
        '真实语音演示口语去口癖与书面整理落位',
        '所有主流浏览器语音控页 + 6 道安全门禁逐次确认',
        '端侧声纹分离（说话人 A/B）与粤语转标准书面中文',
      ],
    },
    macos: {
      aspect: 'landscape',
      ratio: '1080p · 16:9',
      duration: '29 秒',
      size: '纯 macOS + Safari',
      title: 'Mac App Store 预览片（纯 macOS 合规版）',
      desc: '严格控制在苹果 App Store 30 秒审核上限内，采用纯 macOS 菜单栏与窗口视觉，展示 Option + Space 快捷听写、纯 Safari 扩展本地语音控页与 0 Bytes 云端上传隐私架构。',
      src: `${CDN_BASE}/videos/VoiceInput_AppStore_Preview_16x9_zh.mp4`,
      poster: `${CDN_BASE}/posters/poster_macos_16x9.jpg`,
      highlights: [
        '纯 macOS 窗口与菜单栏视觉，严格满足 App Store 审核规范',
        '默认热键 ⌥ Space 全局唤起，口语直出书面文案',
        '纯 Safari 扩展语音控页 + 高风险操作逐次人工确认',
        '原生轻盈客户端，断网同样极速稳定运行',
      ],
    },
    windows: {
      aspect: 'landscape',
      ratio: '1080p · 16:9',
      duration: '31 秒',
      size: 'Windows 11 原生',
      title: 'Windows 11 原生视觉预览片',
      desc: '专为 Windows 与 Microsoft Store 打造的独立预览片，采用 Windows 11 居中任务栏与原生窗口控件，参考主流竞品避开 Win + H / Alt + Space 冲突，默认展示 Ctrl + Win 热键（可自定义）及全主流浏览器控页能力。',
      src: `${CDN_BASE}/videos/VoiceInput_Windows_Preview_16x9_zh.mp4`,
      poster: `${CDN_BASE}/posters/poster_windows_16x9.jpg`,
      highlights: [
        'Windows 11 居中底部任务栏、托盘状态与 ─ □ ✕ 窗口控件',
        '无冲突默认热键 Ctrl + Win（支持自由自定义）',
        '支持 Chrome / Edge 等所有主流浏览器语音控页',
        '本机端侧离线闭环，企业内网与断网办公无压力',
      ],
    },
    vertical: {
      aspect: 'portrait',
      ratio: '1080p · 9:16',
      duration: '47 秒',
      size: '移动端竖屏',
      title: '抖音 / 短视频竖屏信息流投放版',
      desc: '原生 9:16 竖屏重排并严守短视频右侧互动按钮与底部文案安全区，开场 3 秒强钩子直击跨平台打字慢痛点，高密度浓缩双平台离线输入、全主流浏览器语音控页、多地方言与说话人区分。',
      src: `${CDN_BASE}/videos/VoiceInput_Vertical_Ad_9x16_zh.mp4`,
      poster: `${CDN_BASE}/posters/poster_vertical_9x16.jpg`,
      highlights: [
        '严守抖音 / TikTok 右侧互动区与底部文案安全边距',
        '开场 3 秒直击「Mac 和 Windows 都能用的本地语音助手」',
        '快节奏串联听写润色、主流浏览器控页与高风险拦截',
        '实景展示粤语转标准中文与多人会议声纹标记',
      ],
    },
  };

  const BENCHMARKS = {
    latency: {
      src: `${CDN_BASE}/screenshots/08-benchmark-latency-throughput.png`,
      title: 'VoiceInput 核心管线微秒级延迟实测（Release -O）',
      caption:
        '核心自研管线全环节 P95 延迟均低于 0.15 ms：中英混排后处理 P50 = 0.026 ms（32,798 条/秒），本地 0600 MCP 往返 P50 = 0.066 ms（15,775 req/s）。',
    },
    memory: {
      src: `${CDN_BASE}/screenshots/09-benchmark-memory-stability.png`,
      title: '50 轮连续听写与内存高压稳定性及 Electron 内存对比',
      caption:
        '原生 UI 进程实测常驻 69.8 MB（较常见 Electron 客户端降低约 78%）；50 轮压测并注入 .critical 高压后自动卸载 MLX 权重，零丢包且净增量仅 +0.33 MB。',
    },
    xctest: {
      src: `${CDN_BASE}/screenshots/10-benchmark-xcode-xctest-summary.png`,
      title: 'Xcode XCTest 性能基准验收总览（Clock / CPU / Memory）',
      caption:
        '通过官方 XCTClockMetric / XCTCPUMetric / XCTMemoryMetric 在 Release (-O) 模式下实跑 5 轮采集，涵盖纯 C 降噪、后处理、SQLite WAL、脱敏日志与 Unix Socket MCP。',
    },
  };

  const HOTKEYS = {
    macos: {
      kbd: '⌥ Space',
      desc: '在 Mac 任意输入框按住说话，松开即完成润色落位（支持自定义）',
    },
    windows: {
      kbd: 'Ctrl + Win',
      desc: '避开系统 Win + H 与 Alt + Space 冲突，在 Windows 任意软件开口输入（支持自定义）',
    },
  };

  // Toast helper
  const toastEl = document.getElementById('toast');
  let toastTimer = null;
  function showToast(message) {
    if (!toastEl) return;
    toastEl.textContent = message;
    toastEl.hidden = false;
    window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(() => {
      toastEl.hidden = true;
    }, 2400);
  }

  async function copyText(text, successMsg) {
    try {
      await navigator.clipboard.writeText(text);
      showToast(successMsg);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
      showToast(successMsg);
    }
  }

  // 1. Hero Hotkey Switcher
  const hotkeyBtns = document.querySelectorAll('.hotkey-os-btn');
  const hotkeyKbd = document.getElementById('hotkey-kbd');
  const hotkeyDesc = document.getElementById('hotkey-desc');
  hotkeyBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const os = btn.getAttribute('data-os');
      const cfg = HOTKEYS[os];
      if (!cfg) return;
      hotkeyBtns.forEach((b) => b.classList.toggle('is-active', b === btn));
      if (hotkeyKbd) hotkeyKbd.textContent = cfg.kbd;
      if (hotkeyDesc) hotkeyDesc.textContent = cfg.desc;
    });
  });

  // 2. 4-Video Cinema Switcher
  const cinemaShell = document.getElementById('cinema-shell');
  const mainVideo = document.getElementById('main-video');
  const mainVideoSource = document.getElementById('main-video-source');
  const playOverlay = document.getElementById('play-overlay');
  const videoTabs = document.querySelectorAll('.video-tab');
  const specRatio = document.getElementById('video-spec-ratio');
  const specDuration = document.getElementById('video-spec-duration');
  const specSize = document.getElementById('video-spec-size');
  const infoTitle = document.getElementById('video-info-title');
  const infoDesc = document.getElementById('video-info-desc');
  const highlightsList = document.getElementById('video-highlights');
  const playToggleBtn = document.getElementById('video-play-btn');
  const playToggleLabel = playToggleBtn ? playToggleBtn.querySelector('span') : null;

  function syncPlayButtonState() {
    if (!playToggleLabel || !mainVideo) return;
    playToggleLabel.textContent = mainVideo.paused ? '立即播放演示' : '暂停演示';
  }

  function selectVideo(key, autoplay = false) {
    const item = VIDEOS[key];
    if (!item || !mainVideo || !mainVideoSource) return;

    videoTabs.forEach((tab) => {
      const active = tab.getAttribute('data-video') === key;
      tab.classList.toggle('is-active', active);
      tab.setAttribute('aria-selected', String(active));
    });

    if (cinemaShell) cinemaShell.setAttribute('data-aspect', item.aspect);
    if (specRatio) specRatio.textContent = item.ratio;
    if (specDuration) specDuration.textContent = item.duration;
    if (specSize) specSize.textContent = item.size;
    if (infoTitle) infoTitle.textContent = item.title;
    if (infoDesc) infoDesc.textContent = item.desc;

    if (highlightsList) {
      highlightsList.innerHTML = '';
      item.highlights.forEach((h) => {
        const li = document.createElement('li');
        li.textContent = h;
        highlightsList.appendChild(li);
      });
    }

    mainVideo.pause();
    mainVideo.setAttribute('poster', item.poster);
    mainVideoSource.setAttribute('src', item.src);
    mainVideo.load();

    if (playOverlay) playOverlay.classList.remove('is-hidden');
    syncPlayButtonState();
    if (autoplay) {
      mainVideo.play().catch(() => {});
    }
  }

  videoTabs.forEach((tab) => {
    tab.addEventListener('click', () => {
      const key = tab.getAttribute('data-video');
      if (key) selectVideo(key, false);
    });
  });

  if (playOverlay && mainVideo) {
    playOverlay.addEventListener('click', () => {
      mainVideo.play().catch(() => {});
    });
    mainVideo.addEventListener('play', () => {
      playOverlay.classList.add('is-hidden');
      syncPlayButtonState();
    });
    mainVideo.addEventListener('pause', () => {
      syncPlayButtonState();
    });
    mainVideo.addEventListener('ended', () => {
      playOverlay.classList.remove('is-hidden');
      syncPlayButtonState();
    });
  }

  if (playToggleBtn && mainVideo) {
    playToggleBtn.addEventListener('click', () => {
      if (mainVideo.paused) {
        mainVideo.play().catch(() => {});
      } else {
        mainVideo.pause();
      }
    });
  }

  // 3. Screenshot Gallery Filter + Lightbox
  const filterBtns = document.querySelectorAll('.filter-btn');
  const galleryCards = document.querySelectorAll('.gallery-card');

  filterBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const filter = btn.getAttribute('data-filter');
      filterBtns.forEach((b) => b.classList.toggle('is-active', b === btn));
      galleryCards.forEach((card) => {
        const cat = card.getAttribute('data-category');
        card.hidden = filter !== 'all' && cat !== filter;
      });
    });
  });

  const lightbox = document.getElementById('lightbox');
  const lightboxBackdrop = document.getElementById('lightbox-backdrop');
  const lightboxClose = document.getElementById('lightbox-close');
  const lightboxPrev = document.getElementById('lightbox-prev');
  const lightboxNext = document.getElementById('lightbox-next');
  const lightboxImg = document.getElementById('lightbox-img');
  const lightboxTitle = document.getElementById('lightbox-title');
  const lightboxDesc = document.getElementById('lightbox-desc');

  let lightboxItems = [];
  let lightboxIndex = 0;

  function renderLightbox() {
    const item = lightboxItems[lightboxIndex];
    if (!item || !lightboxImg) return;
    lightboxImg.src = item.src;
    lightboxImg.alt = item.title;
    if (lightboxTitle) lightboxTitle.textContent = item.title;
    if (lightboxDesc) lightboxDesc.textContent = item.desc;
    const single = lightboxItems.length <= 1;
    if (lightboxPrev) lightboxPrev.hidden = single;
    if (lightboxNext) lightboxNext.hidden = single;
  }

  function openLightbox(items, index) {
    if (!lightbox) return;
    lightboxItems = items;
    lightboxIndex = index;
    renderLightbox();
    lightbox.hidden = false;
    document.body.style.overflow = 'hidden';
  }

  function closeLightbox() {
    if (!lightbox) return;
    lightbox.hidden = true;
    document.body.style.overflow = '';
  }

  const galleryTriggers = Array.from(document.querySelectorAll('.gallery-trigger'));
  galleryTriggers.forEach((trigger) => {
    trigger.addEventListener('click', () => {
      const visibleTriggers = galleryTriggers.filter((t) => {
        const card = t.closest('.gallery-card');
        return !card || !card.hidden;
      });
      const items = visibleTriggers.map((t) => ({
        src: t.getAttribute('data-src') || '',
        title: t.getAttribute('data-title') || '',
        desc: t.getAttribute('data-desc') || '',
      }));
      const idx = Math.max(0, visibleTriggers.indexOf(trigger));
      openLightbox(items, idx);
    });
  });

  if (lightboxBackdrop) lightboxBackdrop.addEventListener('click', closeLightbox);
  if (lightboxClose) lightboxClose.addEventListener('click', closeLightbox);
  if (lightboxPrev) {
    lightboxPrev.addEventListener('click', () => {
      lightboxIndex = (lightboxIndex - 1 + lightboxItems.length) % lightboxItems.length;
      renderLightbox();
    });
  }
  if (lightboxNext) {
    lightboxNext.addEventListener('click', () => {
      lightboxIndex = (lightboxIndex + 1) % lightboxItems.length;
      renderLightbox();
    });
  }

  document.addEventListener('keydown', (e) => {
    if (!lightbox || lightbox.hidden) return;
    if (e.key === 'Escape') closeLightbox();
    if (e.key === 'ArrowLeft' && lightboxItems.length > 1) {
      lightboxIndex = (lightboxIndex - 1 + lightboxItems.length) % lightboxItems.length;
      renderLightbox();
    }
    if (e.key === 'ArrowRight' && lightboxItems.length > 1) {
      lightboxIndex = (lightboxIndex + 1) % lightboxItems.length;
      renderLightbox();
    }
  });

  // 4. Benchmark Chart Switcher + Zoom
  const benchTabs = document.querySelectorAll('.bench-tab');
  const benchImg = document.getElementById('bench-img');
  const benchCaption = document.getElementById('bench-caption');
  const benchZoomTrigger = document.getElementById('bench-zoom-trigger');
  let currentBenchKey = 'latency';

  benchTabs.forEach((tab) => {
    tab.addEventListener('click', () => {
      const key = tab.getAttribute('data-bench');
      const item = BENCHMARKS[key];
      if (!item) return;
      currentBenchKey = key;
      benchTabs.forEach((t) => t.classList.toggle('is-active', t === tab));
      if (benchImg) {
        benchImg.src = item.src;
        benchImg.alt = item.title;
      }
      if (benchCaption) benchCaption.textContent = item.caption;
    });
  });

  if (benchZoomTrigger) {
    benchZoomTrigger.addEventListener('click', () => {
      const keys = Object.keys(BENCHMARKS);
      const items = keys.map((k) => ({
        src: BENCHMARKS[k].src,
        title: BENCHMARKS[k].title,
        desc: BENCHMARKS[k].caption,
      }));
      openLightbox(items, Math.max(0, keys.indexOf(currentBenchKey)));
    });
  }

  // 5. Copy Benchmark Repro Command
  const copyBenchBtn = document.getElementById('copy-bench-cmd');
  const benchCmdEl = document.getElementById('bench-cmd');
  if (copyBenchBtn && benchCmdEl) {
    copyBenchBtn.addEventListener('click', () => {
      copyText(benchCmdEl.textContent || '', '已复制 Xcode Release 性能基准复现命令');
    });
  }

  // 6. Scroll Reveal Observer
  const revealEls = document.querySelectorAll('.reveal');
  if ('IntersectionObserver' in window) {
    const observer = new IntersectionObserver(
      (entries) => {
        entries.forEach((entry) => {
          if (entry.isIntersecting) {
            entry.target.classList.add('is-visible');
            observer.unobserve(entry.target);
          }
        });
      },
      { threshold: 0.12 }
    );
    revealEls.forEach((el) => observer.observe(el));
  } else {
    revealEls.forEach((el) => el.classList.add('is-visible'));
  }
})();
