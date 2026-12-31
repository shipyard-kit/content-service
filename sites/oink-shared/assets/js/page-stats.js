(function () {
  var els = document.querySelectorAll('[data-page-stats][data-page-stats-path][data-page-stats-endpoint]');
  if (!els.length || !window.fetch) return;
  function num(v, en) {
    var n = Number(v);
    n = isFinite(n) && n >= 0 ? Math.floor(n) : 0;
    try { return new Intl.NumberFormat(en ? 'en-US' : 'zh-CN').format(n); } catch (e) { return '' + n; }
  }
  function day(v) { return typeof v === 'string' && v.length > 9 ? v.slice(0, 10) : ''; }
  function load(el) {
    if (el.dataset.ps) return;
    el.dataset.ps = '1';
    var en = el.dataset.pageStatsLang === 'en';
    var url = el.dataset.pageStatsEndpoint + '?path=' + encodeURIComponent(el.dataset.pageStatsPath);
    fetch(url, { credentials: 'same-origin' })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (d) {
        if (!d || d.available !== true) return;
        var h = el.querySelector('[data-stat="human"]'), b = el.querySelector('[data-stat="bot"]');
        if (h) h.textContent = num(d.human, en);
        if (b) b.textContent = num(d.aiAndCrawlers, en);
        var tip = el.title ? [el.title] : [], bd = d.breakdown;
        if (bd && (bd.aiBot != null || bd.crawler != null)) {
          tip.push('AI Bot ' + num(bd.aiBot, en) + ' / ' + (en ? 'Crawler ' : '爬虫 ') + num(bd.crawler, en));
        }
        var s = day(d.since), u = day(d.updatedAt);
        if (s) tip.push((en ? 'Since ' : '起始 ') + s);
        if (u) tip.push((en ? 'Updated ' : '更新 ') + u);
        if (tip.length) el.title = tip.join(' · ');
        el.hidden = false;
      })
      .catch(function () {});
  }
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
