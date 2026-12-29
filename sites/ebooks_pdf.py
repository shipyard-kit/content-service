#!/usr/bin/env python3
"""Publish e-book PDFs, the PDF manifest, the immersive reader and pdf.js into a Pages bundle.

Usage: ebooks_pdf.py KNOWLEDGE_REPO PAGES_BUNDLE

- Reads knowledge/ebooks/catalog.json (14 books, Release vYYYY.MM.DD assets).
- For every book, locates its Release ZIP:
    1. $EBOOKS_RELEASE_DIR/<asset>.zip (explicit local cache)
    2. /workspace/ebooks-pdf-reader/rel/<asset>.zip (local research cache, if present)
    3. download from the public catalog download URL (CI)
  The ZIP SHA-256 is checked against the Release SHA256SUMS when available.
- PDFs smaller than the Cloudflare Pages single-file limit (20 MiB) are written to
  <bundle>/ebooks/pdf/<slug>.pdf. Larger PDFs (it-history) are not written; the
  edge Worker serves them from R2 or by streaming the Release ZIP.
- Writes <bundle>/ebooks/pdf/manifest.json, the reader pages
  <bundle>/ebooks/reader/index.html and <bundle>/ebooks/en/reader/index.html,
  and pdf.js under <bundle>/ebooks/assets/pdfjs/.
"""

from __future__ import annotations

import hashlib
import io
import json
import os
import shutil
import sys
import urllib.request
import zipfile
from pathlib import Path

SITES_DIR = Path(__file__).resolve().parent
READER_SRC = SITES_DIR / "ebooks-reader"
STATIC_LIMIT = 20 * 1024 * 1024
LOCAL_CACHE_HINTS = [Path("/workspace/ebooks-pdf-reader/rel")]
USER_AGENT = "content-service-ebooks-pdf/1.0 (+https://github.com/shipyard-kit/content-service)"

# Books whose current Release ZIP only ships part of the series.
PARTIAL_NOTES = {
    "devops-solutions": {
        "zh": "当前 Release ZIP 仅包含《04-GitOps 与渐进发布解决方案》一册。",
        "en": "The current Release ZIP only contains the GitOps & progressive delivery volume.",
    }
}


def fetch(url: str, timeout: int = 120) -> bytes:
    req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return resp.read()


def cache_dirs() -> list[Path]:
    dirs: list[Path] = []
    env = os.environ.get("EBOOKS_RELEASE_DIR", "").strip()
    if env:
        dirs.append(Path(env))
    dirs.extend(d for d in LOCAL_CACHE_HINTS if d.is_dir())
    return dirs


def load_release_sums(release_base: str, dirs: list[Path]) -> dict[str, str]:
    raw: bytes | None = None
    for d in dirs:
        candidate = d / "SHA256SUMS"
        if candidate.is_file():
            raw = candidate.read_bytes()
            break
    if raw is None:
        try:
            raw = fetch(f"{release_base}/SHA256SUMS", timeout=60)
        except Exception as exc:  # noqa: BLE001 - checksum file is optional
            print(f"ebooks-pdf: SHA256SUMS unavailable ({exc}); skipping ZIP checksum verification")
            return {}
    sums: dict[str, str] = {}
    for line in raw.decode("utf-8", "replace").splitlines():
        parts = line.split()
        if len(parts) == 2:
            sums[parts[1].lstrip("*")] = parts[0].lower()
    return sums


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def locate_zip(asset: str, url: str, dirs: list[Path], download_dir: Path) -> tuple[Path, str]:
    for d in dirs:
        candidate = d / asset
        if candidate.is_file() and candidate.stat().st_size > 0:
            return candidate, f"cache:{d}"
    download_dir.mkdir(parents=True, exist_ok=True)
    target = download_dir / asset
    if not target.is_file():
        print(f"ebooks-pdf: downloading {url}")
        data = fetch(url, timeout=600)
        target.write_bytes(data)
    return target, "download"


def pick_pdf(zf: zipfile.ZipFile, version: str) -> zipfile.ZipInfo:
    pdfs = [i for i in zf.infolist() if not i.is_dir() and i.filename.lower().endswith(".pdf") and not i.filename.startswith("__MACOSX/")]
    if not pdfs:
        raise SystemExit(f"ebooks-pdf: no PDF inside release ZIP for version {version}")
    if len(pdfs) == 1:
        return pdfs[0]
    versioned = [i for i in pdfs if version and version in Path(i.filename).name]
    pool = versioned or pdfs
    return max(pool, key=lambda i: i.file_size)


