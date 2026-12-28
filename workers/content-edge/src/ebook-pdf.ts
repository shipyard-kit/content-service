// Same-origin e-book PDF delivery for GET/HEAD /ebooks/pdf/<slug>.pdf.
//
// Resolution order (first hit wins):
//   1. Cloudflare R2: optional binding EBOOKS_PDF_BUCKET (keys "ebooks/pdf/<slug>.pdf", then
//      "<slug>.pdf"), or optional public bucket base URL EBOOKS_PDF_R2_BASE_URL. Range requests
//      are forwarded so pdf.js can open large books (e.g. it-history, 94.9 MB) page by page.
//   2. Cloudflare Pages static asset /ebooks/pdf/<slug>.pdf (books < 20 MiB extracted at build).
//   3. GitHub Release ZIP streaming: for books listed in /ebooks/pdf/manifest.json the ZIP is
//      read with HTTP Range requests, the PDF entry's local file header is located through the
//      central directory, and the deflate stream is inflated with DecompressionStream
//      ("deflate-raw"). Nothing is buffered in full.

export interface EbookPdfBucket {
  head(key: string): Promise<EbookPdfR2Object | null>;
  get(key: string, options?: { range?: Headers }): Promise<(EbookPdfR2Object & { body: ReadableStream | null }) | null>;
}

export interface EbookPdfR2Object {
  size: number;
  etag?: string;
  httpEtag?: string;
  range?: { offset?: number; length?: number; suffix?: number };
}

export interface EbookPdfEnv {
  CONTENT_PAGES_ORIGIN?: string;
  EBOOKS_PDF_BUCKET?: EbookPdfBucket;
  EBOOKS_PDF_R2_BASE_URL?: string;
}

export interface EbookPdfDeps {
  fetchFn?: typeof fetch;
}

interface ManifestBook {
  slug: string;
  download?: string;
  zipEntry?: string;
  bytes?: number;
  pdfSha256?: string;
  static?: boolean;
}

const PDF_PATH = /^\/ebooks\/pdf\/([a-z0-9][a-z0-9-]{0,80})\.pdf$/;
const MANIFEST_PATH = "/ebooks/pdf/manifest.json";
const DEFAULT_PAGES_ORIGIN = "https://xworktech-content-pages.pages.dev";
const PDF_CACHE_CONTROL = "public, max-age=86400";
const UPSTREAM_TIMEOUT_MS = 15000;
const TAIL_BYTES = 65557; // EOCD (22) + max comment (65535)
const MANIFEST_TTL_MS = 5 * 60 * 1000;

let manifestCache: { origin: string; at: number; books: Map<string, ManifestBook> } | null = null;

export function matchEbookPdfPath(pathname: string): string | null {
  const m = PDF_PATH.exec(pathname);
  return m ? m[1] : null;
}

function pagesOrigin(env?: EbookPdfEnv): string {
  const configured = env?.CONTENT_PAGES_ORIGIN?.trim();
  return (configured && configured.length > 0 ? configured : DEFAULT_PAGES_ORIGIN).replace(/\/+$/, "");
}

function baseHeaders(slug: string, source: string): Headers {
  return new Headers({
    "Content-Type": "application/pdf",
    "Content-Disposition": `inline; filename="${slug}.pdf"`,
    "Cache-Control": PDF_CACHE_CONTROL,
    "X-Content-Type-Options": "nosniff",
    "X-Ebook-Pdf-Source": source,
    "X-Content-Edge": "cf-worker-ebook-pdf",
  });
}

function notFound(slug: string, head: boolean): Response {
  return new Response(head ? null : `PDF not found: ${slug}`, {
    status: 404,
    headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store", "X-Content-Edge": "cf-worker-ebook-pdf" },
  });
}

function upstreamError(head: boolean, status = 502): Response {
  return new Response(head ? null : "E-book PDF upstream unavailable", {
    status,
    headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store", "X-Content-Edge": "cf-worker-ebook-pdf" },
  });
}

