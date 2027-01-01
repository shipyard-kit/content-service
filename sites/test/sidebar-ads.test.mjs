import assert from "node:assert/strict";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ads = require("../oink-shared/assets/js/sidebar-ads.js");

const VALID_HEX_SIG = "0123456789abcdef".repeat(4);

const BASE_CONFIG = {
  provider: "ethicalads",
  killSwitch: false,
  holdoutPercent: 10,
  ethicalAds: {
    publisherId: "xworktech",
    adType: "image",
    keywords: ["ai", "devops"],
  },
  carbonAds: {
    serveId: "CESDK2QW",
    placement: "xworktechcom",
  },
  adsense: {
    clientId: "ca-pub-1234567890",
    slotId: "9876543210",
  },
  houseAds: [
    {
      id: "xworkmate-workspace",
      enabled: true,
      title: "XWorkmate",
      titleZh: "XWorkmate",
      description: "Cross-platform AI workspace for multi-agent workflows, DeepSeek & local/remote gateways.",
      descriptionZh: "跨平台 AI 工作空间，支持多 Agent 协作、DeepSeek 与本地/远程网关。",
      ctaText: "Free Trial",
      ctaTextZh: "免费体验",
      href: "https://xworktech.com/products/xworkmate",
      imageUrl: "/marketing/xworkmate/desktop-overview.webp",
      tags: ["ai", "ai-native", "agent", "deepseek", "dsh", "llm", "mcp", "workspace", "xworkmate"],
    },
    {
      id: "xconnect-network",
      enabled: true,
      title: "XConnect",
      titleZh: "XConnect",
      description: "Open-source AI connectivity accelerator & self-hostable zero-trust overlay network.",
      descriptionZh: "开源 AI 连接加速与可自托管零信任组网，覆盖桌面与移动端。",
      ctaText: "Free Trial",
      ctaTextZh: "免费体验",
      href: "https://xworktech.com/products/xconnect",
      imageUrl: "/marketing/xconnect/homepage.png",
      tags: ["network", "devops", "remote", "vpn", "zero-trust", "xray", "fluxgate", "proxy", "selfhosted", "xconnect"],
    },
    {
      id: "xwork-suite",
      enabled: true,
      title: "XWork Suite",
      titleZh: "XWork 产品套件",
      description: "Cloud-neutral AI workspace, GitOps delivery & enterprise infrastructure suite.",
      descriptionZh: "云中立 AI 工作空间、GitOps 交付与企业级基础设施套件。",
      ctaText: "Free Sign Up",
      ctaTextZh: "免费注册",
      href: "https://xworktech.com/products/open-platform",
      imageUrl: "/marketing/xworkmate-suite-hero.png",
      tags: ["enterprise", "data", "infrastructure", "gitops", "iac", "observability", "cloud", "postgres", "kubernetes", "security"],
    },
  ],
  adFreeCta: {
    enabled: true,
    text: "Subscribe for ad-free reading →",
    textZh: "订阅会员，享无广告阅读 →",
    href: "https://console.svc.plus/panel/subscription",
  },
  version: 1,
  updatedAt: "2027-01-01T00:00:00Z",
};

test("isSafeUrl accepts only https:// and safe relative / paths", () => {
  assert.equal(ads.isSafeUrl("https://xworktech.com/products/xworkmate"), true);
  assert.equal(ads.isSafeUrl("/marketing/xworkmate/desktop-overview.webp"), true);
  assert.equal(ads.isSafeUrl("http://xworktech.com/insecure"), false);
  assert.equal(ads.isSafeUrl("//evil.com/phish"), false);
  assert.equal(ads.isSafeUrl("javascript:alert(1)"), false);
  assert.equal(ads.isSafeUrl("data:text/html,<script>alert(1)</script>"), false);
  assert.equal(ads.isSafeUrl("/\\evil.com"), false);
  assert.equal(ads.isSafeUrl(""), false);
  assert.equal(ads.isSafeUrl(null), false);
});

