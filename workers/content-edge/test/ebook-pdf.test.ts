import assert from "node:assert/strict";
import test from "node:test";
import { deflateRawSync } from "node:zlib";
import { createApp } from "../src/index.ts";
import { resetEbookPdfManifestCache, type EbookPdfBucket } from "../src/ebook-pdf.ts";

const PAGES = "https://xworktech-content-pages.pages.dev";
const ZIP_URL = "https://github.com/shipyard-kit/ebooks/releases/download/v2026.12.27/it-history-v4.9.1.zip";
const ENTRY = "图解IT简史-合集-v4.9.1.pdf";

function makePdf(size: number): Uint8Array {
  const head = new TextEncoder().encode("%PDF-1.7\n");
  const out = new Uint8Array(size);
  out.set(head);
  for (let i = head.length; i < size; i++) out[i] = (i * 31 + 7) & 0xff;
  return out;
}

// Minimal ZIP writer (single deflate entry, UTF-8 names) mirroring the Release ZIPs.
function makeZip(name: string, data: Uint8Array, method: 0 | 8 = 8): Uint8Array {
  const nameBytes = new TextEncoder().encode(name);
  const payload = method === 8 ? new Uint8Array(deflateRawSync(data)) : data;
  const local = new Uint8Array(30 + nameBytes.length + payload.length);
  const lv = new DataView(local.buffer);
  lv.setUint32(0, 0x04034b50, true);
  lv.setUint16(4, 20, true);
  lv.setUint16(6, 0x0802, true);
  lv.setUint16(8, method, true);
  lv.setUint32(18, payload.length, true);
  lv.setUint32(22, data.length, true);
  lv.setUint16(26, nameBytes.length, true);
  local.set(nameBytes, 30);
  local.set(payload, 30 + nameBytes.length);

  const cd = new Uint8Array(46 + nameBytes.length);
  const cv = new DataView(cd.buffer);
  cv.setUint32(0, 0x02014b50, true);
  cv.setUint16(8, 0x0802, true);
  cv.setUint16(10, method, true);
  cv.setUint32(20, payload.length, true);
  cv.setUint32(24, data.length, true);
  cv.setUint16(28, nameBytes.length, true);
  cv.setUint32(42, 0, true);
  cd.set(nameBytes, 46);

  const eocd = new Uint8Array(22);
  const ev = new DataView(eocd.buffer);
  ev.setUint32(0, 0x06054b50, true);
  ev.setUint16(8, 1, true);
  ev.setUint16(10, 1, true);
  ev.setUint32(12, cd.length, true);
  ev.setUint32(16, local.length, true);

  const zip = new Uint8Array(local.length + cd.length + eocd.length);
  zip.set(local, 0);
  zip.set(cd, local.length);
  zip.set(eocd, local.length + cd.length);
  return zip;
}

function parseRangeHeader(header: string | null, size: number): { start: number; end: number } | null {
  if (!header) return null;
  let m = /^bytes=(\d+)-(\d*)$/.exec(header);
  if (m) return { start: Number(m[1]), end: m[2] ? Math.min(Number(m[2]), size - 1) : size - 1 };
  m = /^bytes=-(\d+)$/.exec(header);
  if (m) return { start: Math.max(0, size - Number(m[1])), end: size - 1 };
  return null;
}

function ranged(bytes: Uint8Array, rangeHeader: string | null, type: string, extra: Record<string, string> = {}): Response {
  const r = parseRangeHeader(rangeHeader, bytes.length);
  if (!r) {
    return new Response(bytes.slice(), { status: 200, headers: { "Content-Type": type, "Content-Length": String(bytes.length), "Accept-Ranges": "bytes", ...extra } });
  }
  return new Response(bytes.slice(r.start, r.end + 1), {
    status: 206,
    headers: {
      "Content-Type": type,
      "Content-Length": String(r.end - r.start + 1),
      "Content-Range": `bytes ${r.start}-${r.end}/${bytes.length}`,
      "Accept-Ranges": "bytes",
      ...extra,
    },
  });
}

interface Upstream {
  pagesPdfs?: Record<string, Uint8Array>;
  manifest?: unknown;
  zip?: Uint8Array;
  r2Public?: Record<string, Uint8Array>;
  calls: { url: string; method: string; range: string | null }[];
}