function parseRange(header: string | null, size: number): { start: number; end: number } | "unsatisfiable" | null {
  if (!header) return null;
  const m = /^bytes=(\d*)-(\d*)$/.exec(header.trim());
  if (!m) return null; // multi-range or unknown unit: ignore and serve the full body
  const [, a, b] = m;
  if (a === "" && b === "") return null;
  if (a === "") {
    const suffix = Number(b);
    if (suffix === 0) return "unsatisfiable";
    const start = Math.max(0, size - suffix);
    return { start, end: size - 1 };
  }
  const start = Number(a);
  const end = b === "" ? size - 1 : Math.min(Number(b), size - 1);
  if (start >= size || start > end) return "unsatisfiable";
  return { start, end };
}

function rangeNotSatisfiable(size: number, head: boolean): Response {
  return new Response(head ? null : "Range Not Satisfiable", {
    status: 416,
    headers: { "Content-Range": `bytes */${size}`, "Accept-Ranges": "bytes", "Cache-Control": "no-store" },
  });
}

// ---------------------------------------------------------------- R2 binding

async function serveFromR2Binding(bucket: EbookPdfBucket, slug: string, request: Request, head: boolean): Promise<Response | null> {
  const keys = [`ebooks/pdf/${slug}.pdf`, `${slug}.pdf`];
  const rangeHeader = request.headers.get("Range");
  for (const key of keys) {
    try {
      if (head) {
        const meta = await bucket.head(key);
        if (!meta) continue;
        const headers = baseHeaders(slug, "r2");
        headers.set("Accept-Ranges", "bytes");
        if (meta.httpEtag) headers.set("ETag", meta.httpEtag);
        const range = parseRange(rangeHeader, meta.size);
        if (range === "unsatisfiable") return rangeNotSatisfiable(meta.size, head);
        if (range) {
          headers.set("Content-Range", `bytes ${range.start}-${range.end}/${meta.size}`);
          headers.set("Content-Length", String(range.end - range.start + 1));
          return new Response(null, { status: 206, headers });
        }
        headers.set("Content-Length", String(meta.size));
        return new Response(null, { status: 200, headers });
      }
      const obj = await bucket.get(key, rangeHeader ? { range: new Headers({ Range: rangeHeader }) } : undefined);
      if (!obj) continue;
      const headers = baseHeaders(slug, "r2");
      headers.set("Accept-Ranges", "bytes");
      if (obj.httpEtag) headers.set("ETag", obj.httpEtag);
      let status = 200;
      if (rangeHeader && obj.range) {
        const size = obj.size;
        let start: number;
        let length: number;
        if ("suffix" in obj.range && typeof obj.range.suffix === "number") {
          length = Math.min(obj.range.suffix, size);
          start = size - length;
        } else {
          start = obj.range.offset ?? 0;
          length = obj.range.length ?? size - start;
        }
        if (start !== 0 || length !== size) {
          status = 206;
          headers.set("Content-Range", `bytes ${start}-${start + length - 1}/${size}`);
        }
        headers.set("Content-Length", String(length));
      } else {
        headers.set("Content-Length", String(obj.size));
      }
      return new Response(obj.body, { status, headers });
    } catch (err) {
      // Invalid ranges make R2 throw; surface 416 rather than falling through silently.
      const message = err instanceof Error ? err.message : String(err);
      if (rangeHeader && /range/i.test(message)) {
        try {
          const meta = await bucket.head(key);
          if (meta) return rangeNotSatisfiable(meta.size, head);
        } catch {
          // ignore
        }
      }
      // R2 unavailable: continue with the next tier.
      return null;
    }
  }
  return null;
}

// ---------------------------------------------------------------- public R2 base URL

