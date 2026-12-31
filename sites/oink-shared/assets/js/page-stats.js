(function () {
  var els = document.querySelectorAll('[data-page-stats][data-page-stats-path][data-page-stats-endpoint]');
  if (!els.length || !window.fetch) return;
  var REFRESH_MS = 60000;
  var active = [];
  function num(v, en) {
    var n = Number(v);
    n = isFinite(n) && n >= 0 ? Math.floor(n) : 0;
    try { return new Intl.NumberFormat(en ? 'en-US' : 'zh-CN').format(n); } catch (e) { return '' + n; }
  }
  function countVal(v) {
    var n = Number(v);
    return isFinite(n) && n >= 0 ? Math.floor(n) : 0;
  }
  function day(v) { return typeof v === 'string' && v.length > 9 ? v.slice(0, 10) : ''; }
  function flash(node) {
    if (!node) return;
    node.classList.remove('is-updated');
    void node.offsetWidth;
    node.classList.add('is-updated');
    clearTimeout(node._psFlash);
    node._psFlash = setTimeout(function () { node.classList.remove('is-updated'); }, 1200);
  }
  function fetchStats(el, isRefresh) {
    if (el.dataset.psBusy === '1') return;
    el.dataset.psBusy = '1';
    el.dataset.psAt = String(Date.now());
    var en = el.dataset.pageStatsLang === 'en';
    var url = el.dataset.pageStatsEndpoint + '?path=' + encodeURIComponent(el.dataset.pageStatsPath);
    var opts = { credentials: 'same-origin' };
    if (isRefresh) opts.cache = 'no-cache';
    fetch(url, opts)
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (d) {
        if (!d || d.available !== true) return;
        var hVal = countVal(d.human), bVal = countVal(d.aiAndCrawlers);
        var prevH = el.dataset.psH !== undefined ? Number(el.dataset.psH) : null;
        var prevB = el.dataset.psB !== undefined ? Number(el.dataset.psB) : null;
        var h = el.querySelector('[data-stat="human"]'), b = el.querySelector('[data-stat="bot"]');
        if (h) { h.textContent = num(hVal, en); if (prevH !== null && hVal > prevH) flash(h); }
        if (b) { b.textContent = num(bVal, en); if (prevB !== null && bVal > prevB) flash(b); }
        el.dataset.psH = String(hVal);
        el.dataset.psB = String(bVal);
        var base = el.dataset.psBase;
        if (base === undefined) { base = el.title || ''; el.dataset.psBase = base; }
        var tip = base ? [base] : [], bd = d.breakdown;
        if (bd && (bd.aiBot != null || bd.crawler != null)) {
          tip.push('AI Bot ' + num(bd.aiBot, en) + ' / ' + (en ? 'Crawler ' : '爬虫 ') + num(bd.crawler, en));
        }
        var s = day(d.since), u = day(d.updatedAt);
        if (s) tip.push((en ? 'Since ' : '起始 ') + s);
        if (u) tip.push((en ? 'Updated ' : '更新 ') + u);
        if (tip.length) el.title = tip.join(' · ');
        el.hidden = false;
      })
      .catch(function () {})
      .then(function () { el.dataset.psBusy = '0'; });
  }
  function load(el) {
    if (el.dataset.ps === '1') return;
    el.dataset.ps = '1';
    active.push(el);
    fetchStats(el, false);
    el._psTimer = setInterval(function () {
      if (document.visibilityState !== 'hidden') fetchStats(el, true);
    }, REFRESH_MS);
  }
  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'hidden') return;
    var now = Date.now();
    active.forEach(function (el) {
      var last = Number(el.dataset.psAt) || 0;
      if (now - last >= REFRESH_MS) fetchStats(el, true);
    });
  });
  if (window.IntersectionObserver) {
    var io = new IntersectionObserver(function (es) {
      es.forEach(function (e) {
        if (!e.isIntersecting) return;
        io.unobserve(e.target);
        var list = e.target._psEl;
        if (list) list.forEach(load); else load(e.target);
      });
    }, { rootMargin: '240px' });
    els.forEach(function (el) {
      // A hidden (display:none) element has no layout box, so observe a visible sibling or parent.
      var target = el.hidden ? (el.previousElementSibling || el.parentElement) : el;
      while (target && window.getComputedStyle && window.getComputedStyle(target).display === 'none') {
        target = target.previousElementSibling || target.parentElement;
      }
      if (!target) { load(el); return; }
      target._psEl = target._psEl || [];
      target._psEl.push(el);
      io.observe(target);
    });
  } else {
    els.forEach(load);
  }
})();
