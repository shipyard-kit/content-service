// Immersive PDF reader for /ebooks/reader/?book=<slug> (zh) and /ebooks/en/reader/?book=<slug> (en).
// Renders with pdf.js (vendored under /ebooks/assets/pdfjs/). PDFs are served from the
// same-origin /ebooks/pdf/<slug>.pdf route (R2 -> Pages static -> Release ZIP stream at the edge).
// If pdf.js cannot initialise or render, falls back to the browser's native PDF viewer in an <iframe>.

const PDFJS_BASE = "/ebooks/assets/pdfjs/";
const MANIFEST_URL = "/ebooks/pdf/manifest.json";
const SLUG_RE = /^[a-z0-9][a-z0-9-]{0,80}$/;
const THEMES = ["light", "dark", "sepia"];
const ZOOM_STEPS = [0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4];

const lang = document.body.dataset.lang === "en" ? "en" : "zh";
const shelf = document.body.dataset.shelf || "/ebooks/";
const T = {
  zh: {
    loading: "正在加载 PDF…",
    loadingLib: "正在加载阅读器…",
    rendering: "正在渲染页面…",
    of: (a, b) => `已加载 ${a} / ${b}`,
    loaded: (a) => `已加载 ${a}`,
    large: "大文件首次打开需要一些时间，请稍候…",
    themes: { light: "浅色", dark: "深色", sepia: "护眼" },
    themeIcons: { light: "☀", dark: "☾", sepia: "◐" },
    noOutline: "此 PDF 没有内置目录。",
    outlineError: "目录读取失败。",
    missingBookTitle: "未指定电子书",
    missingBookBody: "请从电子书书架点击「在线阅读」进入 PDF 沉浸式阅读。",
    unknownBookTitle: "未找到这本电子书",
    unknownBookBody: (s) => `书架清单中没有 slug 为「${s}」的电子书。`,
    failTitle: "PDF 加载失败",
    failBody: "无法加载这本电子书的 PDF。你可以直接下载 PDF，或阅读网页章节版。",
    nativeNotice: "已切换到浏览器原生 PDF 阅读。",
    docTitle: (t) => `${t} · PDF 沉浸式阅读 | XWorkTech 电子书`,
  },
  en: {
    loading: "Loading PDF…",
    loadingLib: "Loading reader…",
    rendering: "Rendering page…",
    of: (a, b) => `Loaded ${a} / ${b}`,
    loaded: (a) => `Loaded ${a}`,
    large: "Large files can take a little while to open the first time…",
    themes: { light: "Light", dark: "Dark", sepia: "Sepia" },
    themeIcons: { light: "☀", dark: "☾", sepia: "◐" },
    noOutline: "This PDF has no built-in outline.",
    outlineError: "Could not read the outline.",
    missingBookTitle: "No e-book selected",
    missingBookBody: "Open an e-book from the shelf with “Read Online” to start immersive PDF reading.",
    unknownBookTitle: "E-book not found",
    unknownBookBody: (s) => `No e-book with slug “${s}” exists in the shelf catalog.`,
    failTitle: "Could not load the PDF",
    failBody: "The PDF for this e-book could not be loaded. You can download the PDF or read the web chapters instead.",
    nativeNotice: "Switched to the browser's native PDF viewer.",
    docTitle: (t) => `${t} · Immersive PDF Reader | XWorkTech E-books`,
  },
}[lang];

const $ = (id) => document.getElementById(id);
const els = {
  title: $("book-title"), version: $("book-version"), outline: $("outline"), outlineList: $("outline-list"),
  toggleOutline: $("toggle-outline"), closeOutline: $("close-outline"), prev: $("prev-page"), next: $("next-page"),
  pageInput: $("page-input"), pageTotal: $("page-total"), zoomIn: $("zoom-in"), zoomOut: $("zoom-out"),
  zoomLevel: $("zoom-level"), fitWidth: $("fit-width"), fitPage: $("fit-page"), theme: $("theme-toggle"),
  themeLabel: $("theme-label"), fullscreen: $("fullscreen"), download: $("download-pdf"), web: $("web-chapters"),
  viewport: $("viewport"), wrap: $("page-wrap"), canvas: $("pdf-canvas"), frame: $("native-frame"),
  loading: $("loading"), loadingText: $("loading-text"), loadingDetail: $("loading-detail"), progress: $("progress-bar"),
  pageStats: $("page-stats"),
  message: $("message"), messageTitle: $("message-title"), messageBody: $("message-body"),
  messageDownload: $("message-download"), messageChapters: $("message-chapters"),
};