test("parseAdTierCookie reads xw_ad_tier (never session), verifies expiry & format", () => {
  assert.equal(ads.COOKIE_NAME, "xw_ad_tier");
  assert.equal(ads.COOKIE_NAME.includes("session"), false);

  const now = 1800000000;
  assert.equal(ads.parseAdTierCookie(`foo=bar; xw_ad_tier=paid.${now + 3600}.${VALID_HEX_SIG}`, now), "paid");
  assert.equal(ads.parseAdTierCookie(`xw_ad_tier=free.${now + 60}.${VALID_HEX_SIG}`, now), "free");
  assert.equal(ads.parseAdTierCookie(`xw_ad_tier=guest.${now + 60}.${VALID_HEX_SIG}`, now), "guest");

  // Expired or malformed -> guest
  assert.equal(ads.parseAdTierCookie(`xw_ad_tier=paid.${now}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(ads.parseAdTierCookie(`xw_ad_tier=paid.${now - 10}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(ads.parseAdTierCookie(`xw_ad_tier=admin.${now + 3600}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(ads.parseAdTierCookie(`xw_ad_tier=paid.${now + 3600}.shorthex`, now), "guest");
  assert.equal(ads.parseAdTierCookie(`xc_session=paid.${now + 3600}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(ads.parseAdTierCookie("", now), "guest");
});

test("evaluateAdPolicy enforces strict 3-tier matrix, fail-closed off/killSwitch, mobile gate, and holdout", () => {
  // Mobile (< 1200px) -> never render
  const mobile = ads.evaluateAdPolicy({ config: BASE_CONFIG, tier: "guest", bucket: 50, viewportWidth: 1199 });
  assert.equal(mobile.shouldRender, false);
  assert.equal(mobile.reason, "mobile_viewport");

  // Fail-closed: missing / unavailable / killSwitch / off
  for (const cfg of [
    null,
    { provider: "off", killSwitch: true, available: false },
    { ...BASE_CONFIG, killSwitch: true, provider: "ethicalads" },
    { ...BASE_CONFIG, killSwitch: false, provider: "off" },
  ]) {
    const res = ads.evaluateAdPolicy({ config: cfg, tier: "guest", bucket: 50, viewportWidth: 1440 });
    assert.equal(res.shouldRender, false);
    assert.equal(res.shouldTrackEvaluation, false);
    assert.equal(res.effectiveMode, "off");
  }

  // Tier 2 (Paid Subscriber): ZERO ads (no 3rd-party, no House Ad)
  const paid = ads.evaluateAdPolicy({ config: BASE_CONFIG, tier: "paid", bucket: 50, viewportWidth: 1440 });
  assert.equal(paid.shouldRender, false);
  assert.equal(paid.effectiveMode, "off");
  assert.equal(paid.experimentGroup, "paid_ad_free");
  assert.equal(paid.shouldTrackEvaluation, true);

  // Tier 1 (Logged-in Free): House Ad ONLY — NEVER loads 3rd-party scripts!
  for (const provider of ["ethicalads", "carbon", "adsense", "house"]) {
    const free = ads.evaluateAdPolicy({
      config: { ...BASE_CONFIG, provider },
      tier: "free",
      bucket: 50,
      viewportWidth: 1440,
    });
    assert.equal(free.shouldRender, true);
    assert.equal(free.effectiveMode, "house");
    assert.equal(free.experimentGroup, "treatment_ad");
  }

  // Tier 0 (Guest): configured provider
  for (const provider of ["house", "ethicalads", "carbon", "adsense"]) {
    const guest = ads.evaluateAdPolicy({
      config: { ...BASE_CONFIG, provider },
      tier: "guest",
      bucket: 50,
      viewportWidth: 1440,
    });
    assert.equal(guest.shouldRender, true);
    assert.equal(guest.effectiveMode, provider);
    assert.equal(guest.experimentGroup, "treatment_ad");
  }

  // Holdout control group (holdoutPercent = 10 -> buckets 0..9 suppressed, 10..99 eligible)
  const holdout = ads.evaluateAdPolicy({ config: BASE_CONFIG, tier: "guest", bucket: 9, viewportWidth: 1440 });
  assert.equal(holdout.shouldRender, false);
  assert.equal(holdout.effectiveMode, "off");
  assert.equal(holdout.experimentGroup, "control_no_ad");
  assert.equal(holdout.shouldTrackEvaluation, true);

  const treatment = ads.evaluateAdPolicy({ config: BASE_CONFIG, tier: "guest", bucket: 10, viewportWidth: 1440 });
  assert.equal(treatment.shouldRender, true);
  assert.equal(treatment.experimentGroup, "treatment_ad");

  // Unresolved tier -> fail-closed
  const unresolved = ads.evaluateAdPolicy({ config: BASE_CONFIG, tier: undefined, bucket: 50, viewportWidth: 1440 });
  assert.equal(unresolved.shouldRender, false);
});

test("getOrCreateExperimentBucket persists deterministic anonymous 0..99 integer", () => {
  const map = new Map();
  const storage = {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, v),
  };
  const first = ads.getOrCreateExperimentBucket(storage, () => 0.42);
  assert.equal(first, 42);
  assert.equal(map.get("xw_ad_exp_bucket"), "42");
  // Reuses existing stored bucket instead of calling rng again
  const second = ads.getOrCreateExperimentBucket(storage, () => 0.99);
  assert.equal(second, 42);
});

test("selectHouseAd matches all 3 CLG product cards by topic tags & article path, skips unsafe/disabled creatives", () => {
  // Tag match selects XConnect
  const netMatch = ads.selectHouseAd(BASE_CONFIG.houseAds, "xray,fluxgate", "/blogs/04-infra-platform/gateway/");
  assert.equal(netMatch.id, "xconnect-network");

  // Tag match selects XWork Suite for enterprise/data/infra topics
  const suiteMatch = ads.selectHouseAd(BASE_CONFIG.houseAds, "gitops,observability", "/blogs/03-observability/slo/");
  assert.equal(suiteMatch.id, "xwork-suite");

  // Path match selects XWorkmate
  const aiMatch = ads.selectHouseAd(BASE_CONFIG.houseAds, "", "/blogs/05-data-ai/deepseek-agent-workflow/");
  assert.equal(aiMatch.id, "xworkmate-workspace");

  // No match falls back to first enabled
  const fallback = ads.selectHouseAd(BASE_CONFIG.houseAds, "history", "/ebooks/it-history/ch-01/");
  assert.equal(fallback.id, "xworkmate-workspace");

  // Unsafe javascript: URL creative is skipped
  const safeSelected = ads.selectHouseAd(
    [
      { ...BASE_CONFIG.houseAds[0], href: "javascript:alert(1)" },
      { ...BASE_CONFIG.houseAds[1], enabled: true },
    ],
    "ai,agent",
    "/blogs/05-data-ai/ai/",
  );
  assert.equal(safeSelected.id, "xconnect-network");

  // All disabled -> null (fail-closed)
  assert.equal(
    ads.selectHouseAd(
      BASE_CONFIG.houseAds.map((c) => ({ ...c, enabled: false })),
      "ai",
      "/blogs/05-data-ai/ai/",
    ),
    null,
  );
});

test("appendClgAttributionParams attaches zero-PII CLG UTM & xw_* params cleanly", () => {
  const attributed = ads.appendClgAttributionParams("https://xworktech.com/products/xworkmate", {
    creativeId: "xworkmate-workspace",
    articlePath: "/blogs/05-data-ai/deepseek-agent/?secret=drop#heading",
    experimentGroup: "treatment_ad",
  });
  const parsed = new URL(attributed);
  assert.equal(parsed.origin + parsed.pathname, "https://xworktech.com/products/xworkmate");
  assert.equal(parsed.searchParams.get("utm_source"), "xworktech_content");
  assert.equal(parsed.searchParams.get("utm_medium"), "house_ad");
  assert.equal(parsed.searchParams.get("utm_campaign"), "xworkmate-workspace");
  assert.equal(parsed.searchParams.get("xw_src_path"), "/blogs/05-data-ai/deepseek-agent/");
  assert.equal(parsed.searchParams.get("xw_ad_card"), "xworkmate-workspace");
  assert.equal(parsed.searchParams.get("xw_exp_group"), "treatment");

  // Rejects unsafe URLs
  assert.equal(ads.appendClgAttributionParams("javascript:alert(1)", { creativeId: "x" }), "");
});

test("resolveLocalizedCreative returns bilingual ZH and EN copy", () => {
  const suite = BASE_CONFIG.houseAds[2];
  const zh = ads.resolveLocalizedCreative(suite, "zh-CN");
  assert.equal(zh.title, "XWork 产品套件");
  assert.equal(zh.ctaText, "免费注册");
  const en = ads.resolveLocalizedCreative(suite, "en");
  assert.equal(en.title, "XWork Suite");
  assert.equal(en.ctaText, "Free Sign Up");
});

test("GA4 house_ad_impression and house_ad_click enforce zero-PII allowlists", () => {
  const events = [];
  const mockGtag = (...args) => events.push(args);

  const imp = ads.emitGa4Event(
    "house_ad_impression",
    {
      domain: "xworktech.com",
      page_type: "blog",
      article_path: "/blogs/05-data-ai/demo/?token=leak",
      device_category: "desktop",
      ad_provider: "house",
      effective_mode: "house",
      visitor_tier: "guest",
      experiment_group: "treatment_ad",
      creative_id: "xworkmate-workspace",
      email: "pii@example.com",
    },
    mockGtag,
  );
  assert.equal("email" in imp, false);
  assert.equal(imp.creative_id, "xworkmate-workspace");
  assert.equal(imp.article_path, "/blogs/05-data-ai/demo/");

  const click = ads.emitGa4Event(
    "house_ad_click",
    {
      creative_id: "xworkmate-workspace",
      target_url: "https://xworktech.com/products/xworkmate",
      page_type: "blog",
      article_path: "/blogs/05-data-ai/demo/",
      domain: "xworktech.com",
      visitor_tier: "guest",
      experiment_group: "treatment_ad",
      userId: "u-999",
    },
    mockGtag,
  );
  assert.equal("userId" in click, false);
  assert.equal(click.target_url, "https://xworktech.com/products/xworkmate");
  assert.equal(events.length, 2);
  assert.equal(events[0][1], "house_ad_impression");
  assert.equal(events[1][1], "house_ad_click");
});

test("GA4 event payload enforces zero-PII allowlist and strips query/hash from article_path", () => {
  const captured = [];
  const mockGtag = (...args) => captured.push(args);

  const payload = ads.emitGa4Event(
    "ad_slot_evaluated",
    {
      domain: "xworktech.com",
      page_type: "blog",
      article_path: "/blogs/05-data-ai/demo/?token=secret-pii#section",
      device_category: "desktop",
      ad_provider: "ethicalads",
      effective_mode: "house",
      visitor_tier: "free",
      experiment_group: "treatment_ad",
      // Attempted PII fields that MUST be stripped:
      email: "user@example.com",
      userId: "u-12345",
      user_id: "u-12345",
      username: "alice",
      cookie: "xw_ad_tier=paid.123.abc",
      token: "secret",
    },
    mockGtag,
  );

  assert.deepEqual(payload, {
    domain: "xworktech.com",
    page_type: "blog",
    article_path: "/blogs/05-data-ai/demo/",
    device_category: "desktop",
    ad_provider: "ethicalads",
    effective_mode: "house",
    visitor_tier: "free",
    experiment_group: "treatment_ad",
  });
  assert.equal(captured.length, 1);
  assert.equal(captured[0][0], "event");
  assert.equal(captured[0][1], "ad_slot_evaluated");
  assert.deepEqual(captured[0][2], payload);
  assert.equal("email" in payload, false);
  assert.equal("userId" in payload, false);
  assert.equal("user_id" in payload, false);
  assert.equal("cookie" in payload, false);
});

test("buildSyncHandoffUrl and buildEthicalAdsKeywords produce valid outputs", () => {
  assert.equal(
    ads.buildSyncHandoffUrl("https://xworktech.com/blogs/05-data-ai/demo/"),
    "https://console.svc.plus/api/auth/ad-tier-handoff?return_to=https%3A%2F%2Fxworktech.com%2Fblogs%2F05-data-ai%2Fdemo%2F",
  );
  assert.equal(ads.buildEthicalAdsKeywords(["AI", "devops"], "devops,Cloud,Linux"), "ai|devops|cloud|linux");
});

test("reader dismiss cooldown (24h localStorage) suppresses ads cleanly and emits zero-PII house_ad_dismiss", () => {
  const map = new Map();
  const storage = {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, v),
  };
  const now = 1800000000000;

  assert.equal(ads.DISMISS_STORAGE_KEY, "xw_ad_dismissed_until");
  assert.equal(ads.DISMISS_COOLDOWN_MS, 24 * 60 * 60 * 1000);
  assert.equal(ads.isDismissedCooldownActive(storage, now), false);

  const until = ads.recordDismissCooldown(storage, now);
  assert.equal(until, now + ads.DISMISS_COOLDOWN_MS);
  assert.equal(map.get("xw_ad_dismissed_until"), String(until));

  // Active within 24h, expired at/after 24h
  assert.equal(ads.isDismissedCooldownActive(storage, now + 1000), true);
  assert.equal(ads.isDismissedCooldownActive(storage, until - 1), true);
  assert.equal(ads.isDismissedCooldownActive(storage, until), false);

  // Storage throwing errors never crashes and defaults to false
  const brokenStorage = {
    getItem: () => { throw new Error("blocked"); },
    setItem: () => { throw new Error("blocked"); },
  };
  assert.equal(ads.isDismissedCooldownActive(brokenStorage, now), false);
  assert.equal(ads.recordDismissCooldown(brokenStorage, now), now + ads.DISMISS_COOLDOWN_MS);

  // Strict browser where accessing window.localStorage getter itself throws SecurityError
  const strictWindow = {};
  Object.defineProperty(strictWindow, "localStorage", {
    get() {
      throw new DOMException("The operation is insecure.", "SecurityError");
    },
  });
  assert.equal(ads.getSafeLocalStorage(strictWindow), null);
  assert.equal(ads.isDismissedCooldownActive(ads.getSafeLocalStorage(strictWindow), now), false);
  assert.equal(ads.getOrCreateExperimentBucket(ads.getSafeLocalStorage(strictWindow), () => 0.35), 35);

  // Policy suppresses rendering when dismissed=true
  const decision = ads.evaluateAdPolicy({
    config: BASE_CONFIG,
    tier: "guest",
    bucket: 50,
    viewportWidth: 1440,
    dismissed: true,
  });
  assert.equal(decision.shouldRender, false);
  assert.equal(decision.shouldTrackEvaluation, false);
  assert.equal(decision.effectiveMode, "off");
  assert.equal(decision.reason, "dismissed_cooldown");

  // GA4 house_ad_dismiss strips PII fields
  const events = [];
  const payload = ads.emitGa4Event(
    "house_ad_dismiss",
    {
      creative_id: "xworkmate-workspace",
      ad_provider: "house",
      page_type: "blog",
      article_path: "/blogs/05-data-ai/demo/?token=drop",
      visitor_tier: "guest",
      experiment_group: "treatment_ad",
      email: "reader@example.com",
      userId: "u-42",
    },
    (...args) => events.push(args),
  );
  assert.deepEqual(payload, {
    creative_id: "xworkmate-workspace",
    ad_provider: "house",
    page_type: "blog",
    article_path: "/blogs/05-data-ai/demo/",
    visitor_tier: "guest",
    experiment_group: "treatment_ad",
  });
  assert.equal(events.length, 1);
  assert.equal(events[0][1], "house_ad_dismiss");
});
