import assert from "node:assert/strict";
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const nav = require("../oink-shared/assets/js/account-tier-nav.js");

const VALID_HEX_SIG = "0123456789abcdef".repeat(4);

test("parseAccountTierCookie reads xw_ad_tier (never session) and enforces expiry & format", () => {
  assert.equal(nav.COOKIE_NAME, "xw_ad_tier");
  assert.equal(nav.COOKIE_NAME.includes("session"), false);

  const now = 1800000000;
  assert.equal(nav.parseAccountTierCookie(`foo=bar; xw_ad_tier=paid.${now + 3600}.${VALID_HEX_SIG}`, now), "paid");
  assert.equal(nav.parseAccountTierCookie(`xw_ad_tier=free.${now + 60}.${VALID_HEX_SIG}`, now), "free");
  assert.equal(nav.parseAccountTierCookie(`xw_ad_tier=guest.${now + 60}.${VALID_HEX_SIG}`, now), "guest");

  // Expired / invalid / wrong cookie name -> guest
  assert.equal(nav.parseAccountTierCookie(`xw_ad_tier=paid.${now}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(nav.parseAccountTierCookie(`xw_ad_tier=paid.${now - 1}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(nav.parseAccountTierCookie(`xw_ad_tier=root.${now + 3600}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(nav.parseAccountTierCookie(`xc_session=paid.${now + 3600}.${VALID_HEX_SIG}`, now), "guest");
  assert.equal(nav.parseAccountTierCookie("", now), "guest");
});

test("buildSignInHandoffUrl includes return_to and prompt=login", () => {
  assert.equal(
    nav.buildSignInHandoffUrl("https://xworktech.com/docs/xworkmate/quick-start/"),
    "https://console.svc.plus/api/auth/ad-tier-handoff?return_to=https%3A%2F%2Fxworktech.com%2Fdocs%2Fxworkmate%2Fquick-start%2F&prompt=login",
  );
  assert.equal(
    nav.buildSignInHandoffUrl("https://xworktech.com/blogs/05-data-ai/demo/?ref=nav"),
    "https://console.svc.plus/api/auth/ad-tier-handoff?return_to=https%3A%2F%2Fxworktech.com%2Fblogs%2F05-data-ai%2Fdemo%2F%3Fref%3Dnav&prompt=login",
  );
});

test("buildTierClearUrl builds section-scoped clear URL and blocks unsafe return_to", () => {
  assert.equal(
    nav.buildTierClearUrl("docs", "/docs/xworkmate/guide/"),
    "/docs/_api/ad-tier/clear?return_to=%2Fdocs%2Fxworkmate%2Fguide%2F",
  );
  assert.equal(
    nav.buildTierClearUrl("blogs", "/blogs/05-data-ai/post/"),
    "/blogs/_api/ad-tier/clear?return_to=%2Fblogs%2F05-data-ai%2Fpost%2F",
  );
  assert.equal(
    nav.buildTierClearUrl("ebooks", "/ebooks/it-history/ch-01/"),
    "/ebooks/_api/ad-tier/clear?return_to=%2Febooks%2Fit-history%2Fch-01%2F",
  );

  // Unsafe external/non-content return_to falls back to section root
  assert.equal(
    nav.buildTierClearUrl("docs", "https://evil.com/docs/"),
    "/docs/_api/ad-tier/clear?return_to=%2Fdocs%2F",
  );
  assert.equal(
    nav.buildTierClearUrl("blogs", "//evil.com/blogs/"),
    "/blogs/_api/ad-tier/clear?return_to=%2Fblogs%2F",
  );
  assert.equal(
    nav.buildTierClearUrl("ebooks", "/panel/settings"),
    "/ebooks/_api/ad-tier/clear?return_to=%2Febooks%2F",
  );
});

test("getNavModel renders localized guest/free/paid pills cleanly", () => {
  const guestZh = nav.getNavModel("guest", {
    lang: "zh",
    section: "docs",
    currentHref: "https://xworktech.com/docs/guide/",
    currentPath: "/docs/guide/",
  });
  assert.equal(guestZh.label, "登录");
  assert.equal(guestZh.external, false);
  assert.equal(guestZh.clearHref, "");
  assert.ok(guestZh.href.includes("prompt=login"));

  const guestEn = nav.getNavModel("guest", {
    lang: "en",
    section: "blogs",
    currentHref: "https://xworktech.com/blogs/en/post/",
    currentPath: "/blogs/en/post/",
  });
  assert.equal(guestEn.label, "Sign in");

  const freeZh = nav.getNavModel("free", {
    lang: "zh",
    section: "blogs",
    currentHref: "https://xworktech.com/blogs/post/",
    currentPath: "/blogs/post/",
  });
  assert.equal(freeZh.label, "已登录");
  assert.equal(freeZh.href, "https://console.svc.plus/panel");
  assert.equal(freeZh.clearLabel, "退出");
  assert.equal(freeZh.clearHref, "/blogs/_api/ad-tier/clear?return_to=%2Fblogs%2Fpost%2F");

  const freeEn = nav.getNavModel("free", {
    lang: "en",
    section: "docs",
    currentHref: "https://xworktech.com/docs/en/",
    currentPath: "/docs/en/",
  });
  assert.equal(freeEn.label, "Signed in");
  assert.equal(freeEn.clearLabel, "Sign out");

  const paidZh = nav.getNavModel("paid", {
    lang: "zh",
    section: "ebooks",
    currentHref: "https://xworktech.com/ebooks/it-history/ch-01/",
    currentPath: "/ebooks/it-history/ch-01/",
  });
  assert.equal(paidZh.label, "Pro · 无广告");
  assert.equal(paidZh.href, "https://console.svc.plus/panel");
  assert.equal(paidZh.clearHref, "/ebooks/_api/ad-tier/clear?return_to=%2Febooks%2Fit-history%2Fch-01%2F");

  const paidEn = nav.getNavModel("paid", {
    lang: "en",
    section: "docs",
    currentHref: "https://xworktech.com/docs/en/",
    currentPath: "/docs/en/",
  });
  assert.equal(paidEn.label, "Pro · Ad-Free");
});

test("account-tier-nav.js contains zero ad-slot markers so /docs/ verify_no_ad_leakage stays strict", () => {
  const dir = path.dirname(fileURLToPath(import.meta.url));
  const src = fs.readFileSync(path.resolve(dir, "../oink-shared/assets/js/account-tier-nav.js"), "utf8");
  assert.equal(src.includes("data-xw-ad-slot"), false);
  assert.equal(src.includes("sidebar-ads"), false);
  assert.equal(src.toLowerCase().includes("session"), false);
});