const store = {
  get(key, fallback) { try { const v = localStorage.getItem(key); return v === null ? fallback : v; } catch { return fallback; } },
  set(key, value) { try { localStorage.setItem(key, String(value)); } catch { /* storage unavailable */ } },
};

const state = {
  slug: "", book: null, pdf: null, pdfjs: null, page: 1, pages: 0,
  fit: "width", scale: 1, renderedScale: 1, renderTask: null, renderSeq: 0,
  outlinePages: [], native: false,
};

function fmtBytes(n) {
  if (!n || n < 0) return "";
  if (n < 1048576) return (n / 1024).toFixed(0) + " KB";
  return (n / 1048576).toFixed(1) + " MB";
}

function setLoading(visible, text, detail, ratio) {
  els.loading.hidden = !visible;
  if (text) els.loadingText.textContent = text;
  els.loadingDetail.textContent = detail || "";
  const bar = els.progress.parentElement;
  if (typeof ratio === "number" && ratio >= 0) {
    bar.classList.remove("indeterminate");
    els.progress.style.width = Math.min(100, Math.round(ratio * 100)) + "%";
  } else {
    bar.classList.add("indeterminate");
  }
}

function showMessage(title, body, book) {
  setLoading(false);
  els.message.hidden = false;
  els.messageTitle.textContent = title;
  els.messageBody.textContent = body;
  if (book) {
    els.messageDownload.href = book.pdf;
    els.messageDownload.setAttribute("download", book.slug + ".pdf");
    els.messageChapters.href = book.chapters;
  } else {
    els.messageDownload.hidden = true;
    els.messageChapters.href = shelf;
  }
}

// ---------- theme ----------
function applyTheme(theme) {
  if (!THEMES.includes(theme)) theme = "light";
  document.documentElement.dataset.readerTheme = theme;
  els.themeLabel.textContent = T.themes[theme];
  els.theme.firstChild.nodeValue = T.themeIcons[theme] + " ";
  store.set("ebooks-reader-theme", theme);
}
function cycleTheme() {
  const cur = document.documentElement.dataset.readerTheme || "light";
  applyTheme(THEMES[(THEMES.indexOf(cur) + 1) % THEMES.length]);
}

// ---------- outline ----------
async function resolveDestPage(pdf, dest) {
  try {
    let explicit = dest;
    if (typeof dest === "string") explicit = await pdf.getDestination(dest);
    if (!Array.isArray(explicit) || explicit.length === 0) return null;
    const ref = explicit[0];
    if (Number.isInteger(ref)) return ref + 1;
    if (ref && typeof ref === "object") return (await pdf.getPageIndex(ref)) + 1;
  } catch { /* ignore broken destinations */ }
  return null;
}

async function buildOutline(pdf) {
  els.outlineList.textContent = "";
  state.outlinePages = [];
  let items = null;
  try { items = await pdf.getOutline(); } catch { items = null; }
  if (!items || items.length === 0) {
    const p = document.createElement("p");
    p.className = "outline-empty";
    p.textContent = items === null ? T.outlineError : T.noOutline;
    els.outlineList.appendChild(p);
    return;
  }
  const build = async (list, depth) => {
    const ol = document.createElement("ol");
    for (const item of list) {
      const li = document.createElement("li");
      const btn = document.createElement("button");
      btn.type = "button";
      btn.textContent = (item.title || "").trim() || "…";
      const page = item.dest ? await resolveDestPage(pdf, item.dest) : null;
      if (page) {
        btn.dataset.page = String(page);
        state.outlinePages.push({ page, btn });
        btn.addEventListener("click", () => {
          goToPage(page);
          if (window.innerWidth <= 900) setOutline(false);
        });
      } else if (item.url) {
        btn.addEventListener("click", () => window.open(item.url, "_blank", "noopener"));
      }
      li.appendChild(btn);
      if (item.items && item.items.length && depth < 4) li.appendChild(await build(item.items, depth + 1));
      ol.appendChild(li);
    }
    return ol;
  };
  els.outlineList.appendChild(await build(items, 0));
  highlightOutline();
}

