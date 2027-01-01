// Public Ads Provider config edge cache & zero-PII first-party ad-tier cookie sync.
//
// Ads config is mounted ONLY under /blogs/_api/* and /ebooks/_api/* (NEVER under /docs/_api/*):
//   GET|HEAD|OPTIONS /blogs/_api/ads-config
//   GET|HEAD|OPTIONS /ebooks/_api/ads-config
//
// Zero-PII first-party account tier cookie sync is mounted across all three content prefixes:
//   GET /{docs,blogs,ebooks}/_api/ad-tier/sync?token=<tier>.<exp>.<hexSig>&return_to=<encodedPath>
//   GET /{docs,blogs,ebooks}/_api/ad-tier/clear?return_to=<encodedPath>

import type { WaitUntilContext } from "./page-stats.ts";

export type AdProvider = "off" | "house" | "ethicalads" | "carbon" | "adsense";
export type AdTier = "guest" | "free" | "paid";

export interface EthicalAdsConfig {
  publisherId: string;
  adType: "image" | "text";
  keywords: string[];
}

export interface CarbonAdsConfig {
  serveId: string;
  placement: string;
}

export interface AdSenseConfig {
  clientId: string;
  slotId: string;
}

export interface HouseAdCreative {
  id: string;
  enabled: boolean;
  title: string;
  titleZh?: string;
  description: string;
  descriptionZh?: string;
  ctaText: string;
  ctaTextZh?: string;
  href: string;
  imageUrl: string;
  tags: string[];
}

export interface AdFreeCtaConfig {
  enabled: boolean;
  text: string;
  textZh: string;
  href: string;
}

export interface AdsProviderConfig {
  provider: AdProvider;
  killSwitch: boolean;
  holdoutPercent: number;
  ethicalAds: EthicalAdsConfig;
  carbonAds: CarbonAdsConfig;
  adsense: AdSenseConfig;
  houseAds: HouseAdCreative[];
  adFreeCta: AdFreeCtaConfig;
  version: number;
  updatedAt: string;
  available?: boolean;
}

export interface AdsEnv {
  ADS_CONFIG_ORIGIN?: string;
  AD_TIER_SIGNING_SECRET?: string;
}

export interface AdsDeps {
  cache?: Cache | null;
  fetchFn?: typeof fetch;
  now?: () => Date;
}

export const DEFAULT_ADS_CONFIG_ORIGIN = "https://accounts.svc.plus/api/public/ads-config";
export const ADS_CONFIG_TIMEOUT_MS = 2500;
export const ADS_CONFIG_CACHE_CONTROL = "public, max-age=60, s-maxage=300, stale-while-revalidate=600";
// CRITICAL: cookie name MUST NEVER contain "session" so Cloudflare Edge HTML cache rule is never bypassed.
export const AD_TIER_COOKIE_NAME = "xw_ad_tier";
export const AD_TIER_COOKIE_MAX_AGE_SEC = 86400;

const VALID_PROVIDERS = new Set<AdProvider>(["off", "house", "ethicalads", "carbon", "adsense"]);
const VALID_TIERS = new Set<AdTier>(["guest", "free", "paid"]);
const FAIL_CLOSED_PAYLOAD = Object.freeze({
  provider: "off" as const,
  killSwitch: true,
  available: false,
});

const textEncoder = new TextEncoder();

export function adsCorsHeaders(extra: Record<string, string> = {}): Headers {
  return new Headers({
    "Access-Control-Allow-Origin": "*",
    "Access-Control-Allow-Methods": "GET, HEAD, OPTIONS",
    "Access-Control-Allow-Headers": "Content-Type, Accept",
    ...extra,
  });
}

function getDefaultEdgeCache(): Cache | null {
  try {
    const cacheStorage = (globalThis as unknown as { caches?: { default?: Cache } }).caches;
    return cacheStorage?.default ?? null;
  } catch {
    return null;
  }
}

