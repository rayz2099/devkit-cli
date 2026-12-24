// 飞书文档风格 Markdown 目录：解析标题层级、唯一 ID、ScrollSpy、收起态微缩指示条与偏好持久化。
(function () {
  const TOC_OPEN_KEY = "code-ws.serve.tocOpen.v1";
  const TOC_W_KEY = "code-ws.serve.tocW.v1";
  const TOC_W_MIN = 200;
  const TOC_W_DEFAULT = 280;
  const TOC_W_MAX = 560;
  const TOC_W_MAX_RATIO = 0.45;
  const NARROW_MEDIA = "(max-width: 1100px)";
  const SCROLL_OFFSET = 20;
  const SPY_THRESHOLD = 52;
  const CLICK_LOCK_MS = 480;
  const MAX_FAB_BARS = 6;

  const panel = document.getElementById("toc-panel");
  const resizer = document.getElementById("toc-resizer");
  const listEl = document.getElementById("toc-list");
  const countEl = document.getElementById("toc-count");
  const closeBtn = document.getElementById("toc-close");
  const fabBtn = document.getElementById("toc-fab");
  const backdrop = document.getElementById("toc-backdrop");
  const mainEl = document.querySelector(".main");

  if (!panel || !listEl || !closeBtn || !fabBtn || !backdrop || !mainEl) {
    return;
  }

  const narrowMq = window.matchMedia(NARROW_MEDIA);

  const tocState = {
    items: [],
    activeId: "",
    desktopOpen: loadOpenPref(),
    mobileOpen: false,
    rafId: 0,
    clickLockUntil: 0,
    fabIndices: [],
  };

  // 从 localStorage 读取桌面端展开偏好，未设置时默认展开。
  function loadOpenPref() {
    try {
      const raw = localStorage.getItem(TOC_OPEN_KEY);
      if (raw === "0" || raw === "false") return false;
      return true;
    } catch {
      return true;
    }
  }

  function saveOpenPref(open) {
    try {
      localStorage.setItem(TOC_OPEN_KEY, open ? "1" : "0");
    } catch {}
  }

  // 限制目录宽度上限，同时为中间正文保留最小阅读宽度，避免双向拖拽挤压正文。
  function maxTocW(viewW) {
    const sidebarRaw = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--sidebarW"));
    const sidebarW = Number.isFinite(sidebarRaw) ? sidebarRaw : 280;
    const avail = Math.floor(viewW - sidebarW - 320);
    return Math.max(TOC_W_MIN, Math.min(TOC_W_MAX, Math.floor(viewW * TOC_W_MAX_RATIO), avail));
  }

  function clampTocW(px, viewW) {
    return Math.min(maxTocW(viewW), Math.max(TOC_W_MIN, Math.round(px)));
  }

  function applyTocW(px) {
    const w = clampTocW(px, window.innerWidth);
    document.documentElement.style.setProperty("--tocW", w + "px");
    if (resizer) {
      resizer.setAttribute("aria-valuenow", String(w));
      resizer.setAttribute("aria-valuemin", String(TOC_W_MIN));
      resizer.setAttribute("aria-valuemax", String(maxTocW(window.innerWidth)));
    }
    return w;
  }

  function readTocW() {
    const raw = getComputedStyle(document.documentElement).getPropertyValue("--tocW");
    const n = parseFloat(raw);
    return Number.isFinite(n) ? n : TOC_W_DEFAULT;
  }

  function loadTocW() {
    try {
      const raw = localStorage.getItem(TOC_W_KEY);
      if (raw == null) {
        applyTocW(TOC_W_DEFAULT);
        return;
      }
      const n = Number(raw);
      applyTocW(Number.isFinite(n) ? n : TOC_W_DEFAULT);
    } catch {
      applyTocW(TOC_W_DEFAULT);
    }
  }

  function saveTocW(px) {
    try {
      localStorage.setItem(TOC_W_KEY, String(px));
    } catch {}
  }

  // 绑定左边界拖拽与键盘微调，复用左侧文件树的手柄交互模型。
  function bindTocResize() {
    if (!resizer) return;
    let startX = 0;
    let startW = 0;

    function onMove(e) {
      applyTocW(startW + (startX - e.clientX));
    }

    function onUp(e) {
      document.body.classList.remove("toc-resizing");
      resizer.releasePointerCapture(e.pointerId);
      resizer.removeEventListener("pointermove", onMove);
      resizer.removeEventListener("pointerup", onUp);
      resizer.removeEventListener("pointercancel", onUp);
      saveTocW(applyTocW(startW + (startX - e.clientX)));
    }

    resizer.addEventListener("pointerdown", (e) => {
      if (e.button !== 0 || isNarrow()) return;
      e.preventDefault();
      startX = e.clientX;
      startW = readTocW();
      document.body.classList.add("toc-resizing");
      resizer.setPointerCapture(e.pointerId);
      resizer.addEventListener("pointermove", onMove);
      resizer.addEventListener("pointerup", onUp);
      resizer.addEventListener("pointercancel", onUp);
    });

    resizer.addEventListener("dblclick", () => {
      if (isNarrow()) return;
      saveTocW(applyTocW(TOC_W_DEFAULT));
    });

    resizer.addEventListener("keydown", (e) => {
      if (isNarrow()) return;
      const step = e.shiftKey ? 48 : 16;
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        saveTocW(applyTocW(readTocW() + step));
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        saveTocW(applyTocW(readTocW() - step));
      } else if (e.key === "Home") {
        e.preventDefault();
        saveTocW(applyTocW(TOC_W_MIN));
      } else if (e.key === "End") {
        e.preventDefault();
        saveTocW(applyTocW(maxTocW(window.innerWidth)));
      }
    });
  }

  // 生成稳定且兼容 CJK 的标题锚点 ID，避免与页面已有 DOM ID 或重复标题冲突。
  function slugifyHeading(text) {
    const cleaned = String(text || "")
      .trim()
      .toLowerCase()
      .replace(/[^\p{L}\p{N}\s-]/gu, "")
      .replace(/\s+/g, "-")
      .replace(/-+/g, "-")
      .replace(/^-|-$/g, "");
    return cleaned || "section";
  }

  function allocateHeadingId(base, seen, articleEl) {
    let candidate = base;
    let seq = 2;
    while (seen.has(candidate) || hasExternalId(candidate, articleEl)) {
      candidate = base + "-" + seq;
      seq += 1;
    }
    seen.add(candidate);
    return candidate;
  }

  // 避免标题 ID 与页面固定容器 ID（如 content/tree/toc-panel）冲突。
  function hasExternalId(id, articleEl) {
    const existing = document.getElementById(id);
    return Boolean(existing && !articleEl.contains(existing));
  }

  function isNarrow() {
    return narrowMq.matches;
  }

  function isOpen() {
    return isNarrow() ? tocState.mobileOpen : tocState.desktopOpen;
  }

  function applyVisibility() {
    const hasItems = tocState.items.length > 0;
    if (!hasItems) {
      panel.hidden = true;
      fabBtn.hidden = true;
      backdrop.hidden = true;
      fabBtn.setAttribute("aria-expanded", "false");
      return;
    }
    const open = isOpen();
    panel.hidden = !open;
    fabBtn.hidden = open;
    backdrop.hidden = !(open && isNarrow());
    fabBtn.setAttribute("aria-expanded", open ? "true" : "false");
    closeBtn.setAttribute("aria-expanded", open ? "true" : "false");
  }

  function setOpen(nextOpen) {
    if (isNarrow()) {
      tocState.mobileOpen = Boolean(nextOpen);
    } else {
      tocState.desktopOpen = Boolean(nextOpen);
      saveOpenPref(tocState.desktopOpen);
    }
    applyVisibility();
    if (nextOpen && tocState.activeId) {
      ensureActiveVisible(false);
    }
  }

  // 根据文档标题采样生成收起态微缩条，模拟飞书文档右侧大纲缩略指示器。
  function renderFabBars() {
    const total = tocState.items.length;
    if (!total) {
      fabBtn.innerHTML = "";
      tocState.fabIndices = [];
      return;
    }
    const barCount = Math.min(total, MAX_FAB_BARS);
    const indices = [];
    for (let i = 0; i < barCount; i += 1) {
      const idx = barCount === 1 ? 0 : Math.round((i * (total - 1)) / (barCount - 1));
      indices.push(idx);
    }
    tocState.fabIndices = indices;

    const frag = document.createDocumentFragment();
    indices.forEach((itemIdx, barIdx) => {
      const item = tocState.items[itemIdx];
      const bar = document.createElement("span");
      bar.className = "toc-fab-bar";
      bar.dataset.barIdx = String(barIdx);
      const width = Math.max(8, 18 - Math.min(item.depth, 3) * 3);
      bar.style.width = width + "px";
      frag.appendChild(bar);
    });
    fabBtn.innerHTML = "";
    fabBtn.appendChild(frag);
  }

  function paintActive(id, smoothTocScroll) {
    if (!id || tocState.activeId === id) return;
    tocState.activeId = id;

    let activeIdx = -1;
    const buttons = listEl.querySelectorAll(".toc-item");
    buttons.forEach((btn, idx) => {
      const matched = btn.dataset.tocId === id;
      btn.classList.toggle("active", matched);
      if (matched) {
        btn.setAttribute("aria-current", "location");
        activeIdx = idx;
      } else {
        btn.removeAttribute("aria-current");
      }
    });

    if (activeIdx >= 0 && tocState.fabIndices.length > 0) {
      let nearestBar = 0;
      let minDist = Infinity;
      tocState.fabIndices.forEach((itemIdx, barIdx) => {
        const dist = Math.abs(itemIdx - activeIdx);
        if (dist < minDist) {
          minDist = dist;
          nearestBar = barIdx;
        }
      });
      fabBtn.querySelectorAll(".toc-fab-bar").forEach((bar, barIdx) => {
        bar.classList.toggle("active", barIdx === nearestBar);
      });
    }

    if (isOpen()) {
      ensureActiveVisible(smoothTocScroll !== false);
    }
  }

  // 直接调整目录容器 scrollTop 而非 scrollIntoView，避免连带滚动外层正文容器。
  function ensureActiveVisible(smooth) {
    const activeBtn = listEl.querySelector(".toc-item.active");
    if (!activeBtn) return;
    const listRect = listEl.getBoundingClientRect();
    const btnRect = activeBtn.getBoundingClientRect();
    const pad = 24;
    if (btnRect.top < listRect.top + pad) {
      const target = listEl.scrollTop + (btnRect.top - listRect.top) - pad;
      listEl.scrollTo({ top: Math.max(0, target), behavior: smooth ? "smooth" : "auto" });
    } else if (btnRect.bottom > listRect.bottom - pad) {
      const target = listEl.scrollTop + (btnRect.bottom - listRect.bottom) + pad;
      listEl.scrollTo({ top: Math.max(0, target), behavior: smooth ? "smooth" : "auto" });
    }
  }

  function scrollToHeading(id, opts) {
    const item = tocState.items.find((x) => x.id === id);
    if (!item || !item.el) return false;
    const smooth = !opts || opts.smooth !== false;
    const mainRect = mainEl.getBoundingClientRect();
    const elRect = item.el.getBoundingClientRect();
    const targetTop = mainEl.scrollTop + (elRect.top - mainRect.top) - SCROLL_OFFSET;

    tocState.clickLockUntil = performance.now() + CLICK_LOCK_MS;
    paintActive(id, true);
    mainEl.scrollTo({ top: Math.max(0, targetTop), behavior: smooth ? "smooth" : "auto" });

    if (!opts || opts.updateHash !== false) {
      const nextHash = "#" + encodeURIComponent(id);
      if (location.hash !== nextHash) {
        history.replaceState(null, "", location.pathname + location.search + nextHash);
      }
    }
    if (isNarrow() && tocState.mobileOpen) {
      setOpen(false);
    }
    return true;
  }

  function updateScrollSpy() {
    tocState.rafId = 0;
    if (!tocState.items.length) return;
    if (performance.now() < tocState.clickLockUntil) return;

    const mainRect = mainEl.getBoundingClientRect();
    const atBottom = mainEl.scrollHeight > mainEl.clientHeight + 4
      && mainEl.scrollTop + mainEl.clientHeight >= mainEl.scrollHeight - 4;
    if (atBottom) {
      paintActive(tocState.items[tocState.items.length - 1].id, true);
      return;
    }

    let current = tocState.items[0].id;
    for (let i = 0; i < tocState.items.length; i += 1) {
      const item = tocState.items[i];
      const top = item.el.getBoundingClientRect().top - mainRect.top;
      if (top <= SPY_THRESHOLD) {
        current = item.id;
      } else {
        break;
      }
    }
    paintActive(current, true);
  }

  function scheduleScrollSpy() {
    if (!tocState.items.length || tocState.rafId) return;
    tocState.rafId = requestAnimationFrame(updateScrollSpy);
  }

  function clear() {
    if (tocState.rafId) {
      cancelAnimationFrame(tocState.rafId);
      tocState.rafId = 0;
    }
    tocState.items = [];
    tocState.activeId = "";
    tocState.mobileOpen = false;
    tocState.fabIndices = [];
    listEl.innerHTML = "";
    fabBtn.innerHTML = "";
    if (countEl) countEl.textContent = "0";
    applyVisibility();
  }

  function sync(articleEl, opts) {
    clear();
    if (!articleEl) return;

    const nodes = Array.from(articleEl.querySelectorAll("h1, h2, h3, h4, h5, h6"));
    if (!nodes.length) return;

    let minLevel = 6;
    const rawItems = nodes.map((el) => {
      const level = Number(el.tagName.slice(1)) || 1;
      if (level < minLevel) minLevel = level;
      return { el, level, text: (el.textContent || "").trim() };
    }).filter((item) => item.text.length > 0);

    if (!rawItems.length) return;

    const seen = new Set();
    const items = rawItems.map((item) => {
      const base = slugifyHeading(item.text);
      const id = allocateHeadingId(base, seen, articleEl);
      item.el.id = id;
      return {
        id,
        el: item.el,
        level: item.level,
        depth: Math.min(5, Math.max(0, item.level - minLevel)),
        text: item.text,
      };
    });

    tocState.items = items;
    if (countEl) countEl.textContent = String(items.length);

    const inner = document.createElement("div");
    inner.className = "toc-list-inner";
    items.forEach((item) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "toc-item";
      btn.dataset.tocId = item.id;
      btn.dataset.depth = String(item.depth);
      btn.style.setProperty("--toc-depth", String(item.depth));
      btn.textContent = item.text;
      btn.title = item.text;
      inner.appendChild(btn);
    });
    listEl.innerHTML = "";
    listEl.appendChild(inner);

    renderFabBars();
    applyVisibility();

    // 首次加载带有效标题 hash 时自动平滑定位；热重载保滚动时仅刷新高亮。
    const preserveScroll = Boolean(opts && opts.preserveScroll);
    const hashId = decodeHash(location.hash);
    if (!preserveScroll && hashId && items.some((x) => x.id === hashId)) {
      requestAnimationFrame(() => scrollToHeading(hashId, { smooth: false, updateHash: false }));
    } else {
      requestAnimationFrame(() => updateScrollSpy());
    }
  }

  function decodeHash(hash) {
    if (!hash || !hash.startsWith("#")) return "";
    const raw = hash.slice(1);
    if (!raw) return "";
    try {
      return decodeURIComponent(raw);
    } catch {
      return raw;
    }
  }

  function scrollToHash(hash) {
    const id = decodeHash(hash);
    if (!id) return false;
    return scrollToHeading(id, { smooth: true, updateHash: true });
  }

  function handleEscape() {
    if (isNarrow() && tocState.mobileOpen) {
      setOpen(false);
      return true;
    }
    return false;
  }

  listEl.addEventListener("click", (e) => {
    const btn = e.target.closest(".toc-item");
    if (!btn) return;
    const id = btn.dataset.tocId || "";
    if (id) scrollToHeading(id, { smooth: true, updateHash: true });
  });

  closeBtn.addEventListener("click", () => setOpen(false));
  fabBtn.addEventListener("click", () => setOpen(true));
  backdrop.addEventListener("click", () => setOpen(false));
  mainEl.addEventListener("scroll", scheduleScrollSpy, { passive: true });
  window.addEventListener("resize", () => {
    applyTocW(readTocW());
    scheduleScrollSpy();
  }, { passive: true });
  window.addEventListener("hashchange", () => {
    if (!location.hash || /^#l\d/i.test(location.hash)) return;
    scrollToHash(location.hash);
  });

  loadTocW();
  bindTocResize();

  narrowMq.addEventListener("change", () => {
    tocState.mobileOpen = false;
    applyVisibility();
  });

  window.__cwToc = {
    sync,
    clear,
    refreshSpy: updateScrollSpy,
    scrollToHash,
    handleEscape,
    slugifyHeading,
  };
})();