function highlightOutline() {
  let best = null;
  for (const entry of state.outlinePages) {
    if (entry.page <= state.page && (!best || entry.page >= best.page)) best = entry;
  }
  for (const entry of state.outlinePages) entry.btn.classList.toggle("active", entry === best);
}

function setOutline(open) {
  els.outline.hidden = !open;
  els.toggleOutline.setAttribute("aria-pressed", String(open));
  store.set("ebooks-reader-outline", open ? "1" : "0");
  if (state.pdf && state.fit !== "custom") scheduleRender();
}

// ---------- rendering ----------
let renderTimer = 0;
function scheduleRender() {
  clearTimeout(renderTimer);
  renderTimer = setTimeout(() => renderPage(), 60);
}

async function computeScale(page) {
  const base = page.getViewport({ scale: 1 });
  const availW = Math.max(120, els.viewport.clientWidth - 32);
  const availH = Math.max(120, els.viewport.clientHeight - 32);
  if (state.fit === "width") return availW / base.width;
  if (state.fit === "page") return Math.min(availW / base.width, availH / base.height);
  return state.scale;
}

async function renderPage() {
  if (!state.pdf || state.native) return;
  const seq = ++state.renderSeq;
  const pageNumber = state.page;
  let page;
  try { page = await state.pdf.getPage(pageNumber); } catch (err) { console.error(err); return; }
  if (seq !== state.renderSeq) return;
  const scale = await computeScale(page);
  if (seq !== state.renderSeq) return;
  state.renderedScale = scale;
  const viewport = page.getViewport({ scale });
  const dpr = Math.min(window.devicePixelRatio || 1, 2.5);
  const canvas = els.canvas;
  if (state.renderTask) { try { state.renderTask.cancel(); } catch { /* noop */ } }
  canvas.width = Math.floor(viewport.width * dpr);
  canvas.height = Math.floor(viewport.height * dpr);
  canvas.style.width = Math.floor(viewport.width) + "px";
  canvas.style.height = Math.floor(viewport.height) + "px";
  const ctx = canvas.getContext("2d", { alpha: false });
  const task = page.render({ canvasContext: ctx, viewport, transform: dpr !== 1 ? [dpr, 0, 0, dpr, 0, 0] : undefined });
  state.renderTask = task;
  try {
    await task.promise;
  } catch (err) {
    if (err && err.name === "RenderingCancelledException") return;
    console.error(err);
    return;
  }
  if (seq !== state.renderSeq) return;
  state.renderTask = null;
  updateZoomLabel();
  canvas.dataset.page = String(pageNumber);
  canvas.dataset.rendered = "1";
  setLoading(false);
}

function updateZoomLabel() {
  els.zoomLevel.textContent = Math.round(state.renderedScale * 100) + "%";
  els.fitWidth.setAttribute("aria-pressed", String(state.fit === "width"));
  els.fitPage.setAttribute("aria-pressed", String(state.fit === "page"));
}

function updatePageUI() {
  els.pageInput.value = String(state.page);
  els.pageInput.max = String(state.pages || 1);
  els.pageTotal.textContent = "/ " + (state.pages || "–");
  els.prev.disabled = state.page <= 1;
  els.next.disabled = state.page >= state.pages;
  highlightOutline();
  if (state.slug) store.set("ebooks-reader-page-" + state.slug, state.page);
  try {
    const url = new URL(location.href);
    if (state.page > 1) url.hash = "page=" + state.page; else url.hash = "";
    history.replaceState(null, "", url);
  } catch { /* ignore */ }
}

function goToPage(n) {
  if (!state.pages) return;
  const target = Math.min(state.pages, Math.max(1, Math.floor(Number(n) || 1)));
  state.page = target;
  updatePageUI();
  els.viewport.scrollTop = 0;
  renderPage();
}