async function serveFromR2BaseUrl(base: string, slug: string, request: Request, head: boolean): Promise<Response | null> {
  const root = base.trim().replace(/\/+$/, "");
  if (!/^https?:\/\//i.test(root)) return null;
  const fetchFn = requestFetch;
  for (const path of [`/ebooks/pdf/${slug}.pdf`, `/${slug}.pdf`]) {
    const headers = new Headers();
    const range = request.headers.get("Range");
    if (range) headers.set("Range", range);
    const inm = request.headers.get("If-None-Match");
    if (inm) headers.set("If-None-Match", inm);
    let upstream: Response;
    try {
      upstream = await fetchFn(root + path, { method: head ? "HEAD" : "GET", headers, signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS) });
    } catch {
      return null;
    }
    if (upstream.status === 404) {
      await upstream.body?.cancel();
      continue;
    }
    if (![200, 206, 304, 416].includes(upstream.status)) {
      await upstream.body?.cancel();
      return null;
    }
    const out = baseHeaders(slug, "r2-url");
    out.set("Accept-Ranges", "bytes");
    for (const name of ["Content-Length", "Content-Range", "ETag", "Last-Modified"]) {
      const v = upstream.headers.get(name);
      if (v) out.set(name, v);
    }
    if (upstream.status === 416) out.set("Cache-Control", "no-store");
    return new Response(head || upstream.status === 304 ? null : upstream.body, { status: upstream.status, headers: out });
  }
  return null;
}

let requestFetch: typeof fetch = fetch;

// ---------------------------------------------------------------- Pages static

async function serveFromPages(env: EbookPdfEnv | undefined, slug: string, request: Request, head: boolean): Promise<Response | null | "error"> {
  const target = `${pagesOrigin(env)}/ebooks/pdf/${slug}.pdf`;
  const headers = new Headers();
  const range = request.headers.get("Range");
  if (range) headers.set("Range", range);
  let upstream: Response;
  try {
    upstream = await requestFetch(target, { method: head ? "HEAD" : "GET", headers, redirect: "follow", signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS) });
  } catch {
    return "error";
  }
  if (upstream.status === 404 || upstream.status === 403) {
    await upstream.body?.cancel();
    return null;
  }
  const type = (upstream.headers.get("Content-Type") ?? "").toLowerCase();
  if (upstream.status >= 500) {
    await upstream.body?.cancel();
    return "error";
  }
  if (![200, 206, 416].includes(upstream.status) || type.startsWith("text/html")) {
    // Pages answers unknown paths with its HTML 404 page in some configurations.
    await upstream.body?.cancel();
    return upstream.status === 200 && type.startsWith("text/html") ? null : "error";
  }
  const out = baseHeaders(slug, "pages");
  out.set("Accept-Ranges", upstream.headers.get("Accept-Ranges") ?? "bytes");
  for (const name of ["Content-Length", "Content-Range", "ETag", "Last-Modified"]) {
    const v = upstream.headers.get(name);
    if (v) out.set(name, v);
  }
  return new Response(head ? null : upstream.body, { status: upstream.status, headers: out });
}

// ---------------------------------------------------------------- manifest

async function loadManifest(env: EbookPdfEnv | undefined): Promise<Map<string, ManifestBook>> {
  const origin = pagesOrigin(env);
  if (manifestCache && manifestCache.origin === origin && Date.now() - manifestCache.at < MANIFEST_TTL_MS) {
    return manifestCache.books;
  }
  const books = new Map<string, ManifestBook>();
  try {
    const res = await requestFetch(`${origin}${MANIFEST_PATH}`, { headers: { Accept: "application/json" }, signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS) });
    if (res.ok) {
      const data = (await res.json()) as { books?: ManifestBook[] };
      for (const b of data.books ?? []) {
        if (b && typeof b.slug === "string") books.set(b.slug, b);
      }
      manifestCache = { origin, at: Date.now(), books };
    } else {
      await res.body?.cancel();
    }
  } catch {
    // manifest unavailable
  }
  return books;
}