def main() -> None:
    if len(sys.argv) != 3:
        raise SystemExit("usage: ebooks_pdf.py KNOWLEDGE_REPO PAGES_BUNDLE")
    knowledge = Path(sys.argv[1]).resolve()
    bundle = Path(sys.argv[2]).resolve()
    catalog_path = knowledge / "CN" / "ebooks" / "catalog.json"
    if not catalog_path.is_file():
        catalog_path = knowledge / "ebooks" / "catalog.json"
    catalog = json.loads(catalog_path.read_text(encoding="utf-8"))
    en_titles: dict[str, str] = {}
    en_catalog_path = knowledge / "EN" / "ebooks" / "catalog.json"
    if en_catalog_path.is_file():
        en_catalog = json.loads(en_catalog_path.read_text(encoding="utf-8"))
        for item in en_catalog.get("books", []):
            if item.get("slug") and item.get("title"):
                en_titles[item["slug"]] = item["title"]
    release = catalog.get("release", {}).get("version") or catalog.get("source", {}).get("release", "")
    repository = catalog.get("source", {}).get("repository", "shipyard-kit/ebooks")
    books = catalog.get("books", [])
    if not books:
        print("ebooks-pdf: catalog has no books; nothing to publish")
        return

    pdf_dir = bundle / "ebooks" / "pdf"
    pdf_dir.mkdir(parents=True, exist_ok=True)
    dirs = cache_dirs()
    download_dir = Path(os.environ.get("EBOOKS_RELEASE_DOWNLOAD_DIR", "") or (bundle.parent / ".ebooks-release-cache"))
    first_download = books[0].get("download", "")
    release_base = first_download.rsplit("/", 1)[0] if "/" in first_download else f"https://github.com/{repository}/releases/download/{release}"
    sums = load_release_sums(release_base, dirs)

    entries = []
    static_count = 0
    edge_count = 0
    for book in books:
        slug = book["slug"]
        url = book["download"]
        asset = url.rsplit("/", 1)[1]
        zip_path, origin = locate_zip(asset, url, dirs, download_dir)
        zip_sha = sha256_file(zip_path)
        expected = sums.get(asset)
        if expected and expected != zip_sha:
            raise SystemExit(f"ebooks-pdf: SHA-256 mismatch for {asset}: {zip_sha} != {expected}")
        with zipfile.ZipFile(zip_path) as zf:
            info = pick_pdf(zf, book.get("version", ""))
            pdf_count = sum(1 for i in zf.infolist() if i.filename.lower().endswith(".pdf"))
            digest = hashlib.sha256()
            static = info.file_size < STATIC_LIMIT
            target = pdf_dir / f"{slug}.pdf"
            if static:
                with zf.open(info) as src, target.open("wb") as dst:
                    for chunk in iter(lambda: src.read(1 << 20), b""):
                        digest.update(chunk)
                        dst.write(chunk)
                static_count += 1
            else:
                with zf.open(info) as src:
                    for chunk in iter(lambda: src.read(1 << 20), b""):
                        digest.update(chunk)
                if target.exists():
                    target.unlink()
                edge_count += 1
        entry = {
            "slug": slug,
            "title": book.get("title", slug),
            "version": book.get("version", ""),
            "pdf": f"/ebooks/pdf/{slug}.pdf",
            "chapters": f"/ebooks/{slug}/",
            "reader": f"/ebooks/reader/?book={slug}",
            "readerEn": f"/ebooks/en/reader/?book={slug}",
            "download": url,
            "release": release,
            "zipAsset": asset,
            "zipSha256": zip_sha,
            "zipEntry": info.filename,
            "zipEntryMethod": info.compress_type,
            "bytes": info.file_size,
            "pdfSha256": digest.hexdigest(),
            "static": static,
            "delivery": ["r2", "pages"] if static else ["r2", "edge-zip"],
            "pdfCountInZip": pdf_count,
            "source": origin.split(":", 1)[0],
        }
        if slug in en_titles:
            entry["titleEn"] = en_titles[slug]
        if slug in PARTIAL_NOTES:
            entry["note"] = PARTIAL_NOTES[slug]
        elif pdf_count > 1:
            entry["note"] = {
                "zh": f"Release ZIP 含 {pdf_count} 个 PDF，阅读器使用 {Path(info.filename).name}。",
                "en": f"The Release ZIP contains {pdf_count} PDFs; the reader uses {Path(info.filename).name}.",
            }
        entries.append(entry)
        print(
            f"ebooks-pdf: {slug:<34} {info.file_size / 1048576:7.2f} MiB "
            f"{'static' if static else 'edge (R2 / ZIP stream)'} <- {asset} [{origin}]"
        )

    manifest = {
        "schemaVersion": 1,
        "release": release,
        "repository": repository,
        "pdfBase": "/ebooks/pdf/",
        "staticLimitBytes": STATIC_LIMIT,
        "deliveryOrder": ["r2", "pages", "edge-zip"],
        "books": entries,
    }
    (pdf_dir / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    # Reader pages (standalone full-viewport layout, independent from the OINK three-column shell).
    for lang, dest in (("zh", bundle / "ebooks" / "reader"), ("en", bundle / "ebooks" / "en" / "reader")):
        dest.mkdir(parents=True, exist_ok=True)
        html = (READER_SRC / f"reader.{lang}.html").read_text(encoding="utf-8")
        (dest / "index.html").write_text(html, encoding="utf-8")
    assets = bundle / "ebooks" / "assets" / "reader"
    assets.mkdir(parents=True, exist_ok=True)
    for name in ("reader.css", "reader.js"):
        shutil.copyfile(READER_SRC / name, assets / name)
    pdfjs_dest = bundle / "ebooks" / "assets" / "pdfjs"
    if pdfjs_dest.exists():
        shutil.rmtree(pdfjs_dest)
    shutil.copytree(READER_SRC / "pdfjs", pdfjs_dest)

    print(f"ebooks-pdf: manifest with {len(entries)} books ({static_count} static PDFs, {edge_count} edge-only) -> /ebooks/pdf/manifest.json")


if __name__ == "__main__":
    main()