function setFit(mode) {
  state.fit = mode;
  store.set("ebooks-reader-fit", mode);
  renderPage();
}

function zoomBy(direction) {
  const current = state.renderedScale || 1;
  let next;
  if (direction > 0) next = ZOOM_STEPS.find((z) => z > current + 0.001) ?? ZOOM_STEPS[ZOOM_STEPS.length - 1];
  else next = [...ZOOM_STEPS].reverse().find((z) => z < current - 0.001) ?? ZOOM_STEPS[0];
  state.fit = "custom";
  state.scale = next;
  store.set("ebooks-reader-fit", "custom");
  store.set("ebooks-reader-scale", next);
  renderPage();
}

function toggleFullscreen() {
  const root = document.documentElement;
  if (document.fullscreenElement) document.exitFullscreen?.();
  else root.requestFullscreen?.().catch(() => {});
}

// ---------- native fallback ----------
function enableNativeFallback(pdfUrl, reason) {
  console.warn("Falling back to native PDF viewer:", reason);
  state.native = true;
  document.body.classList.add("native-mode");
  els.wrap.hidden = true;
  els.frame.hidden = false;
  els.frame.src = pdfUrl + "#view=FitH";
  setLoading(false);
}

// ---------- page stats ----------
function formatStatNum(value) {
  const n = Number(value);
  const safe = Number.isFinite(n) && n >= 0 ? Math.floor(n) : 0;
  try {
    return new Intl.NumberFormat(lang === "en" ? "en-US" : "zh-CN").format(safe);
  } catch {
    return String(safe);
  }
}

const PAGE_STATS_REFRESH_MS = 60000;
let pageStatsTimer = null;
let pageStatsSlug = "";
let pageStatsLastAt = 0;

function flashStat(node) {
  if (!node) return;
  node.classList.remove("is-updated");
  void node.offsetWidth;
  node.classList.add("is-updated");
  clearTimeout(node._psFlash);
  node._psFlash = setTimeout(() => node.classList.remove("is-updated"), 1200);
}

async function fetchPageStats(slug, isRefresh = false) {
  const el = els.pageStats;
  if (!el || !slug) return;
  pageStatsLastAt = Date.now();
  const endpoint = el.dataset.pageStatsEndpoint || "/ebooks/_api/page-stats";
  const statsPath = (lang === "en" ? "/ebooks/en/" : "/ebooks/") + slug + "/";
  el.dataset.pageStatsPath = statsPath;
  try {
    const opts = { credentials: "same-origin" };
    if (isRefresh) opts.cache = "no-cache";
    const res = await fetch(endpoint + "?path=" + encodeURIComponent(statsPath), opts);
    if (!res.ok) return;
    const data = await res.json();
    if (!data || data.available !== true) return;
    const hVal = Math.max(0, Math.floor(Number(data.human) || 0));
    const bVal = Math.max(0, Math.floor(Number(data.aiAndCrawlers) || 0));
    const prevH = el.dataset.psH !== undefined ? Number(el.dataset.psH) : null;
    const prevB = el.dataset.psB !== undefined ? Number(el.dataset.psB) : null;
    const hEl = el.querySelector('[data-stat="human"]');
    const bEl = el.querySelector('[data-stat="bot"]');
    if (hEl) { hEl.textContent = formatStatNum(hVal); if (prevH !== null && hVal > prevH) flashStat(hEl); }
    if (bEl) { bEl.textContent = formatStatNum(bVal); if (prevB !== null && bVal > prevB) flashStat(bEl); }
    el.dataset.psH = String(hVal);
    el.dataset.psB = String(bVal);

    const isEN = lang === "en";
    if (el.dataset.psBase === undefined) el.dataset.psBase = el.getAttribute("title") || "";
    const tip = [];
    if (el.dataset.psBase) tip.push(el.dataset.psBase);
    if (data.breakdown && typeof data.breakdown === "object" && (data.breakdown.aiBot != null || data.breakdown.crawler != null)) {
      tip.push(`AI Bot ${formatStatNum(data.breakdown.aiBot)} / ${isEN ? "Crawler" : "爬虫"} ${formatStatNum(data.breakdown.crawler)}`);
    }
    const since = typeof data.since === "string" && data.since.length >= 10 ? data.since.slice(0, 10) : "";
    if (since) tip.push(`${isEN ? "Since" : "起始"} ${since}`);
    const updated = typeof data.updatedAt === "string" && data.updatedAt.length >= 10 ? data.updatedAt.slice(0, 10) : "";
    if (updated) tip.push(`${isEN ? "Updated" : "更新"} ${updated}`);
    if (tip.length) el.title = tip.join(" · ");

    el.hidden = false;
  } catch { /* keep hidden when stats API is unavailable */ }
}