function failClosedConfigResponse(head: boolean): Response {
  const body = JSON.stringify(FAIL_CLOSED_PAYLOAD);
  const headers = adsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "no-store",
    "X-Content-Edge": "cf-worker-ads",
    "X-Cache-Status": "MISS",
  });
  return new Response(head ? null : body, { status: 200, headers });
}

function isValidUpstreamAdsConfig(value: unknown): value is Record<string, unknown> & {
  provider: AdProvider;
  killSwitch: boolean;
} {
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    return false;
  }
  const obj = value as Record<string, unknown>;
  if (typeof obj.provider !== "string" || !VALID_PROVIDERS.has(obj.provider as AdProvider)) {
    return false;
  }
  if (typeof obj.killSwitch !== "boolean") {
    return false;
  }
  if (obj.holdoutPercent !== undefined) {
    if (typeof obj.holdoutPercent !== "number" || !Number.isFinite(obj.holdoutPercent) || obj.holdoutPercent < 0 || obj.holdoutPercent > 100) {
      return false;
    }
  }
  if (obj.houseAds !== undefined && !Array.isArray(obj.houseAds)) {
    return false;
  }
  return true;
}

export async function handleAdsConfigRequest(
  request: Request,
  env: AdsEnv | undefined,
  ctx?: WaitUntilContext,
  deps: AdsDeps = {},
): Promise<Response> {
  if (request.method === "OPTIONS") {
    return new Response(null, { status: 204, headers: adsCorsHeaders() });
  }

  const head = request.method === "HEAD";
  const reqUrl = new URL(request.url);
  const upstreamUrl = env?.ADS_CONFIG_ORIGIN?.trim() || DEFAULT_ADS_CONFIG_ORIGIN;
  const cache = deps.cache === undefined ? getDefaultEdgeCache() : deps.cache;
  const fetchFn = deps.fetchFn ?? fetch;

  const cacheUrl = new URL(`${reqUrl.origin}${reqUrl.pathname}`);
  cacheUrl.searchParams.set("v", "1");
  const cacheKey = new Request(cacheUrl.toString(), { method: "GET" });

  if (cache) {
    try {
      const cached = await cache.match(cacheKey);
      if (cached) {
        const hitHeaders = new Headers(cached.headers);
        hitHeaders.set("X-Cache-Status", "HIT");
        return new Response(head ? null : cached.body, { status: cached.status, headers: hitHeaders });
      }
    } catch {
      // Cache read failure falls through cleanly to upstream fetch.
    }
  }

  let parsed: unknown;
  try {
    const upstream = await fetchFn(upstreamUrl, {
      method: "GET",
      headers: { Accept: "application/json" },
      signal: AbortSignal.timeout(ADS_CONFIG_TIMEOUT_MS),
    });
    if (!upstream.ok) {
      await upstream.body?.cancel();
      return failClosedConfigResponse(head);
    }
    parsed = await upstream.json();
  } catch {
    return failClosedConfigResponse(head);
  }

  if (!isValidUpstreamAdsConfig(parsed)) {
    return failClosedConfigResponse(head);
  }

  const normalizedPayload =
    parsed.killSwitch === true && parsed.provider !== "off"
      ? { ...parsed, provider: "off" as const }
      : parsed;

  const body = JSON.stringify(normalizedPayload);
  const headers = adsCorsHeaders({
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": ADS_CONFIG_CACHE_CONTROL,
    "X-Content-Edge": "cf-worker-ads",
    "X-Cache-Status": "MISS",
  });

  if (cache && request.method === "GET") {
    const toCache = new Response(body, { status: 200, headers: new Headers(headers) });
    const putPromise = cache.put(cacheKey, toCache).catch(() => {
      // Cache write failure must never break a live response.
    });
    if (ctx) {
      try {
        ctx.waitUntil(putPromise);
      } catch {
        void putPromise;
      }
    } else {
      void putPromise;
    }
  }

  return new Response(head ? null : body, { status: 200, headers });
}

