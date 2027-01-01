(function (root, factory) {
  var api = factory();
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = api;
  } else {
    root.XWorkSidebarAds = api;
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

  var MIN_DESKTOP_WIDTH = 1200;
  var COOKIE_NAME = 'xw_ad_tier';
  var BUCKET_STORAGE_KEY = 'xw_ad_exp_bucket';
  var DISMISS_STORAGE_KEY = 'xw_ad_dismissed_until';
  var DISMISS_COOLDOWN_MS = 24 * 60 * 60 * 1000;
  var CONFIG_FETCH_TIMEOUT_MS = 3000;
  var NETWORK_FALLBACK_TIMEOUT_MS = 2500;
  var IMPRESSION_MIN_RATIO = 0.5;
  var IMPRESSION_MIN_MS = 1000;
  var HANDOFF_BASE_URL = 'https://console.svc.plus/api/auth/ad-tier-handoff';
  var VALID_PROVIDERS = { off: true, house: true, ethicalads: true, carbon: true, adsense: true };
  var VALID_TIERS = { guest: true, free: true, paid: true };
  var VALID_SECTIONS = { blogs: true, ebooks: true };

  var GA4_ALLOWED_KEYS = {
    ad_slot_evaluated: [
      'domain',
      'page_type',
      'article_path',
      'device_category',
      'ad_provider',
      'effective_mode',
      'visitor_tier',
      'experiment_group',
    ],
    house_ad_impression: [
      'domain',
      'page_type',
      'article_path',
      'device_category',
      'ad_provider',
      'effective_mode',
      'visitor_tier',
      'experiment_group',
      'creative_id',
    ],
    ad_impression: [
      'domain',
      'page_type',
      'article_path',
      'device_category',
      'ad_provider',
      'effective_mode',
      'visitor_tier',
      'experiment_group',
      'creative_id',
    ],
    house_ad_click: [
      'creative_id',
      'target_url',
      'page_type',
      'article_path',
      'domain',
      'visitor_tier',
      'experiment_group',
    ],
    ad_free_cta_click: [
      'page_type',
      'article_path',
      'domain',
      'visitor_tier',
      'experiment_group',
    ],
    house_ad_dismiss: [
      'creative_id',
      'ad_provider',
      'page_type',
      'article_path',
      'visitor_tier',
      'experiment_group',
    ],
  };

  function isSafeUrl(raw) {
    if (typeof raw !== 'string') return false;
    var trimmed = raw.trim();
    if (!trimmed) return false;
    if (/[\u0000-\u001f\u007f]/.test(trimmed)) return false;
    if (trimmed.indexOf('\\') !== -1) return false;
    if (/^\/(?!\/)/.test(trimmed)) return true;
    if (/^https:\/\/[^\s/]+/i.test(trimmed)) return true;
    return false;
  }

  function stripQueryAndHash(rawPath) {
    if (typeof rawPath !== 'string') return '';
    var cleaned = rawPath.split('#')[0].split('?')[0].trim();
    return cleaned;
  }

  function parseAdTierCookie(cookieString, nowSec) {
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

  function getSafeLocalStorage(win) {
    var target = win !== undefined ? win : (typeof window !== 'undefined' ? window : null);
    if (!target) return null;
    try {
      return target.localStorage || null;
    } catch (e) {
      return null;
    }
  }

  function getOrCreateExperimentBucket(storage, rng) {
    var nextRand = typeof rng === 'function' ? rng : Math.random;
    if (storage && typeof storage.getItem === 'function') {
      try {
        var existing = storage.getItem(BUCKET_STORAGE_KEY);
        if (typeof existing === 'string' && /^\d{1,2}$/.test(existing)) {
          var parsed = Number(existing);
          if (parsed >= 0 && parsed <= 99) return parsed;
        }
      } catch (e) {
        // Storage unavailable (private mode / blocked).
      }
    }
    var raw = Math.floor(nextRand() * 100);
    var bucket = raw < 0 ? 0 : raw > 99 ? 99 : raw;
    if (storage && typeof storage.setItem === 'function') {
      try {
        storage.setItem(BUCKET_STORAGE_KEY, String(bucket));
      } catch (e) {
        // Ignore storage write errors.
      }
    }
    return bucket;
  }

  function isDismissedCooldownActive(storage, nowMs) {
    var now = typeof nowMs === 'number' && isFinite(nowMs) ? nowMs : Date.now();
    if (!storage || typeof storage.getItem !== 'function') return false;
    try {
      var raw = storage.getItem(DISMISS_STORAGE_KEY);
      if (typeof raw !== 'string' || !/^\d+$/.test(raw)) return false;
      var until = Number(raw);
      return isFinite(until) && now < until;
    } catch (e) {
      return false;
    }
  }

  function recordDismissCooldown(storage, nowMs) {
    var now = typeof nowMs === 'number' && isFinite(nowMs) ? nowMs : Date.now();
    var until = now + DISMISS_COOLDOWN_MS;
    if (storage && typeof storage.setItem === 'function') {
      try {
        storage.setItem(DISMISS_STORAGE_KEY, String(until));
      } catch (e) {
        // Ignore storage errors (private mode / blocked storage).
      }
    }
    return until;
  }

  function clampHoldoutPercent(value) {
    if (typeof value !== 'number' || !isFinite(value)) return 0;
    if (value <= 0) return 0;
    if (value >= 100) return 100;
    return Math.floor(value);
  }

  function evaluateAdPolicy(input) {
    var opts = input || {};
    var viewportWidth = typeof opts.viewportWidth === 'number' ? opts.viewportWidth : 0;
    if (viewportWidth < MIN_DESKTOP_WIDTH) {
      return {
        shouldRender: false,
        shouldTrackEvaluation: false,
        effectiveMode: 'off',
        adProvider: 'off',
        visitorTier: 'guest',
        experimentGroup: 'ineligible_mobile',
        reason: 'mobile_viewport',
      };
    }

    if (opts.dismissed === true) {
      return {
        shouldRender: false,
        shouldTrackEvaluation: false,
        effectiveMode: 'off',
        adProvider: 'off',
        visitorTier: VALID_TIERS[opts.tier] ? opts.tier : 'guest',
        experimentGroup: 'dismissed_cooldown',
        reason: 'dismissed_cooldown',
      };
    }

    var config = opts.config;
    if (!config || typeof config !== 'object' || config.available === false) {
      return {
        shouldRender: false,
        shouldTrackEvaluation: false,
        effectiveMode: 'off',
        adProvider: 'off',
        visitorTier: 'guest',
        experimentGroup: 'disabled',
        reason: 'config_unavailable',
      };
    }

    var provider = typeof config.provider === 'string' ? config.provider : 'off';
    if (config.killSwitch === true || !VALID_PROVIDERS[provider] || provider === 'off') {
      return {
        shouldRender: false,
        shouldTrackEvaluation: false,
        effectiveMode: 'off',
        adProvider: VALID_PROVIDERS[provider] ? provider : 'off',
        visitorTier: VALID_TIERS[opts.tier] ? opts.tier : 'guest',
        experimentGroup: 'disabled',
        reason: 'kill_switch_or_off',
      };
    }

    var tier = opts.tier;
    if (!VALID_TIERS[tier]) {
      return {
        shouldRender: false,
        shouldTrackEvaluation: false,
        effectiveMode: 'off',
        adProvider: provider,
        visitorTier: 'unknown',
        experimentGroup: 'disabled',
        reason: 'unresolved_tier',
      };
    }

    if (tier === 'paid') {
      return {
        shouldRender: false,
        shouldTrackEvaluation: true,
        effectiveMode: 'off',
        adProvider: provider,
        visitorTier: 'paid',
        experimentGroup: 'paid_ad_free',
        reason: 'paid_subscriber',
      };
    }

    // Strict 3-tier policy:
    // - free: NEVER load 3rd-party scripts; House Ad only.
    // - guest: configured provider (with House fallback on network no-fill).
    var candidateMode = tier === 'free' ? 'house' : provider;

    var holdoutPercent = clampHoldoutPercent(config.holdoutPercent);
    var bucket = typeof opts.bucket === 'number' && isFinite(opts.bucket) ? opts.bucket : 0;
    if (holdoutPercent > 0 && bucket < holdoutPercent) {
      return {
        shouldRender: false,
        shouldTrackEvaluation: true,
        effectiveMode: 'off',
        adProvider: provider,
        visitorTier: tier,
        experimentGroup: 'control_no_ad',
        reason: 'holdout_control',
      };
    }

    return {
      shouldRender: true,
      shouldTrackEvaluation: true,
      effectiveMode: candidateMode,
      adProvider: provider,
      visitorTier: tier,
      experimentGroup: 'treatment_ad',
      reason: 'eligible',
    };
  }

  function normalizeTokens(rawTags) {
    var list = Array.isArray(rawTags)
      ? rawTags
      : typeof rawTags === 'string'
        ? rawTags.split(',')
        : [];
    var out = [];
    var seen = {};
    for (var i = 0; i < list.length; i += 1) {
      var token = String(list[i] || '').trim().toLowerCase();
      if (token && !seen[token]) {
        seen[token] = true;
        out.push(token);
      }
    }
    return out;
  }

  function tokenizePath(articlePath) {
    var clean = stripQueryAndHash(articlePath).toLowerCase();
    if (!clean) return { raw: '', tokens: {} };
    var parts = clean.split(/[^a-z0-9]+/);
    var map = {};
    for (var i = 0; i < parts.length; i += 1) {
      if (parts[i]) map[parts[i]] = true;
    }
    return { raw: clean, tokens: map };
  }

  function selectHouseAd(houseAds, articleTags, articlePath) {
    if (!Array.isArray(houseAds) || houseAds.length === 0) return null;
    var enabled = [];
    for (var i = 0; i < houseAds.length; i += 1) {
      var item = houseAds[i];
      if (!item || item.enabled !== true) continue;
      if (typeof item.title !== 'string' || !item.title.trim()) continue;
      if (!isSafeUrl(item.href)) continue;
      if (item.imageUrl && !isSafeUrl(item.imageUrl)) continue;
      enabled.push(item);
    }
    if (enabled.length === 0) return null;

    var pageTagList = normalizeTokens(articleTags);
    var pageTagSet = {};
    for (var t = 0; t < pageTagList.length; t += 1) {
      pageTagSet[pageTagList[t]] = true;
    }
    var pathInfo = tokenizePath(articlePath);

    var best = enabled[0];
    var bestScore = -1;

    for (var c = 0; c < enabled.length; c += 1) {
      var creative = enabled[c];
      var cTags = normalizeTokens(creative.tags);
      var score = 0;
      for (var k = 0; k < cTags.length; k += 1) {
        var tag = cTags[k];
        if (pageTagSet[tag]) {
          score += 3;
        } else if (pathInfo.tokens[tag] || (tag.length >= 2 && pathInfo.raw.indexOf(tag) !== -1)) {
          score += 1;
        }
      }
      if (score > bestScore) {
        bestScore = score;
        best = creative;
      }
    }

    return best;
  }

  function buildGa4EventPayload(eventName, params) {
    var allowed = GA4_ALLOWED_KEYS[eventName];
    if (!allowed) return null;
    var source = params || {};
    var payload = {};
    for (var i = 0; i < allowed.length; i += 1) {
      var key = allowed[i];
      var val = source[key];
      if (val === undefined || val === null || val === '') continue;
      if (key === 'article_path') {
        payload[key] = stripQueryAndHash(String(val));
      } else {
        payload[key] = String(val);
      }
    }
    return payload;
  }

  function emitGa4Event(eventName, params, gtagFn) {
    var fn = typeof gtagFn === 'function'
      ? gtagFn
      : typeof window !== 'undefined' && typeof window.gtag === 'function'
        ? window.gtag
        : null;
    if (!fn) return null;
    var payload = buildGa4EventPayload(eventName, params);
    if (!payload) return null;
    try {
      fn('event', eventName, payload);
    } catch (e) {
      // Never break page rendering on analytics errors.
    }
    return payload;
  }

  function buildSyncHandoffUrl(currentHref) {
    return HANDOFF_BASE_URL + '?return_to=' + encodeURIComponent(String(currentHref || ''));
  }

  function appendClgAttributionParams(rawHref, opts) {
    if (!isSafeUrl(rawHref)) return '';
    var info = opts || {};
    var trimmed = rawHref.trim();
    var isRelative = trimmed.charAt(0) === '/';
    var baseOrigin = 'https://xworktech.com';
    var parsed;
    try {
      parsed = new URL(trimmed, baseOrigin);
    } catch (e) {
      return trimmed;
    }
    var creativeId = String(info.creativeId || 'house');
    var articlePath = stripQueryAndHash(info.articlePath || '');
    var expGroup = info.experimentGroup === 'control_no_ad' || info.experimentGroup === 'control'
      ? 'control'
      : 'treatment';

    parsed.searchParams.set('utm_source', 'xworktech_content');
    parsed.searchParams.set('utm_medium', 'house_ad');
    parsed.searchParams.set('utm_campaign', creativeId);
    if (articlePath) {
      parsed.searchParams.set('xw_src_path', articlePath);
    }
    parsed.searchParams.set('xw_ad_card', creativeId);
    parsed.searchParams.set('xw_exp_group', expGroup);

    return isRelative ? parsed.pathname + parsed.search + parsed.hash : parsed.toString();
  }

  function resolveLocalizedCreative(creative, lang) {
    var isZh = typeof lang === 'string' && lang.toLowerCase().indexOf('zh') === 0;
    return {
      id: creative.id || 'house',
      title: isZh
        ? (creative.titleZh || creative.title || '')
        : (creative.title || creative.titleZh || ''),
      description: isZh
        ? (creative.descriptionZh || creative.description || '')
        : (creative.description || creative.descriptionZh || ''),
      ctaText: isZh
        ? (creative.ctaTextZh || creative.ctaText || '免费体验')
        : (creative.ctaText || creative.ctaTextZh || 'Free Trial'),
    };
  }

  function buildEthicalAdsKeywords(configKeywords, articleTags) {
    var merged = normalizeTokens(configKeywords).concat(normalizeTokens(articleTags));
    var seen = {};
    var out = [];
    for (var i = 0; i < merged.length; i += 1) {
      if (!seen[merged[i]]) {
        seen[merged[i]] = true;
        out.push(merged[i]);
      }
    }
    return out.slice(0, 10).join('|');
  }

  function createCardHeader(meta, onDismiss) {
    var isZh = meta.lang.indexOf('zh') === 0;
    var header = document.createElement('div');
    header.className = 'xw-ad-card__meta';

    var sponsored = document.createElement('span');
    sponsored.className = 'xw-ad-card__badge';
    sponsored.textContent = isZh ? '赞助 · XWork' : 'Sponsored · XWork';
    header.appendChild(sponsored);

    var dismissLabel = isZh ? '关闭' : 'Dismiss';
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'xw-ad-card__dismiss';
    btn.setAttribute('data-xw-ad-dismiss', '');
    btn.setAttribute('aria-label', dismissLabel);
    btn.title = dismissLabel;
    btn.textContent = '×';
    btn.addEventListener('click', function (ev) {
      if (ev && typeof ev.preventDefault === 'function') ev.preventDefault();
      if (typeof onDismiss === 'function') onDismiss();
    });
    header.appendChild(btn);

    return header;
  }

  function unmountAdSlot(slot, meta, decision, creativeId, cleanupFn) {
    if (typeof cleanupFn === 'function') {
      try {
        cleanupFn();
      } catch (e) {
        // Ignore cleanup errors.
      }
    }
    slot.innerHTML = '';
    slot.hidden = true;
    slot.dataset.xwAdDismissed = '1';
    recordDismissCooldown(getSafeLocalStorage(), Date.now());
    emitGa4Event('house_ad_dismiss', {
      creative_id: creativeId || decision.effectiveMode || 'house',
      ad_provider: decision.adProvider,
      page_type: meta.pageType,
      article_path: meta.articlePath,
      visitor_tier: decision.visitorTier,
      experiment_group: decision.experimentGroup,
    });
  }

  function createFooter(config, meta, decision, currentHref) {
    var isZh = meta.lang.indexOf('zh') === 0;
    var footer = document.createElement('div');
    footer.className = 'xw-ad-card__footer';

    var cta = config.adFreeCta;
    if (cta && cta.enabled === true && isSafeUrl(cta.href)) {
      var ctaLink = document.createElement('a');
      ctaLink.className = 'xw-ad-card__adfree';
      ctaLink.href = cta.href.trim();
      if (/^https:\/\//i.test(ctaLink.href)) {
        ctaLink.target = '_blank';
        ctaLink.rel = 'noopener';
      }
      ctaLink.textContent = isZh
        ? (cta.textZh || cta.text || '订阅会员，享无广告阅读 →')
        : (cta.text || cta.textZh || 'Subscribe for ad-free reading →');
      ctaLink.addEventListener('click', function () {
        emitGa4Event('ad_free_cta_click', {
          domain: meta.domain,
          page_type: meta.pageType,
          article_path: meta.articlePath,
          visitor_tier: decision.visitorTier,
          experiment_group: decision.experimentGroup,
        });
      });
      footer.appendChild(ctaLink);
    }

    var syncLink = document.createElement('a');
    syncLink.className = 'xw-ad-card__sync';
    syncLink.href = buildSyncHandoffUrl(currentHref);
    syncLink.textContent = isZh ? '已订阅？同步无广告状态' : 'Paid member? Sync ad-free';
    footer.appendChild(syncLink);

    return footer;
  }

  function attachImpressionObserver(slot, meta, decision, effectiveMode, creativeId) {
    if (slot.dataset.xwAdImpressionBound === '1') return function () {};
    slot.dataset.xwAdImpressionBound = '1';

    var fired = false;
    var timer = null;
    var observer = null;
    var eventName = effectiveMode === 'house' ? 'house_ad_impression' : 'ad_impression';

    function cancel() {
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      if (observer) {
        observer.disconnect();
        observer = null;
      }
    }

    function fire() {
      if (fired || slot.hidden || slot.dataset.xwAdDismissed === '1') return;
      fired = true;
      emitGa4Event(eventName, {
        domain: meta.domain,
        page_type: meta.pageType,
        article_path: meta.articlePath,
        device_category: 'desktop',
        ad_provider: decision.adProvider,
        effective_mode: effectiveMode,
        visitor_tier: decision.visitorTier,
        experiment_group: decision.experimentGroup,
        creative_id: creativeId || effectiveMode,
      });
    }

    if (typeof window === 'undefined' || !window.IntersectionObserver) {
      timer = setTimeout(fire, IMPRESSION_MIN_MS);
      return cancel;
    }

    observer = new IntersectionObserver(
      function (entries) {
        for (var i = 0; i < entries.length; i += 1) {
          var entry = entries[i];
          if (entry.isIntersecting && entry.intersectionRatio >= IMPRESSION_MIN_RATIO) {
            if (!timer && !fired) {
              timer = setTimeout(function () {
                timer = null;
                fire();
                cancel();
              }, IMPRESSION_MIN_MS);
            }
          } else if (timer) {
            clearTimeout(timer);
            timer = null;
          }
        }
      },
      { threshold: [IMPRESSION_MIN_RATIO] },
    );

    observer.observe(slot);
    return cancel;
  }

  function renderHouseAd(slot, config, meta, decision, currentHref) {
    if (slot.dataset.xwAdDismissed === '1') {
      slot.innerHTML = '';
      slot.hidden = true;
      return false;
    }
    var creative = selectHouseAd(config.houseAds, meta.articleTags, meta.articlePath);
    if (!creative) {
      slot.innerHTML = '';
      slot.hidden = true;
      return false;
    }

    var localized = resolveLocalizedCreative(creative, meta.lang);
    var attributedHref = appendClgAttributionParams(creative.href, {
      creativeId: localized.id,
      articlePath: meta.articlePath,
      experimentGroup: decision.experimentGroup,
    });
    var cleanTargetUrl = stripQueryAndHash(creative.href);

    slot.innerHTML = '';

    var card = document.createElement('div');
    card.className = 'xw-ad-card xw-ad-card--house';
    card.dataset.adCreativeId = localized.id;

    var cancelImpression = null;
    card.appendChild(
      createCardHeader(meta, function () {
        unmountAdSlot(slot, meta, decision, localized.id, cancelImpression);
      }),
    );

    var onCreativeClick = function () {
      emitGa4Event('house_ad_click', {
        creative_id: localized.id,
        target_url: cleanTargetUrl,
        page_type: meta.pageType,
        article_path: meta.articlePath,
        domain: meta.domain,
        visitor_tier: decision.visitorTier,
        experiment_group: decision.experimentGroup,
      });
    };

    var isExternal = /^https:\/\//i.test(attributedHref);

    if (creative.imageUrl && isSafeUrl(creative.imageUrl)) {
      var imgLink = document.createElement('a');
      imgLink.className = 'xw-ad-card__media';
      imgLink.href = attributedHref;
      if (isExternal) {
        imgLink.target = '_blank';
        imgLink.rel = 'noopener sponsored';
      }
      imgLink.addEventListener('click', onCreativeClick);

      var img = document.createElement('img');
      img.className = 'xw-ad-card__img';
      img.src = creative.imageUrl.trim();
      img.alt = localized.title;
      img.loading = 'lazy';
      img.decoding = 'async';
      imgLink.appendChild(img);
      card.appendChild(imgLink);
    }

    var body = document.createElement('div');
    body.className = 'xw-ad-card__body';

    var titleEl = document.createElement('a');
    titleEl.className = 'xw-ad-card__title';
    titleEl.href = attributedHref;
    if (isExternal) {
      titleEl.target = '_blank';
      titleEl.rel = 'noopener sponsored';
    }
    titleEl.textContent = localized.title;
    titleEl.addEventListener('click', onCreativeClick);
    body.appendChild(titleEl);

    if (localized.description) {
      var descEl = document.createElement('p');
      descEl.className = 'xw-ad-card__desc';
      descEl.textContent = localized.description;
      body.appendChild(descEl);
    }

    var ctaEl = document.createElement('a');
    ctaEl.className = 'xw-ad-card__cta';
    ctaEl.href = attributedHref;
    if (isExternal) {
      ctaEl.target = '_blank';
      ctaEl.rel = 'noopener sponsored';
    }
    ctaEl.textContent = localized.ctaText;
    ctaEl.addEventListener('click', onCreativeClick);
    body.appendChild(ctaEl);

    card.appendChild(body);
    card.appendChild(createFooter(config, meta, decision, currentHref));

    slot.appendChild(card);
    slot.dataset.adEffectiveMode = 'house';
    slot.hidden = false;
    cancelImpression = attachImpressionObserver(slot, meta, decision, 'house', localized.id);
    return true;
  }

  function renderEthicalAds(slot, config, meta, decision, currentHref) {
    var eaCfg = config.ethicalAds || {};
    var publisherId = typeof eaCfg.publisherId === 'string' ? eaCfg.publisherId.trim() : '';
    if (!publisherId) {
      return renderHouseAd(slot, config, meta, decision, currentHref);
    }

    slot.innerHTML = '';
    var wrap = document.createElement('div');
    wrap.className = 'xw-ad-card xw-ad-card--network xw-ad-card--ethicalads';

    var settled = false;
    var fallbackTimer = null;
    var cancelImpression = null;

    wrap.appendChild(
      createCardHeader(meta, function () {
        settled = true;
        if (fallbackTimer) {
          clearTimeout(fallbackTimer);
          fallbackTimer = null;
        }
        unmountAdSlot(slot, meta, decision, 'ethicalads', cancelImpression);
      }),
    );

    var eaHost = document.createElement('div');
    eaHost.setAttribute('data-ea-publisher', publisherId);
    eaHost.setAttribute('data-ea-type', eaCfg.adType === 'text' ? 'text' : 'image');
    var keywords = buildEthicalAdsKeywords(eaCfg.keywords, meta.articleTags);
    if (keywords) {
      eaHost.setAttribute('data-ea-keywords', keywords);
    }
    wrap.appendChild(eaHost);
    wrap.appendChild(createFooter(config, meta, decision, currentHref));
    slot.appendChild(wrap);
    slot.dataset.adEffectiveMode = 'ethicalads';
    slot.hidden = false;

    function triggerFallback() {
      if (settled || slot.dataset.xwAdDismissed === '1') return;
      settled = true;
      if (fallbackTimer) {
        clearTimeout(fallbackTimer);
        fallbackTimer = null;
      }
      renderHouseAd(slot, config, meta, decision, currentHref);
    }

    function checkFilled() {
      if (settled || slot.dataset.xwAdDismissed === '1') return false;
      var hasFill =
        eaHost.classList.contains('loaded') &&
        (eaHost.querySelector('a, img, .ea-content') !== null || eaHost.offsetHeight >= 40);
      if (hasFill) {
        settled = true;
        if (fallbackTimer) {
          clearTimeout(fallbackTimer);
          fallbackTimer = null;
        }
        cancelImpression = attachImpressionObserver(slot, meta, decision, 'ethicalads', 'ethicalads');
        return true;
      }
      return false;
    }

    eaHost.addEventListener('ea-loaded', function () {
      if (!checkFilled()) {
        triggerFallback();
      }
    });

    fallbackTimer = setTimeout(function () {
      if (!checkFilled()) {
        triggerFallback();
      }
    }, NETWORK_FALLBACK_TIMEOUT_MS);

    if (window.ethicalads && typeof window.ethicalads.load === 'function') {
      try {
        window.ethicalads.load();
      } catch (e) {
        triggerFallback();
      }
      return true;
    }

    var script = document.createElement('script');
    script.async = true;
    script.src = 'https://media.ethicalads.io/media/client/ethicalads.min.js';
    script.onerror = triggerFallback;
    document.head.appendChild(script);
    return true;
  }

  function renderCarbonAds(slot, config, meta, decision, currentHref) {
    var carbonCfg = config.carbonAds || {};
    var serveId = typeof carbonCfg.serveId === 'string' ? carbonCfg.serveId.trim() : '';
    var placement = typeof carbonCfg.placement === 'string' ? carbonCfg.placement.trim() : '';
    if (!serveId || !placement) {
      return renderHouseAd(slot, config, meta, decision, currentHref);
    }

    slot.innerHTML = '';
    var wrap = document.createElement('div');
    wrap.className = 'xw-ad-card xw-ad-card--network xw-ad-card--carbon';

    var settled = false;
    var fallbackTimer = null;
    var cancelImpression = null;

    wrap.appendChild(
      createCardHeader(meta, function () {
        settled = true;
        if (fallbackTimer) {
          clearTimeout(fallbackTimer);
          fallbackTimer = null;
        }
        unmountAdSlot(slot, meta, decision, 'carbon', cancelImpression);
      }),
    );

    var carbonHost = document.createElement('div');
    carbonHost.className = 'xw-ad-network__host';
    wrap.appendChild(carbonHost);
    wrap.appendChild(createFooter(config, meta, decision, currentHref));
    slot.appendChild(wrap);
    slot.dataset.adEffectiveMode = 'carbon';
    slot.hidden = false;

    function triggerFallback() {
      if (settled || slot.dataset.xwAdDismissed === '1') return;
      settled = true;
      if (fallbackTimer) {
        clearTimeout(fallbackTimer);
        fallbackTimer = null;
      }
      renderHouseAd(slot, config, meta, decision, currentHref);
    }

    fallbackTimer = setTimeout(function () {
      if (settled || slot.dataset.xwAdDismissed === '1') return;
      var carbonEl = carbonHost.querySelector('#carbonads, .carbon-wrap');
      if (carbonEl && carbonEl.offsetHeight >= 40) {
        settled = true;
        cancelImpression = attachImpressionObserver(slot, meta, decision, 'carbon', 'carbon');
      } else {
        triggerFallback();
      }
    }, NETWORK_FALLBACK_TIMEOUT_MS);

    var script = document.createElement('script');
    script.async = true;
    script.id = '_carbonads_js';
    script.src =
      'https://cdn.carbonads.com/carbon.js?serve=' +
      encodeURIComponent(serveId) +
      '&placement=' +
      encodeURIComponent(placement);
    script.onerror = triggerFallback;
    carbonHost.appendChild(script);
    return true;
  }

  function renderAdSense(slot, config, meta, decision, currentHref) {
    var adsenseCfg = config.adsense || {};
    var clientId = typeof adsenseCfg.clientId === 'string' ? adsenseCfg.clientId.trim() : '';
    var slotId = typeof adsenseCfg.slotId === 'string' ? adsenseCfg.slotId.trim() : '';
    if (!clientId || !slotId) {
      return renderHouseAd(slot, config, meta, decision, currentHref);
    }

    slot.innerHTML = '';
    var wrap = document.createElement('div');
    wrap.className = 'xw-ad-card xw-ad-card--network xw-ad-card--adsense';

    var settled = false;
    var fallbackTimer = null;
    var cancelImpression = null;

    wrap.appendChild(
      createCardHeader(meta, function () {
        settled = true;
        if (fallbackTimer) {
          clearTimeout(fallbackTimer);
          fallbackTimer = null;
        }
        unmountAdSlot(slot, meta, decision, 'adsense', cancelImpression);
      }),
    );

    var ins = document.createElement('ins');
    ins.className = 'adsbygoogle';
    ins.style.display = 'block';
    ins.style.minHeight = '250px';
    ins.setAttribute('data-ad-client', clientId);
    ins.setAttribute('data-ad-slot', slotId);
    ins.setAttribute('data-ad-format', 'rectangle');
    ins.setAttribute('data-full-width-responsive', 'false');

    wrap.appendChild(ins);
    wrap.appendChild(createFooter(config, meta, decision, currentHref));
    slot.appendChild(wrap);
    slot.dataset.adEffectiveMode = 'adsense';
    slot.hidden = false;

    function triggerFallback() {
      if (settled || slot.dataset.xwAdDismissed === '1') return;
      settled = true;
      if (fallbackTimer) {
        clearTimeout(fallbackTimer);
        fallbackTimer = null;
      }
      renderHouseAd(slot, config, meta, decision, currentHref);
    }

    fallbackTimer = setTimeout(function () {
      if (settled || slot.dataset.xwAdDismissed === '1') return;
      var status = ins.getAttribute('data-ad-status');
      var hasIframe = ins.querySelector('iframe') !== null;
      if (status !== 'unfilled' && hasIframe && ins.offsetHeight >= 50) {
        settled = true;
        cancelImpression = attachImpressionObserver(slot, meta, decision, 'adsense', 'adsense');
      } else {
        triggerFallback();
      }
    }, NETWORK_FALLBACK_TIMEOUT_MS);

    function pushUnit() {
      try {
        (window.adsbygoogle = window.adsbygoogle || []).push({});
      } catch (e) {
        triggerFallback();
      }
    }

    var existing = document.querySelector('script[data-xw-adsense-sdk]');
    if (existing) {
      pushUnit();
      return true;
    }

    var script = document.createElement('script');
    script.async = true;
    script.crossOrigin = 'anonymous';
    script.setAttribute('data-xw-adsense-sdk', '1');
    script.src =
      'https://pagead2.googlesyndication.com/pagead/js/adsbygoogle.js?client=' +
      encodeURIComponent(clientId);
    script.onload = pushUnit;
    script.onerror = triggerFallback;
    document.head.appendChild(script);
    return true;
  }

  function fetchAdsConfig(endpoint, fetchFn) {
    var fetcher = typeof fetchFn === 'function' ? fetchFn : window.fetch.bind(window);
    var controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
    var timer = controller
      ? setTimeout(function () {
          controller.abort();
        }, CONFIG_FETCH_TIMEOUT_MS)
      : null;

    var opts = { credentials: 'same-origin', headers: { Accept: 'application/json' } };
    if (controller) opts.signal = controller.signal;

    return fetcher(endpoint, opts)
      .then(function (resp) {
        if (timer) clearTimeout(timer);
        if (!resp || !resp.ok) return null;
        return resp.json();
      })
      .catch(function () {
        if (timer) clearTimeout(timer);
        return null;
      });
  }

  function boot() {
    if (typeof window === 'undefined' || typeof document === 'undefined' || !window.fetch) {
      return;
    }
    var slot = document.querySelector('[data-xw-ad-slot]');
    if (!slot) return;

    // Defense-in-depth: never render on /docs/* or mobile/tablet (< 1200px).
    var pathname = (window.location && window.location.pathname) || '';
    if (pathname.indexOf('/docs/') === 0 || pathname === '/docs') return;

    var isDesktop =
      typeof window.matchMedia === 'function'
        ? window.matchMedia('(min-width: ' + MIN_DESKTOP_WIDTH + 'px)').matches
        : (window.innerWidth || 0) >= MIN_DESKTOP_WIDTH;
    if (!isDesktop) return;

    var section = slot.getAttribute('data-ad-section') || '';
    if (!VALID_SECTIONS[section]) return;

    // Respect 24h reader dismissal cooldown: do not fetch config or load any ad scripts.
    if (isDismissedCooldownActive(getSafeLocalStorage(), Date.now())) {
      slot.innerHTML = '';
      slot.hidden = true;
      return;
    }

    var endpoint = '/' + section + '/_api/ads-config';
    var meta = {
      domain: (window.location && window.location.hostname) || 'xworktech.com',
      pageType: slot.getAttribute('data-page-type') || '',
      articlePath: stripQueryAndHash(slot.getAttribute('data-article-path') || pathname),
      articleTags: slot.getAttribute('data-article-tags') || '',
      lang: (slot.getAttribute('data-lang') || document.documentElement.lang || 'zh').toLowerCase(),
    };

    fetchAdsConfig(endpoint).then(function (config) {
      if (!config || typeof config !== 'object') return;
      var nowSec = Math.floor(Date.now() / 1000);
      var tier = parseAdTierCookie(document.cookie || '', nowSec);
      var storage = getSafeLocalStorage();
      var bucket = getOrCreateExperimentBucket(storage);
      var viewportWidth = isDesktop ? MIN_DESKTOP_WIDTH : 0;

      var decision = evaluateAdPolicy({
        config: config,
        tier: tier,
        bucket: bucket,
        viewportWidth: viewportWidth,
        dismissed: isDismissedCooldownActive(storage, Date.now()),
      });

      if (decision.shouldTrackEvaluation) {
        emitGa4Event('ad_slot_evaluated', {
          domain: meta.domain,
          page_type: meta.pageType,
          article_path: meta.articlePath,
          device_category: 'desktop',
          ad_provider: decision.adProvider,
          effective_mode: decision.effectiveMode,
          visitor_tier: decision.visitorTier,
          experiment_group: decision.experimentGroup,
        });
      }

      if (!decision.shouldRender) {
        slot.innerHTML = '';
        slot.hidden = true;
        return;
      }

      var currentHref = (window.location && window.location.href) || ('https://' + meta.domain + meta.articlePath);

      if (decision.effectiveMode === 'ethicalads') {
        renderEthicalAds(slot, config, meta, decision, currentHref);
      } else if (decision.effectiveMode === 'carbon') {
        renderCarbonAds(slot, config, meta, decision, currentHref);
      } else if (decision.effectiveMode === 'adsense') {
        renderAdSense(slot, config, meta, decision, currentHref);
      } else {
        renderHouseAd(slot, config, meta, decision, currentHref);
      }
    });
  }

  return {
    MIN_DESKTOP_WIDTH: MIN_DESKTOP_WIDTH,
    COOKIE_NAME: COOKIE_NAME,
    BUCKET_STORAGE_KEY: BUCKET_STORAGE_KEY,
    DISMISS_STORAGE_KEY: DISMISS_STORAGE_KEY,
    DISMISS_COOLDOWN_MS: DISMISS_COOLDOWN_MS,
    isSafeUrl: isSafeUrl,
    stripQueryAndHash: stripQueryAndHash,
    parseAdTierCookie: parseAdTierCookie,
    getSafeLocalStorage: getSafeLocalStorage,
    getOrCreateExperimentBucket: getOrCreateExperimentBucket,
    isDismissedCooldownActive: isDismissedCooldownActive,
    recordDismissCooldown: recordDismissCooldown,
    evaluateAdPolicy: evaluateAdPolicy,
    selectHouseAd: selectHouseAd,
    buildGa4EventPayload: buildGa4EventPayload,
    emitGa4Event: emitGa4Event,
    buildSyncHandoffUrl: buildSyncHandoffUrl,
    appendClgAttributionParams: appendClgAttributionParams,
    resolveLocalizedCreative: resolveLocalizedCreative,
    buildEthicalAdsKeywords: buildEthicalAdsKeywords,
    boot: boot,
  };
});