function loadPageStats(slug) {
  if (!els.pageStats || !slug) return;
  pageStatsSlug = slug;
  if (pageStatsTimer) clearInterval(pageStatsTimer);
  fetchPageStats(slug, false);
  pageStatsTimer = setInterval(() => {
    if (document.visibilityState !== "hidden" && pageStatsSlug) {
      fetchPageStats(pageStatsSlug, true);
    }
  }, PAGE_STATS_REFRESH_MS);
}

document.addEventListener("visibilitychange", () => {
  if (document.visibilityState !== "hidden" && pageStatsSlug && Date.now() - pageStatsLastAt >= PAGE_STATS_REFRESH_MS) {
    fetchPageStats(pageStatsSlug, true);
  }
});

// ---------- boot ----------
async function probePdf(url) {
  // HEAD tells us size and whether byte ranges are supported (R2/Pages: yes; ZIP stream: Accept-Ranges: none).
  try {
    const res = await fetch(url, { method: "HEAD", cache: "no-store" });
    return {
      ok: res.ok,
      status: res.status,
      length: Number(res.headers.get("Content-Length")) || 0,
      ranges: (res.headers.get("Accept-Ranges") || "").toLowerCase() === "bytes",
      source: res.headers.get("X-Ebook-Pdf-Source") || "",
    };
  } catch {
    return { ok: true, status: 0, length: 0, ranges: false, source: "" };
  }
}