export function resetEbookPdfManifestCache(): void {
  manifestCache = null;
}

// ---------------------------------------------------------------- ZIP streaming

async function fetchRange(url: string, start: number, endInclusive?: number): Promise<Response> {
  const range = endInclusive === undefined ? `bytes=${start}-` : `bytes=${start}-${endInclusive}`;
  return requestFetch(url, { headers: { Range: range }, redirect: "follow", signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS) });
}

async function zipSize(url: string): Promise<number> {
  // GitHub release assets reject suffix ranges (bytes=-N -> 501), so learn the size first.
  try {
    const head = await requestFetch(url, { method: "HEAD", redirect: "follow", signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS) });
    const len = Number(head.headers.get("Content-Length") ?? 0);
    await head.body?.cancel();
    if (head.ok && len > 0) return len;
  } catch {
    // fall through to a probe range
  }
  try {
    const probe = await fetchRange(url, 0, 0);
    const total = Number(/\/(\d+)$/.exec(probe.headers.get("Content-Range") ?? "")?.[1] ?? 0);
    await probe.body?.cancel();
    return probe.status === 206 ? total : 0;
  } catch {
    return 0;
  }
}

async function fetchSuffix(url: string, suffix: number): Promise<{ bytes: Uint8Array; total: number } | null> {
  const total = await zipSize(url);
  if (!total) return null;
  const start = Math.max(0, total - suffix);
  const res = await fetchRange(url, start, total - 1);
  if (res.status !== 206) {
    await res.body?.cancel();
    return null;
  }
  const bytes = new Uint8Array(await res.arrayBuffer());
  return { bytes, total };
}

interface ZipEntry {
  method: number;
  flags: number;
  compressedSize: number;
  uncompressedSize: number;
  localHeaderOffset: number;
}

function findEocd(tail: Uint8Array): number {
  for (let i = tail.length - 22; i >= 0; i--) {
    if (tail[i] === 0x50 && tail[i + 1] === 0x4b && tail[i + 2] === 0x05 && tail[i + 3] === 0x06) return i;
  }
  return -1;
}