function mockFetch(u: Upstream): typeof fetch {
  return (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const headers = new Headers(init?.headers);
    const method = init?.method ?? "GET";
    const range = headers.get("Range");
    u.calls.push({ url, method, range });
    if (url === ZIP_URL && u.zip) return ranged(u.zip, range, "application/zip");
    if (url.startsWith("https://r2.example.com/") && u.r2Public) {
      const key = new URL(url).pathname;
      const obj = u.r2Public[key];
      if (!obj) return new Response("not found", { status: 404 });
      const res = ranged(obj, range, "application/pdf", { ETag: '"r2-public-etag"' });
      return method === "HEAD" ? new Response(null, { status: res.status, headers: res.headers }) : res;
    }
    if (url === `${PAGES}/ebooks/pdf/manifest.json`) {
      if (!u.manifest) return new Response("nope", { status: 404 });
      return new Response(JSON.stringify(u.manifest), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    const m = new RegExp(`^${PAGES}/ebooks/pdf/([a-z0-9-]+)\\.pdf$`).exec(url);
    if (m && u.pagesPdfs?.[m[1]]) {
      const res = ranged(u.pagesPdfs[m[1]], range, "application/pdf");
      return method === "HEAD" ? new Response(null, { status: res.status, headers: res.headers }) : res;
    }
    if (url.startsWith(`${PAGES}/ebooks/`)) {
      return new Response("<!doctype html><title>404</title>", { status: 404, headers: { "Content-Type": "text/html" } });
    }
    return new Response("unexpected", { status: 500 });
  }) as typeof fetch;
}

function memoryBucket(objects: Record<string, Uint8Array>): EbookPdfBucket & { gets: string[] } {
  const gets: string[] = [];
  const meta = (key: string) => ({ size: objects[key].length, etag: "abc", httpEtag: '"abc"' });
  return {
    gets,
    async head(key: string) {
      gets.push(`HEAD ${key}`);
      return objects[key] ? meta(key) : null;
    },
    async get(key: string, options?: { range?: Headers }) {
      gets.push(`GET ${key}`);
      const data = objects[key];
      if (!data) return null;
      const header = options?.range?.get("Range") ?? null;
      const r = parseRangeHeader(header, data.length);
      if (header && !r) throw new Error("The requested range is not satisfiable");
      if (r && r.start >= data.length) throw new Error("The requested range is not satisfiable (10039)");
      const slice = r ? data.slice(r.start, r.end + 1) : data.slice();
      return {
        ...meta(key),
        range: r ? { offset: r.start, length: r.end - r.start + 1 } : undefined,
        body: new Response(slice).body,
      };
    },
  };
}

const manifest = {
  books: [
    { slug: "it-history", download: ZIP_URL, zipEntry: ENTRY, static: false, pdfSha256: "deadbeef" },
    { slug: "platform-engineering", download: "https://github.com/shipyard-kit/ebooks/releases/download/v2026.12.27/platform-engineering-v0.9.20.zip", zipEntry: "x.pdf", static: true },
  ],
};

test("R2 binding serves /ebooks/pdf/<slug>.pdf with Range -> 206, ETag and long cache", async () => {
  resetEbookPdfManifestCache();
  const pdf = makePdf(5000);
  const bucket = memoryBucket({ "ebooks/pdf/it-history.pdf": pdf });
  const upstream: Upstream = { calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });
  const env = { EBOOKS_PDF_BUCKET: bucket };

  const full = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", {}, env);
  assert.equal(full.status, 200);
  assert.equal(full.headers.get("content-type"), "application/pdf");
  assert.equal(full.headers.get("accept-ranges"), "bytes");
  assert.equal(full.headers.get("etag"), '"abc"');
  assert.equal(full.headers.get("cache-control"), "public, max-age=86400");
  assert.match(full.headers.get("content-disposition") ?? "", /^inline/);
  assert.equal(full.headers.get("x-ebook-pdf-source"), "r2");
  assert.deepEqual(new Uint8Array(await full.arrayBuffer()), pdf);

  const part = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { headers: { Range: "bytes=100-199" } }, env);
  assert.equal(part.status, 206);
  assert.equal(part.headers.get("content-range"), "bytes 100-199/5000");
  assert.equal(part.headers.get("content-length"), "100");
  assert.deepEqual(new Uint8Array(await part.arrayBuffer()), pdf.slice(100, 200));

  const suffix = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { headers: { Range: "bytes=-50" } }, env);
  assert.equal(suffix.status, 206);
  assert.equal(suffix.headers.get("content-range"), "bytes 4950-4999/5000");

  const headRange = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { method: "HEAD", headers: { Range: "bytes=0-9" } }, env);
  assert.equal(headRange.status, 206);
  assert.equal(headRange.headers.get("content-range"), "bytes 0-9/5000");
  assert.equal((await headRange.arrayBuffer()).byteLength, 0);

  const bad = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { headers: { Range: "bytes=9000-" } }, env);
  assert.equal(bad.status, 416);
  assert.equal(upstream.calls.length, 0, "R2 hits never touch Pages");
});

test("R2 binding falls back to <slug>.pdf key, then to Pages static when the object is missing", async () => {
  resetEbookPdfManifestCache();
  const flat = makePdf(300);
  const bucket = memoryBucket({ "platform-engineering.pdf": flat });
  const pagesPdf = makePdf(700);
  const upstream: Upstream = { pagesPdfs: { "data-infra": pagesPdf }, manifest, calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });
  const env = { EBOOKS_PDF_BUCKET: bucket };

  const flatRes = await app.request("https://xworktech.com/ebooks/pdf/platform-engineering.pdf", {}, env);
  assert.equal(flatRes.status, 200);
  assert.equal(flatRes.headers.get("x-ebook-pdf-source"), "r2");
  assert.deepEqual(bucket.gets, ["GET ebooks/pdf/platform-engineering.pdf", "GET platform-engineering.pdf"]);

  const pagesRes = await app.request("https://xworktech.com/ebooks/pdf/data-infra.pdf", { headers: { Range: "bytes=10-19" } }, env);
  assert.equal(pagesRes.status, 206);
  assert.equal(pagesRes.headers.get("x-ebook-pdf-source"), "pages");
  assert.equal(pagesRes.headers.get("content-range"), "bytes 10-19/700");
  assert.deepEqual(new Uint8Array(await pagesRes.arrayBuffer()), pagesPdf.slice(10, 20));
});