function bytesToLowerHex(bytes: Uint8Array): string {
  let out = "";
  for (let i = 0; i < bytes.length; i += 1) {
    out += bytes[i].toString(16).padStart(2, "0");
  }
  return out;
}

function constantTimeEqual(a: string, b: string): boolean {
  if (a.length !== b.length) {
    return false;
  }
  let diff = 0;
  for (let i = 0; i < a.length; i += 1) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  }
  return diff === 0;
}

async function computeHmacSha256Hex(payload: string, secret: string): Promise<string> {
  const key = await crypto.subtle.importKey(
    "raw",
    textEncoder.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const sig = await crypto.subtle.sign("HMAC", key, textEncoder.encode(payload));
  return bytesToLowerHex(new Uint8Array(sig));
}

export async function signAdTierToken(tier: AdTier, expUnixSec: number, secret: string): Promise<string> {
  if (!VALID_TIERS.has(tier)) {
    throw new Error(`Invalid ad tier: ${String(tier)}`);
  }
  if (!Number.isInteger(expUnixSec) || expUnixSec <= 0) {
    throw new Error(`Invalid expiry unix timestamp: ${String(expUnixSec)}`);
  }
  if (!secret || !secret.trim()) {
    throw new Error("AD_TIER_SIGNING_SECRET must be non-empty");
  }
  const payload = `${tier}.${expUnixSec}`;
  const hexSig = await computeHmacSha256Hex(payload, secret);
  return `${payload}.${hexSig}`;
}

export async function verifyAdTierToken(
  token: string | null | undefined,
  secret: string | null | undefined,
  nowUnixSec: number,
): Promise<{ tier: AdTier; exp: number } | null> {
  if (!token || !secret || !secret.trim()) {
    return null;
  }
  const parts = token.split(".");
  if (parts.length !== 3) {
    return null;
  }
  const [rawTier, rawExp, rawSig] = parts;
  if (!VALID_TIERS.has(rawTier as AdTier)) {
    return null;
  }
  if (!/^\d+$/.test(rawExp)) {
    return null;
  }
  const exp = Number(rawExp);
  if (!Number.isSafeInteger(exp) || exp < nowUnixSec) {
    return null;
  }
  if (!/^[0-9a-f]{64}$/.test(rawSig)) {
    return null;
  }
  try {
    const expectedSig = await computeHmacSha256Hex(`${rawTier}.${rawExp}`, secret);
    if (!constantTimeEqual(rawSig, expectedSig)) {
      return null;
    }
  } catch {
    return null;
  }
  return { tier: rawTier as AdTier, exp };
}

export type ContentReturnPrefix = "/docs/" | "/blogs/" | "/ebooks/";

function defaultReturnFallback(pathname: string): ContentReturnPrefix {
  if (pathname.startsWith("/docs/")) return "/docs/";
  if (pathname.startsWith("/ebooks/")) return "/ebooks/";
  return "/blogs/";
}

/**
 * Validates `return_to` is strictly a safe relative path on `xworktech.com` starting with `/`
 * (e.g. `/`, `/products/xworkmate`, `/docs/...`, `/blogs/...`, `/ebooks/...`).
 * Strictly rejects external hosts, protocol-relative `//`, backslashes `\`, control chars,
 * and path traversal `..`.
 */
export function sanitizeAdReturnTo(
  raw: string | null | undefined,
  fallback: ContentReturnPrefix = "/blogs/",
): string {
  if (!raw || typeof raw !== "string") {
    return fallback;
  }
  const candidate = raw.trim();
  if (!candidate) {
    return fallback;
  }
  if (
    !candidate.startsWith("/") ||
    candidate.startsWith("//") ||
    candidate.includes("\\") ||
    /[\u0000-\u001f\u007f]/.test(candidate)
  ) {
    return fallback;
  }

  let parsed: URL;
  try {
    parsed = new URL(candidate, "https://xworktech.com");
  } catch {
    return fallback;
  }
  if (parsed.origin !== "https://xworktech.com") {
    return fallback;
  }
  if (!parsed.pathname.startsWith("/") || parsed.pathname.startsWith("//")) {
    return fallback;
  }

  let decodedPathname: string;
  try {
    decodedPathname = decodeURIComponent(parsed.pathname);
  } catch {
    return fallback;
  }
  if (
    !decodedPathname.startsWith("/") ||
    decodedPathname.startsWith("//") ||
    decodedPathname.includes("\\") ||
    decodedPathname.includes("\0") ||
    /[\u0000-\u001f\u007f]/.test(decodedPathname) ||
    decodedPathname.split("/").includes("..")
  ) {
    return fallback;
  }

  // Also reject raw dot-segments before URL normalization (e.g. `/blogs/../../evil` or `/%2e%2e/`).
  const rawPathOnly = candidate.split("#")[0].split("?")[0];
  let decodedRawPath: string;
  try {
    decodedRawPath = decodeURIComponent(rawPathOnly);
  } catch {
    return fallback;
  }
  if (
    decodedRawPath.includes("\\") ||
    decodedRawPath.includes("\0") ||
    /[\u0000-\u001f\u007f]/.test(decodedRawPath) ||
    decodedRawPath.split("/").includes("..")
  ) {
    return fallback;
  }

  const normalizedPath =
    parsed.pathname === "/docs" || parsed.pathname === "/blogs" || parsed.pathname === "/ebooks"
      ? `${parsed.pathname}/`
      : parsed.pathname;

  return `${normalizedPath}${parsed.search}${parsed.hash}`;
}

export function formatAdTierSetCookie(value: string, maxAgeSec: number): string {
  if (maxAgeSec <= 0 || !value) {
    return `${AD_TIER_COOKIE_NAME}=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Secure; SameSite=Lax`;
  }
  return `${AD_TIER_COOKIE_NAME}=${value}; Path=/; Max-Age=${maxAgeSec}; Secure; SameSite=Lax`;
}

function redirectNoStore(location: string, setCookie?: string): Response {
  const headers = new Headers({
    Location: location,
    "Cache-Control": "no-store",
    "X-Content-Edge": "cf-worker-ads",
  });
  if (setCookie) {
    headers.set("Set-Cookie", setCookie);
  }
  return new Response(null, { status: 302, headers });
}

export async function handleAdTierSyncRequest(
  request: Request,
  env: AdsEnv | undefined,
  deps: AdsDeps = {},
): Promise<Response> {
  const reqUrl = new URL(request.url);
  const fallback = defaultReturnFallback(reqUrl.pathname);
  const returnTo = sanitizeAdReturnTo(reqUrl.searchParams.get("return_to"), fallback);
  const token = reqUrl.searchParams.get("token");
  const secret = env?.AD_TIER_SIGNING_SECRET?.trim();
  const nowFn = deps.now ?? (() => new Date());
  const nowSec = Math.floor(nowFn().getTime() / 1000);

  if (!secret) {
    return redirectNoStore(returnTo);
  }

  const verified = await verifyAdTierToken(token, secret, nowSec);
  if (!verified) {
    return redirectNoStore(returnTo);
  }

  if (verified.tier === "guest") {
    return redirectNoStore(returnTo, formatAdTierSetCookie("", 0));
  }

  const cookieExp = nowSec + AD_TIER_COOKIE_MAX_AGE_SEC;
  const minted = await signAdTierToken(verified.tier, cookieExp, secret);
  return redirectNoStore(returnTo, formatAdTierSetCookie(minted, AD_TIER_COOKIE_MAX_AGE_SEC));
}

export function handleAdTierClearRequest(request: Request): Response {
  const reqUrl = new URL(request.url);
  const fallback = defaultReturnFallback(reqUrl.pathname);
  const returnTo = sanitizeAdReturnTo(reqUrl.searchParams.get("return_to"), fallback);
  return redirectNoStore(returnTo, formatAdTierSetCookie("", 0));
}