async function locateZipEntry(zipUrl: string, entryName: string): Promise<ZipEntry | null> {
  const tail = await fetchSuffix(zipUrl, TAIL_BYTES);
  if (!tail) return null;
  const eocd = findEocd(tail.bytes);
  if (eocd < 0) return null;
  const view = new DataView(tail.bytes.buffer, tail.bytes.byteOffset, tail.bytes.byteLength);
  let cdSize = view.getUint32(eocd + 12, true);
  let cdOffset = view.getUint32(eocd + 16, true);
  let entries = view.getUint16(eocd + 10, true);
  if (cdOffset === 0xffffffff || cdSize === 0xffffffff || entries === 0xffff) {
    // ZIP64: locator sits 20 bytes before the EOCD.
    const loc = eocd - 20;
    if (loc < 0 || view.getUint32(loc, true) !== 0x07064b50) return null;
    const zip64EocdOffset = Number(view.getBigUint64(loc + 8, true));
    const rec = await fetchRange(zipUrl, zip64EocdOffset, zip64EocdOffset + 55);
    if (rec.status !== 206) {
      await rec.body?.cancel();
      return null;
    }
    const rb = new Uint8Array(await rec.arrayBuffer());
    const rv = new DataView(rb.buffer, rb.byteOffset, rb.byteLength);
    if (rb.length < 56 || rv.getUint32(0, true) !== 0x06064b50) return null;
    entries = Number(rv.getBigUint64(32, true));
    cdSize = Number(rv.getBigUint64(40, true));
    cdOffset = Number(rv.getBigUint64(48, true));
  }
  if (cdSize <= 0 || cdSize > 16 * 1024 * 1024) return null;
  const cdRes = await fetchRange(zipUrl, cdOffset, cdOffset + cdSize - 1);
  if (cdRes.status !== 206) {
    await cdRes.body?.cancel();
    return null;
  }
  const cd = new Uint8Array(await cdRes.arrayBuffer());
  const cv = new DataView(cd.buffer, cd.byteOffset, cd.byteLength);
  const decoder = new TextDecoder("utf-8");
  let p = 0;
  for (let i = 0; i < entries && p + 46 <= cd.length; i++) {
    if (cv.getUint32(p, true) !== 0x02014b50) break;
    const flags = cv.getUint16(p + 8, true);
    const method = cv.getUint16(p + 10, true);
    let compressedSize = cv.getUint32(p + 20, true);
    let uncompressedSize = cv.getUint32(p + 24, true);
    const nameLen = cv.getUint16(p + 28, true);
    const extraLen = cv.getUint16(p + 30, true);
    const commentLen = cv.getUint16(p + 32, true);
    let localHeaderOffset = cv.getUint32(p + 42, true);
    const name = decoder.decode(cd.subarray(p + 46, p + 46 + nameLen));
    if (compressedSize === 0xffffffff || uncompressedSize === 0xffffffff || localHeaderOffset === 0xffffffff) {
      let e = p + 46 + nameLen;
      const extraEnd = e + extraLen;
      while (e + 4 <= extraEnd) {
        const id = cv.getUint16(e, true);
        const size = cv.getUint16(e + 2, true);
        if (id === 0x0001) {
          let q = e + 4;
          if (uncompressedSize === 0xffffffff) { uncompressedSize = Number(cv.getBigUint64(q, true)); q += 8; }
          if (compressedSize === 0xffffffff) { compressedSize = Number(cv.getBigUint64(q, true)); q += 8; }
          if (localHeaderOffset === 0xffffffff) { localHeaderOffset = Number(cv.getBigUint64(q, true)); q += 8; }
          break;
        }
        e += 4 + size;
      }
    }
    if (name === entryName || name.split("/").pop() === entryName) {
      return { method, flags, compressedSize, uncompressedSize, localHeaderOffset };
    }
    p += 46 + nameLen + extraLen + commentLen;
  }
  return null;
}

function limitStream(source: ReadableStream<Uint8Array>, limit: number): ReadableStream<Uint8Array> {
  const reader = source.getReader();
  let remaining = limit;
  return new ReadableStream<Uint8Array>({
    async pull(controller) {
      if (remaining <= 0) {
        controller.close();
        reader.cancel().catch(() => {});
        return;
      }
      const { done, value } = await reader.read();
      if (done || !value) {
        controller.close();
        return;
      }
      if (value.byteLength <= remaining) {
        remaining -= value.byteLength;
        controller.enqueue(value);
      } else {
        controller.enqueue(value.subarray(0, remaining));
        remaining = 0;
        controller.close();
        reader.cancel().catch(() => {});
      }
    },
    cancel(reason) {
      return reader.cancel(reason);
    },
  });
}

async function readExactly(reader: ReadableStreamDefaultReader<Uint8Array>, n: number, initial: Uint8Array): Promise<{ head: Uint8Array; rest: Uint8Array } | null> {
  const chunks: Uint8Array[] = [initial];
  let size = initial.byteLength;
  while (size < n) {
    const { done, value } = await reader.read();
    if (done || !value) return null;
    chunks.push(value);
    size += value.byteLength;
  }
  const all = new Uint8Array(size);
  let off = 0;
  for (const c of chunks) { all.set(c, off); off += c.byteLength; }
  return { head: all.subarray(0, n), rest: all.subarray(n) };
}

