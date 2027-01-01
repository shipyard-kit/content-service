(function (root, factory) {
  var api = factory();
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = api;
  } else {
    root.XWorkAccountNav = api;
    if (typeof window !== 'undefined' && typeof document !== 'undefined') {
      if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', function () {
          api.boot();
        });
      } else {
        api.boot();
      }
    }
  }
})(typeof globalThis !== 'undefined' ? globalThis : this, function () {
  'use strict';

  var COOKIE_NAME = 'xw_ad_tier';
  var HANDOFF_BASE_URL = 'https://console.svc.plus/api/auth/ad-tier-handoff';
  var CONSOLE_PANEL_URL = 'https://console.svc.plus/panel';
  var VALID_TIERS = { guest: true, free: true, paid: true };
  var VALID_SECTIONS = { docs: true, blogs: true, ebooks: true };

  function parseAccountTierCookie(cookieString, nowSec) {
    var now = typeof nowSec === 'number' && isFinite(nowSec) ? nowSec : Math.floor(Date.now() / 1000);
    if (typeof cookieString !== 'string' || !cookieString) return 'guest';
    var pairs = cookieString.split(';');
    var rawVal = '';
    for (var i = 0; i < pairs.length; i += 1) {
      var entry = pairs[i].trim();
      if (!entry) continue;
      var eq = entry.indexOf('=');
      if (eq <= 0) continue;
      var key = entry.slice(0, eq).trim();
      if (key === COOKIE_NAME) {
        rawVal = entry.slice(eq + 1).trim();
        break;
      }
    }
    if (!rawVal) return 'guest';
    try {
      rawVal = decodeURIComponent(rawVal);
    } catch (e) {
      return 'guest';
    }
    var parts = rawVal.split('.');
    if (parts.length !== 3) return 'guest';
    var tier = parts[0];
    var expStr = parts[1];
    var sig = parts[2];
    if (!VALID_TIERS[tier]) return 'guest';
    if (!/^\d+$/.test(expStr)) return 'guest';
    if (!/^[0-9a-f]{64}$/.test(sig)) return 'guest';
    var exp = Number(expStr);
    if (!isFinite(exp) || exp <= now) return 'guest';
    return tier;
  }

  function resolveSection(rawSection, pathname) {
    if (typeof rawSection === 'string' && VALID_SECTIONS[rawSection]) {
      return rawSection;
    }
    var p = typeof pathname === 'string' ? pathname : '';
    if (p === '/docs' || p.indexOf('/docs/') === 0) return 'docs';
    if (p === '/ebooks' || p.indexOf('/ebooks/') === 0) return 'ebooks';
    return 'blogs';
  }

  function buildSignInHandoffUrl(currentHref) {
    return (
      HANDOFF_BASE_URL +
      '?return_to=' +
      encodeURIComponent(String(currentHref || 'https://xworktech.com/docs/')) +
      '&prompt=login'
    );
  }

  function buildTierClearUrl(section, currentRelativePath) {
    var sec = resolveSection(section, currentRelativePath);
    var fallback = '/' + sec + '/';
    var rel = typeof currentRelativePath === 'string' ? currentRelativePath.trim() : '';
    if (
      !rel ||
      rel.indexOf('//') === 0 ||
      rel.indexOf('\\') !== -1 ||
      (rel !== '/docs' &&
        rel.indexOf('/docs/') !== 0 &&
        rel !== '/blogs' &&
        rel.indexOf('/blogs/') !== 0 &&
        rel !== '/ebooks' &&
        rel.indexOf('/ebooks/') !== 0)
    ) {
      rel = fallback;
    }
    return '/' + sec + '/_api/ad-tier/clear?return_to=' + encodeURIComponent(rel);
  }

  function getNavModel(tier, opts) {
    var info = opts || {};
    var isZh = typeof info.lang === 'string' && info.lang.toLowerCase().indexOf('zh') === 0;
    var currentHref = info.currentHref || 'https://xworktech.com/docs/';
    var currentPath = info.currentPath || '/docs/';
    var section = resolveSection(info.section, currentPath);

    if (tier === 'paid') {
      return {
        tier: 'paid',
        label: isZh ? 'Pro · 无广告' : 'Pro · Ad-Free',
        title: isZh
          ? '已同步会员状态，享无广告阅读；点击前往控制台'
          : 'Active subscription synced for ad-free reading. Open Console.',
        href: CONSOLE_PANEL_URL,
        external: true,
        clearLabel: isZh ? '退出' : 'Sign out',
        clearTitle: isZh ? '清除本机同步状态' : 'Clear synced account state',
        clearHref: buildTierClearUrl(section, currentPath),
      };
    }

    if (tier === 'free') {
      return {
        tier: 'free',
        label: isZh ? '已登录' : 'Signed in',
        title: isZh
          ? '已同步账号状态（已屏蔽第三方广告）；点击前往控制台'
          : 'Account synced (third-party ads disabled). Open Console.',
        href: CONSOLE_PANEL_URL,
        external: true,
        clearLabel: isZh ? '退出' : 'Sign out',
        clearTitle: isZh ? '清除本机同步状态' : 'Clear synced account state',
        clearHref: buildTierClearUrl(section, currentPath),
      };
    }

    return {
      tier: 'guest',
      label: isZh ? '登录' : 'Sign in',
      title: isZh
        ? '登录或自动同步 XWork 账号状态'
        : 'Sign in or sync your XWork account status',
      href: buildSignInHandoffUrl(currentHref),
      external: false,
      clearLabel: '',
      clearTitle: '',
      clearHref: '',
    };
  }

  function renderSlot(slot, tier, currentHref, currentPath) {
    var model = getNavModel(tier, {
      lang: slot.getAttribute('data-account-lang') || (document.documentElement && document.documentElement.lang) || 'zh',
      section: slot.getAttribute('data-account-section') || '',
      currentHref: currentHref,
      currentPath: currentPath,
    });

    slot.innerHTML = '';
    slot.setAttribute('data-account-tier', model.tier);

    var primary = document.createElement('a');
    primary.className = 'xw-account-pill xw-account-pill--' + model.tier;
    primary.href = model.href;
    primary.title = model.title;
    primary.textContent = model.label;
    if (model.external) {
      primary.target = '_blank';
      primary.rel = 'noopener noreferrer';
    }
    slot.appendChild(primary);

    if (model.clearHref) {
      var clearLink = document.createElement('a');
      clearLink.className = 'xw-account-clear';
      clearLink.href = model.clearHref;
      clearLink.title = model.clearTitle;
      clearLink.setAttribute('aria-label', model.clearTitle);
      clearLink.textContent = model.clearLabel;
      slot.appendChild(clearLink);
    }

    slot.hidden = false;
  }

  function boot() {
    if (typeof window === 'undefined' || typeof document === 'undefined') {
      return;
    }
    var slots = document.querySelectorAll('[data-xw-account-nav]');
    if (!slots || !slots.length) return;

    var nowSec = Math.floor(Date.now() / 1000);
    var tier = parseAccountTierCookie(document.cookie || '', nowSec);
    var loc = window.location || {};
    var currentHref = loc.href || 'https://xworktech.com/docs/';
    var currentPath = (loc.pathname || '/docs/') + (loc.search || '') + (loc.hash || '');

    for (var i = 0; i < slots.length; i += 1) {
      renderSlot(slots[i], tier, currentHref, currentPath);
    }
  }

  return {
    COOKIE_NAME: COOKIE_NAME,
    HANDOFF_BASE_URL: HANDOFF_BASE_URL,
    CONSOLE_PANEL_URL: CONSOLE_PANEL_URL,
    parseAccountTierCookie: parseAccountTierCookie,
    resolveSection: resolveSection,
    buildSignInHandoffUrl: buildSignInHandoffUrl,
    buildTierClearUrl: buildTierClearUrl,
    getNavModel: getNavModel,
    boot: boot,
  };
});