async function main() {
  applyTheme(store.get("ebooks-reader-theme", "light"));
  const params = new URLSearchParams(location.search);
  const slug = (params.get("book") || "").trim();
  state.slug = slug;
  setLoading(true, T.loadingLib, "", null);

  if (!slug || !SLUG_RE.test(slug)) {
    showMessage(T.missingBookTitle, T.missingBookBody, null);
    return;
  }
  loadPageStats(slug);

  let manifest = null;
  try {
    const res = await fetch(MANIFEST_URL, { cache: "no-cache" });
    if (res.ok) manifest = await res.json();
  } catch { /* manifest optional */ }
  const book = manifest && Array.isArray(manifest.books) ? manifest.books.find((b) => b.slug === slug) : null;
  if (manifest && !book) {
    showMessage(T.unknownBookTitle, T.unknownBookBody(slug), null);
    return;
  }
  state.book = book || { slug, title: slug, version: "", pdf: "/ebooks/pdf/" + slug + ".pdf", chapters: "/ebooks/" + slug + "/", download: "" };

  const title = state.book.title || slug;
  els.title.textContent = title;
  els.version.textContent = state.book.version || "";
  document.title = T.docTitle(title);
  els.download.href = state.book.pdf;
  els.download.setAttribute("download", slug + ".pdf");
  els.web.href = state.book.chapters || "/ebooks/" + slug + "/";
  els.messageDownload.href = state.book.pdf;

  const pdfUrl = state.book.pdf || "/ebooks/pdf/" + slug + ".pdf";
  const probe = await probePdf(pdfUrl);
  if (probe.status === 404) {
    showMessage(T.failTitle, T.failBody, state.book);
    return;
  }

  let pdfjs;
  try {
    pdfjs = await import(PDFJS_BASE + "pdf.min.mjs");
    pdfjs.GlobalWorkerOptions.workerSrc = PDFJS_BASE + "pdf.worker.min.mjs";
  } catch (err) {
    enableNativeFallback(pdfUrl, err);
    return;
  }
  state.pdfjs = pdfjs;

  const total = probe.length || state.book.bytes || 0;
  const large = total > 20 * 1048576 || !probe.ranges;
  setLoading(true, T.loading, large ? T.large : "", total ? 0 : null);

  let pdf;
  try {
    const task = pdfjs.getDocument({
      url: pdfUrl,
      // Without byte-range support (edge ZIP streaming) fetch the whole file sequentially.
      disableRange: !probe.ranges,
      disableStream: false,
      disableAutoFetch: probe.ranges,
      rangeChunkSize: 1048576,
      cMapUrl: PDFJS_BASE + "cmaps/",
      cMapPacked: true,
      standardFontDataUrl: PDFJS_BASE + "standard_fonts/",
      wasmUrl: PDFJS_BASE + "wasm/",
    });
    task.onProgress = ({ loaded, total: t }) => {
      const denom = t || total;
      if (denom) setLoading(true, T.loading, T.of(fmtBytes(loaded), fmtBytes(denom)) + (large ? " · " + T.large : ""), loaded / denom);
      else setLoading(true, T.loading, T.loaded(fmtBytes(loaded)), null);
    };
    pdf = await task.promise;
  } catch (err) {
    console.error(err);
    // pdf.js failed to open the document: try the native viewer before giving up.
    enableNativeFallback(pdfUrl, err);
    return;
  }
  state.pdf = pdf;
  state.pages = pdf.numPages;

  const hashMatch = /page=(\d+)/.exec(location.hash || "");
  const saved = Number(store.get("ebooks-reader-page-" + slug, "1"));
  state.page = Math.min(state.pages, Math.max(1, hashMatch ? Number(hashMatch[1]) : saved || 1));
  const fit = store.get("ebooks-reader-fit", "width");
  state.fit = ["width", "page", "custom"].includes(fit) ? fit : "width";
  state.scale = Number(store.get("ebooks-reader-scale", "1")) || 1;
  updatePageUI();
  setLoading(true, T.rendering, "", null);
  await renderPage();
  if (window.innerWidth > 900 && store.get("ebooks-reader-outline", "0") === "1") setOutline(true);
  buildOutline(pdf);
}

// ---------- events ----------
els.prev.addEventListener("click", () => goToPage(state.page - 1));
els.next.addEventListener("click", () => goToPage(state.page + 1));
els.pageInput.addEventListener("change", () => goToPage(els.pageInput.value));
els.pageInput.addEventListener("keydown", (e) => { if (e.key === "Enter") { goToPage(els.pageInput.value); els.viewport.focus(); } });
els.zoomIn.addEventListener("click", () => zoomBy(1));
els.zoomOut.addEventListener("click", () => zoomBy(-1));
els.fitWidth.addEventListener("click", () => setFit("width"));
els.fitPage.addEventListener("click", () => setFit("page"));
els.theme.addEventListener("click", cycleTheme);
els.fullscreen.addEventListener("click", toggleFullscreen);
els.toggleOutline.addEventListener("click", () => setOutline(els.outline.hidden));
els.closeOutline.addEventListener("click", () => setOutline(false));

document.addEventListener("keydown", (e) => {
  const tag = (e.target && e.target.tagName) || "";
  if (tag === "INPUT" || tag === "TEXTAREA" || e.metaKey || e.ctrlKey || e.altKey) return;
  switch (e.key) {
    case "ArrowRight": case "PageDown": goToPage(state.page + 1); e.preventDefault(); break;
    case "ArrowLeft": case "PageUp": goToPage(state.page - 1); e.preventDefault(); break;
    case "Home": goToPage(1); e.preventDefault(); break;
    case "End": goToPage(state.pages); e.preventDefault(); break;
    case "+": case "=": zoomBy(1); e.preventDefault(); break;
    case "-": case "_": zoomBy(-1); e.preventDefault(); break;
    case "f": case "F": toggleFullscreen(); e.preventDefault(); break;
    default: break;
  }
});

let resizeTimer = 0;
window.addEventListener("resize", () => {
  if (state.fit === "custom") return;
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => renderPage(), 120);
});

main().catch((err) => {
  console.error(err);
  showMessage(T.failTitle, T.failBody, state.book);
});