function prepend(prefix: Uint8Array, reader: ReadableStreamDefaultReader<Uint8Array>): ReadableStream<Uint8Array> {
  let sent = prefix.byteLength === 0;
  return new ReadableStream<Uint8Array>({
    async pull(controller) {
      if (!sent) {
        sent = true;
        controller.enqueue(prefix);
        return;
      }
      const { done, value } = await reader.read();
      if (done || !value) controller.close();
      else controller.enqueue(value);
    },
    cancel(reason) {
      return reader.cancel(reason);
    },
  });
}

async function serveFromReleaseZip(book: ManifestBook, slug: string, head: boolean): Promise<Response | null> {
  const zipUrl = book.download;
  const entryName = book.zipEntry;
  if (!zipUrl || !entryName || !/^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/releases\/download\//.test(zipUrl)) return null;
  let entry: ZipEntry | null;
  try {
    entry = await locateZipEntry(zipUrl, entryName);
  } catch {
    return null;
  }
  if (!entry || (entry.flags & 0x1) !== 0 || ![0, 8].includes(entry.method)) return null;

  const headers = baseHeaders(slug, "edge-zip");
  headers.set("Accept-Ranges", "none");
  headers.set("Content-Length", String(entry.uncompressedSize));
  if (book.pdfSha256) headers.set("ETag", `"sha256-${book.pdfSha256}"`);
  if (head) return new Response(null, { status: 200, headers });

  let res: Response;
  try {
    res = await fetchRange(zipUrl, entry.localHeaderOffset);
  } catch {
    return null;
  }
  if ((res.status !== 206 && res.status !== 200) || !res.body) {
    await res.body?.cancel();
    return null;
  }
  const reader = res.body.getReader();
  const fixed = await readExactly(reader, 30, new Uint8Array(0));
  if (!fixed) return null;
  const lv = new DataView(fixed.head.buffer, fixed.head.byteOffset, fixed.head.byteLength);
  if (lv.getUint32(0, true) !== 0x04034b50) {
    reader.cancel().catch(() => {});
    return null;
  }
  const nameLen = lv.getUint16(26, true);
  const extraLen = lv.getUint16(28, true);
  const skip = nameLen + extraLen;
  const afterVar = skip <= fixed.rest.byteLength
    ? { rest: fixed.rest.subarray(skip) }
    : await (async () => {
        const more = await readExactly(reader, skip - fixed.rest.byteLength, new Uint8Array(0));
        return more ? { rest: more.rest } : null;
      })();
  if (!afterVar) return null;
  const compressed = limitStream(prepend(afterVar.rest, reader), entry.compressedSize);
  const body = entry.method === 8
    ? compressed.pipeThrough(new DecompressionStream("deflate-raw") as unknown as ReadableWritablePair<Uint8Array, Uint8Array>)
    : compressed;
  return new Response(body, { status: 200, headers });
}

// ---------------------------------------------------------------- entry point

export async function handleEbookPdf(request: Request, env: EbookPdfEnv | undefined, slug: string, deps: EbookPdfDeps = {}): Promise<Response> {
  requestFetch = deps.fetchFn ?? fetch;
  const head = request.method === "HEAD";
  if (request.method !== "GET" && !head) {
    return new Response("Method Not Allowed", { status: 405, headers: { Allow: "GET, HEAD" } });
  }

  const bucket = env?.EBOOKS_PDF_BUCKET;
  if (bucket) {
    const r2 = await serveFromR2Binding(bucket, slug, request, head);
    if (r2) return r2;
  }
  const baseUrl = env?.EBOOKS_PDF_R2_BASE_URL;
  if (baseUrl) {
    const r2url = await serveFromR2BaseUrl(baseUrl, slug, request, head);
    if (r2url) return r2url;
  }

  const pages = await serveFromPages(env, slug, request, head);
  if (pages && pages !== "error") return pages;

  const manifest = await loadManifest(env);
  const book = manifest.get(slug);
  if (book) {
    const zipped = await serveFromReleaseZip(book, slug, head);
    if (zipped) return zipped;
  }
  if (pages === "error") return upstreamError(head);
  return notFound(slug, head);
}