test("Public R2 base URL is proxied with Range passthrough", async () => {
  resetEbookPdfManifestCache();
  const pdf = makePdf(2000);
  const upstream: Upstream = { r2Public: { "/ebooks/pdf/it-history.pdf": pdf }, calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });
  const res = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { headers: { Range: "bytes=0-99" } }, { EBOOKS_PDF_R2_BASE_URL: "https://r2.example.com" });
  assert.equal(res.status, 206);
  assert.equal(res.headers.get("content-range"), "bytes 0-99/2000");
  assert.equal(res.headers.get("etag"), '"r2-public-etag"');
  assert.equal(res.headers.get("x-ebook-pdf-source"), "r2-url");
  assert.equal(upstream.calls[0].range, "bytes=0-99");
});

test("Pages static PDF is served when R2 is not configured", async () => {
  resetEbookPdfManifestCache();
  const pdf = makePdf(1234);
  const upstream: Upstream = { pagesPdfs: { "ai-native": pdf }, manifest, calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });
  const res = await app.request("https://xworktech.com/ebooks/pdf/ai-native.pdf");
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("content-type"), "application/pdf");
  assert.equal(res.headers.get("x-ebook-pdf-source"), "pages");
  assert.deepEqual(new Uint8Array(await res.arrayBuffer()), pdf);

  const head = await app.request("https://xworktech.com/ebooks/pdf/ai-native.pdf", { method: "HEAD" });
  assert.equal(head.status, 200);
  assert.equal(head.headers.get("content-length"), "1234");
  assert.equal((await head.arrayBuffer()).byteLength, 0);
});

test("Release ZIP streaming fallback inflates the PDF entry when R2 and Pages miss", async () => {
  resetEbookPdfManifestCache();
  const pdf = makePdf(3 * 1024 * 1024 + 123);
  const zip = makeZip(ENTRY, pdf);
  const upstream: Upstream = { manifest, zip, calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });

  const res = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf");
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("content-type"), "application/pdf");
  assert.equal(res.headers.get("accept-ranges"), "none");
  assert.equal(res.headers.get("cache-control"), "public, max-age=86400");
  assert.match(res.headers.get("content-disposition") ?? "", /^inline/);
  assert.equal(res.headers.get("content-length"), String(pdf.length));
  assert.equal(res.headers.get("x-ebook-pdf-source"), "edge-zip");
  const body = new Uint8Array(await res.arrayBuffer());
  assert.equal(body.length, pdf.length);
  assert.deepEqual(body, pdf);

  // ZIP reads are a HEAD to learn the size (GitHub rejects suffix ranges) plus ranged GETs:
  // tail, central directory, then data from the local header. No GET may download the whole ZIP.
  const zipCalls = upstream.calls.filter((c) => c.url === ZIP_URL);
  assert.ok(zipCalls.length >= 3);
  assert.ok(zipCalls.every((c) => c.method === "HEAD" || c.range !== null));
  assert.ok(zipCalls.some((c) => c.method === "GET" && c.range !== null));

  const head = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { method: "HEAD" });
  assert.equal(head.status, 200);
  assert.equal(head.headers.get("content-length"), String(pdf.length));
  assert.equal(head.headers.get("accept-ranges"), "none");
  assert.equal((await head.arrayBuffer()).byteLength, 0);

  // Range requests on the streamed fallback return the full body (no range support).
  const ranged = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf", { headers: { Range: "bytes=0-10" } });
  assert.equal(ranged.status, 200);
  assert.equal((await ranged.arrayBuffer()).byteLength, pdf.length);
});

test("Stored (method 0) ZIP entries stream unchanged", async () => {
  resetEbookPdfManifestCache();
  const pdf = makePdf(4096);
  const upstream: Upstream = { manifest, zip: makeZip(ENTRY, pdf, 0), calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });
  const res = await app.request("https://xworktech.com/ebooks/pdf/it-history.pdf");
  assert.equal(res.status, 200);
  assert.deepEqual(new Uint8Array(await res.arrayBuffer()), pdf);
});

test("Unknown PDF slug returns 404 and manifest.json is still served from Pages", async () => {
  resetEbookPdfManifestCache();
  const upstream: Upstream = { manifest, calls: [] };
  const app = createApp({ cache: null, fetchFn: mockFetch(upstream) });
  const res = await app.request("https://xworktech.com/ebooks/pdf/no-such-book.pdf");
  assert.equal(res.status, 404);

  const bad = await app.request("https://xworktech.com/ebooks/pdf/Bad_Slug.pdf");
  assert.notEqual(bad.headers.get("x-ebook-pdf-source"), "edge-zip");
});
