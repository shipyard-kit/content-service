"""Verify unified OINK v1.9.1 static bundle (/docs/, /blogs/, /ebooks/) and emit Pages/Nginx metadata."""

import argparse
import json
import re
from datetime import datetime, timezone
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urljoin, urlsplit
from xml.etree import ElementTree

CANONICAL_HOST = "xworktech.com"
BLOG_COLUMNS = (
    "00-global", "01-id-security", "02-iac-devops", "03-observability",
    "04-infra-platform", "05-data-ai", "06-workshops", "07-product-updates",
)
CF_PAGES_MAX_FILES = 18_000
CF_PAGES_MAX_FILE_BYTES = 20 * 1024 * 1024
CF_PAGES_MAX_REDIRECTS = 1_800


class Page(HTMLParser):
    def __init__(self, source: str):
        super().__init__(convert_charrefs=True)
        self.links = []
        self.assets = []
        self.canonical = None
        self.translations = set()
        self.template = None
        self.template_options = set()
        self.page_stats_paths = []
        self.page_stats_endpoints = []
        self.feed(source)

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if attrs.get("data-page-stats-path"):
            self.page_stats_paths.append(attrs["data-page-stats-path"])
        if attrs.get("data-page-stats-endpoint"):
            self.page_stats_endpoints.append(attrs["data-page-stats-endpoint"])
        if attrs.get("data-blog-template"):
            self.template = attrs["data-blog-template"]
        if tag == "template" and attrs.get("data-blog-layout-option"):
            self.template_options.add(attrs["data-blog-layout-option"])
        if tag == "link" and attrs.get("href"):
            href = attrs["href"]
            if attrs.get("rel") == "canonical":
                self.canonical = href
            elif attrs.get("rel") == "alternate" and attrs.get("hreflang"):
                self.translations.add(href)
            elif attrs.get("rel") in {"stylesheet", "icon", "preload", "modulepreload", "apple-touch-icon"}:
                self.assets.append(href)
            else:
                self.links.append(href)
        if tag == "a" and attrs.get("href"):
            self.links.append(attrs["href"])
        if tag in {"img", "script", "video", "audio", "source"} and attrs.get("src"):
            self.assets.append(attrs["src"])
        for name, value in attrs.items():
            if value and name in {"data-offline-search-index-json-src", "data-offline-search-body-json-src"}:
                self.assets.append(value)


def require(file: Path) -> Path:
    if not file.is_file() or not file.stat().st_size:
        raise SystemExit(f"Missing or empty: {file}")
    return file


def verify_section_assets(root: Path, prefix: str):
    base = root / prefix
    for name in ("index.html", "index.md", "llms.txt", "sitemap.xml", "navigation.json"):
        require(base / name)
    for pattern in ("css/*.css", "js/*.js", "offline-search-index.*.json", "webfonts/*.woff2"):
        if not list(base.glob(pattern)):
            raise SystemExit(f"/{prefix}/ missing generated asset matching {pattern}")
    for css in base.rglob("*.css"):
        for value in re.findall(r"url\(\s*['\"]?([^'\")]+)", css.read_text(encoding="utf-8")):
            if value.startswith(("/css/", "/js/", "/webfonts/", "/fonts/")):
                raise SystemExit(f"Root-relative asset leak in {css}: {value}")


def verify_page_stats(file: Path, prefix: str, expected_path: str | None = None):
    page = Page(file.read_text(encoding="utf-8"))
    if not page.page_stats_paths:
        raise SystemExit(f"Missing data-page-stats-path in {file}")
    if expected_path is not None:
        actual_norm = unquote(page.page_stats_paths[0]).rstrip("/") + "/"
        expected_norm = unquote(expected_path).rstrip("/") + "/"
        if actual_norm != expected_norm:
            raise SystemExit(
                f"Unexpected data-page-stats-path in {file}: {page.page_stats_paths[0]} (expected {expected_path})"
            )
    expected_endpoint = f"/{prefix}/_api/page-stats"
    if expected_endpoint not in page.page_stats_endpoints:
        raise SystemExit(f"Missing {expected_endpoint} in {file}: {page.page_stats_endpoints}")
    if not any(re.search(r"/js/page-stats\.[^/\"']+\.js$", asset) for asset in page.assets):
        raise SystemExit(f"Missing fingerprinted page-stats JS asset in {file}")


def verify_blogs(root: Path, blog_report: dict, template: str):
    def path_for(route: str) -> Path:
        return root / unquote(route.lstrip("/"))

    verify_section_assets(root, "blogs")
    blogs = root / "blogs"
    for prefix in ("", "en/"):
        for name in ("index.html", "index.md", "index.xml", "llms.txt", "navigation.json"):
            require(blogs / prefix / name)
        for column in BLOG_COLUMNS:
            require(blogs / prefix / column / "index.html")
        home = Page((blogs / prefix / "index.html").read_text(encoding="utf-8"))
        if home.template != template:
            raise SystemExit(f"blogs/{prefix} rendered {home.template}, expected {template}")
        if home.template_options != {"journal", "topics", "reading"} - {template}:
            raise SystemExit(f"blogs/{prefix} missing alternative blog templates")
        verify_page_stats(blogs / prefix / "index.html", "blogs", f"/blogs/{prefix}")

    if sum(blog_report["articles"].values()) != len(set(blog_report["pages"].values())):
        raise SystemExit("Two knowledge blog files share the same public URL")

    translations = 0
    for route in blog_report["pages"].values():
        file = require(path_for(route) / "index.html")
        require(path_for(route) / "index.md")
        verify_page_stats(file, "blogs", route)
        page = Page(file.read_text(encoding="utf-8"))
        if not page.canonical or unquote(page.canonical) != unquote(f"https://{CANONICAL_HOST}{route}"):
            raise SystemExit(f"Unexpected canonical for {route}: {page.canonical}")
        if any(item != page.canonical for item in page.translations):
            translations += 1
    if translations != blog_report["pairs"] * 2:
        raise SystemExit(f"Expected {blog_report['pairs'] * 2} translated blog pages, found {translations}")
    print(f"Verified /blogs/: {len(blog_report['pages'])} articles, {blog_report['pairs']} pairs, template={template}")


def verify_docs(root: Path, docs_report: dict, baseline_file: Path | None, require_full_parity: bool = False):
    verify_section_assets(root, "docs")
    for prefix in ("", "en/"):
        doc_home = root / "docs" / prefix / "index.html"
        if doc_home.is_file():
            verify_page_stats(doc_home, "docs", f"/docs/{prefix}")
    sitemap = ElementTree.parse(root / "docs/sitemap.xml")
    locations = set()
    for el in sitemap.findall(".//{*}loc"):
        if not el.text:
            continue
        loc = unquote(el.text)
        if loc.endswith("/sitemap.xml") and "/docs/" in loc:
            rel = loc.split("/docs/", 1)[1]
            child = root / "docs" / rel
            if child.exists():
                child_tree = ElementTree.parse(child)
                locations.update(unquote(c.text) for c in child_tree.findall(".//{*}loc") if c.text)
                continue
        locations.add(loc)
    if len(locations) < 50:
        raise SystemExit(f"docs/sitemap.xml is unexpectedly sparse: {len(locations)}")

    checked = 0
    zh_count = 0
    en_count = 0
    missing_docs = []
    for route in docs_report.get("pages", {}):
        if route.startswith("/docs/en/"):
            en_count += 1
        else:
            zh_count += 1
        rel = unquote(route.lstrip("/"))
        html_file = root / rel / "index.html"
        md_file = root / rel / "index.md"
        if not html_file.is_file() or not md_file.is_file():
            # Hugo normalizes certain CJK/mixed-case frontmatter URLs to lowercase; check lowercase fallback.
            lower_rel = rel.lower()
            lower_html = root / lower_rel / "index.html"
            if lower_html.is_file() and (root / lower_rel / "index.md").is_file():
                verify_page_stats(lower_html, "docs")
                checked += 1
                continue
            missing_docs.append(route)
            continue
        verify_page_stats(html_file, "docs", route)
        checked += 1
    if missing_docs:
        sample = "\n".join(missing_docs[:20])
        raise SystemExit(f"Missing {len(missing_docs)} docs pages:\n{sample}")

    if require_full_parity and zh_count != en_count:
        raise SystemExit(f"Docs bilingual parity required: {zh_count} zh vs {en_count} en")

    if baseline_file and baseline_file.is_file():
        expected = [line.strip() for line in baseline_file.read_text(encoding="utf-8").splitlines() if line.strip()]
        missing = []
        for route in expected:
            rel = unquote(route.lstrip("/"))
            if not (root / rel / "index.html").is_file():
                missing.append(route)
        if missing:
            sample = "\n".join(missing[:25])
            raise SystemExit(f"Baseline /docs/ route parity failed ({len(missing)} missing):\n{sample}")
        print(f"Verified /docs/ baseline parity: {len(expected)}/{len(expected)} routes present")

    print(
        f"Verified /docs/: {docs_report.get('pageCount', 0)} pages "
        f"({zh_count} zh, {en_count} en, {docs_report.get('pairs', 0)} pairs), {len(locations)} sitemap URLs"
    )


def verify_ebooks(root: Path, ebooks_report: dict, require_full_parity: bool = False):
    verify_section_assets(root, "ebooks")
    for prefix in ("", "en/"):
        ebook_home = root / "ebooks" / prefix / "index.html"
        if ebook_home.is_file():
            verify_page_stats(ebook_home, "ebooks", f"/ebooks/{prefix}")
    zh_routes = 0
    en_routes = 0
    for route in ebooks_report.get("routes", {}):
        if route.startswith("/ebooks/en/"):
            en_routes += 1
        else:
            zh_routes += 1
        rel = unquote(route.lstrip("/"))
        html_file = require(root / rel / "index.html")
        require(root / rel / "index.md")
        verify_page_stats(html_file, "ebooks", route)
    if require_full_parity and ebooks_report.get("zhChapterCount", 0) != ebooks_report.get("enChapterCount", 0):
        raise SystemExit(
            f"Ebooks bilingual parity required: {ebooks_report.get('zhChapterCount', 0)} zh vs "
            f"{ebooks_report.get('enChapterCount', 0)} en chapters"
        )
    print(
        f"Verified /ebooks/: {ebooks_report.get('bookCount', 0)} books "
        f"({ebooks_report.get('enBookCount', 0)} en), {ebooks_report.get('chapterCount', 0)} chapters "
        f"({ebooks_report.get('zhChapterCount', 0)} zh, {ebooks_report.get('enChapterCount', 0)} en, "
        f"{ebooks_report.get('pairs', 0)} pairs, l2={ebooks_report.get('l2Enabled')})"
    )


def verify_ebook_pdfs(root: Path, ebooks_report: dict):
    """Immersive PDF reader assets, PDF manifest and shelf links."""
    ebooks = root / "ebooks"
    manifest_file = require(ebooks / "pdf" / "manifest.json")
    manifest = json.loads(manifest_file.read_text(encoding="utf-8"))
    books = manifest.get("books") or []
    if len(books) != ebooks_report.get("bookCount", len(books)):
        raise SystemExit(f"ebooks/pdf/manifest.json lists {len(books)} books, expected {ebooks_report.get('bookCount')}")
    static = 0
    for book in books:
        slug = book["slug"]
        if book.get("pdf") != f"/ebooks/pdf/{slug}.pdf":
            raise SystemExit(f"Unexpected PDF URL for {slug}: {book.get('pdf')}")
        pdf = ebooks / "pdf" / f"{slug}.pdf"
        if book.get("static"):
            require(pdf)
            if pdf.read_bytes()[:5] != b"%PDF-":
                raise SystemExit(f"{pdf} is not a PDF")
            static += 1
        elif pdf.exists():
            raise SystemExit(f"{pdf} exceeds the static limit but was published as a Pages asset")
        require(ebooks / slug / "index.html")
    for rel in ("reader/index.html", "en/reader/index.html", "assets/reader/reader.js", "assets/reader/reader.css",
                "assets/pdfjs/pdf.min.mjs", "assets/pdfjs/pdf.worker.min.mjs"):
        require(ebooks / rel)
    for rel in ("reader/index.html", "en/reader/index.html"):
        reader_html = (ebooks / rel).read_text(encoding="utf-8")
        if 'data-page-stats-endpoint="/ebooks/_api/page-stats"' not in reader_html or 'data-stat="human"' not in reader_html:
            raise SystemExit(f"Missing page-stats markup in {ebooks / rel}")

    def actions(html: str) -> list[str]:
        return re.findall(r'<div class="?xworktech-ebook-actions"?>(.*?)</div>', html, flags=re.S)

    zh = actions((ebooks / "index.html").read_text(encoding="utf-8"))
    en = actions((ebooks / "en" / "index.html").read_text(encoding="utf-8"))
    for book in books:
        slug = book["slug"]
        if not any(f'href="/ebooks/reader/?book={slug}"' in block or f"href=/ebooks/reader/?book={slug}" in block for block in zh):
            raise SystemExit(f"/ebooks/ card for {slug} does not link 在线阅读 to the PDF reader")
        if not any(f'href="/ebooks/en/reader/?book={slug}"' in block or f"href=/ebooks/en/reader/?book={slug}" in block for block in en):
            raise SystemExit(f"/ebooks/en/ card for {slug} does not link Read Online to the PDF reader")
    print(f"Verified /ebooks/ PDF reader: {len(books)} books in manifest, {static} static PDFs, reader pages present")


def verify_no_ad_leakage(root: Path, ebooks_report: dict | None = None):
    """Ensure ad slots and sidebar-ads scripts NEVER appear on /docs/*, index/list, or shelf pages."""
    forbidden_markers = ("data-xw-ad-slot", "sidebar-ads")
    checked_paths: list[Path] = []

    docs_dir = root / "docs"
    if docs_dir.is_dir():
        checked_paths.extend(sorted(docs_dir.rglob("*.html")))

    blogs_dir = root / "blogs"
    if blogs_dir.is_dir():
        for rel in ("index.html", "en/index.html"):
            candidate = blogs_dir / rel
            if candidate.is_file():
                checked_paths.append(candidate)
        checked_paths.extend(sorted(blogs_dir.glob("0*/index.html")))
        checked_paths.extend(sorted(blogs_dir.glob("en/0*/index.html")))
        for tax_dir in ("tags", "en/tags", "categories", "en/categories"):
            tpath = blogs_dir / tax_dir
            if tpath.is_dir():
                checked_paths.extend(sorted(tpath.rglob("*.html")))

    ebooks_dir = root / "ebooks"
    if ebooks_dir.is_dir():
        for rel in ("index.html", "en/index.html", "reader/index.html", "en/reader/index.html"):
            candidate = ebooks_dir / rel
            if candidate.is_file():
                checked_paths.append(candidate)
        for slug in sorted((ebooks_report or {}).get("books") or {}):
            for book_root in (ebooks_dir / slug / "index.html", ebooks_dir / "en" / slug / "index.html"):
                if book_root.is_file():
                    checked_paths.append(book_root)

    leaks: list[str] = []
    seen: set[Path] = set()
    for html_file in checked_paths:
        if html_file in seen or not html_file.is_file():
            continue
        seen.add(html_file)
        content = html_file.read_text(encoding="utf-8")
        for marker in forbidden_markers:
            if marker in content:
                leaks.append(f"{html_file.relative_to(root)} contains forbidden ad marker '{marker}'")

    if leaks:
        sample = "\n".join(leaks[:25])
        raise SystemExit(f"Ad slot leakage detected ({len(leaks)} violations):\n{sample}")
    print(f"Verified zero ad leakage across {len(seen)} docs/index/shelf HTML files")



def verify_no_double_prefix(root: Path):
    """Fail build if any HTML references double-mounted /docs/docs/, /ebooks/ebooks/, or /blogs/blogs/ paths."""
    pattern = re.compile(r"(?:docs/docs|ebooks/ebooks|blogs/blogs)/")
    violations: list[str] = []
    for html_file in sorted(root.rglob("*.html")):
        text = html_file.read_text(encoding="utf-8", errors="ignore")
        if pattern.search(text):
            violations.append(str(html_file.relative_to(root)))
    if violations:
        sample = "\n".join(violations[:20])
        raise SystemExit(f"Double-prefix path detected in {len(violations)} HTML files:\n{sample}")
    print("Verified zero double-prefix (/docs/docs/, /ebooks/ebooks/, /blogs/blogs/) references")


def verify_cf_quotas(root: Path):
    total_files = 0
    oversized = []
    for p in root.rglob("*"):
        if not p.is_file():
            continue
        total_files += 1
        sz = p.stat().st_size
        if sz > CF_PAGES_MAX_FILE_BYTES:
            oversized.append((str(p.relative_to(root)), sz))
    if total_files > CF_PAGES_MAX_FILES:
        raise SystemExit(f"CF Pages file quota exceeded: {total_files} > {CF_PAGES_MAX_FILES}")
    if oversized:
        raise SystemExit(f"CF Pages single-file quota exceeded: {oversized[:10]}")
    print(f"Verified CF Pages quotas: {total_files} files (limit {CF_PAGES_MAX_FILES}), max single file < 20 MiB")


def write_metadata(root: Path, report: dict):
    blog_aliases = (report.get("blogs") or {}).get("legacy") or {}
    lines = [
        "/ /docs/ 302",
        "/blog /blogs/ 301",
        "/blog/* /blogs/:splat 301",
    ]
    nginx_lines = [
        "# Auto-generated from _redirects — do not edit manually.",
        "rewrite ^/blog$ /blogs/ permanent;",
        "rewrite ^/blog/(.*)$ /blogs/$1 permanent;",
    ]
    for source, target in sorted(blog_aliases.items()):
        for form in (source.rstrip("/"), source):
            rule = f"{form} {target} 301"
            if len(rule) > 1000:
                raise SystemExit(f"Pages redirect exceeds size limit: {source}")
            lines.append(rule)
            safe_form = form.replace('"', "")
            safe_target = target.replace('"', "")
            nginx_lines.append(f'location = "{safe_form}" {{ return 301 "{safe_target}"; }}')

    if len(lines) > CF_PAGES_MAX_REDIRECTS:
        raise SystemExit(f"CF Pages redirect limit exceeded: {len(lines)} > {CF_PAGES_MAX_REDIRECTS}")

    (root / "_redirects").write_text("\n".join(lines) + "\n", encoding="utf-8")
    (root / "redirects.nginx.conf").write_text("\n".join(nginx_lines) + "\n", encoding="utf-8")
    (root / "_headers").write_text(
        "/*\n"
        "  Cache-Control: public, max-age=60, s-maxage=300, stale-while-revalidate=86400\n"
        "  X-Content-Type-Options: nosniff\n"
        "  X-Served-By: content-service-cf-pages\n",
        encoding="utf-8",
    )
    manifest = {
        "oinkVersion": "v1.9.1",
        "knowledgeRevision": report.get("knowledgeRevision", ""),
        "ebooksRevision": report.get("ebooksRevision", ""),
        "generatedAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "docCount": (report.get("docs") or {}).get("pageCount", 0),
        "blogCount": len(((report.get("blogs") or {}).get("pages") or {})),
        "ebookCount": (report.get("ebooks") or {}).get("bookCount", 0),
        "ebookChapterCount": (report.get("ebooks") or {}).get("chapterCount", 0),
        "baseUrl": report.get("baseUrl", f"https://{CANONICAL_HOST}"),
    }
    (root / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")


def fix_offline_search_indexes(root: Path):
    """Unescape HTML entities that Hugo template rendering may leave in offline search JSON."""
    import html as _html
    fixed = 0
    for path in root.rglob("offline-search-*.json"):
        raw = path.read_text(encoding="utf-8")
        if "&#" not in raw and "&amp;" not in raw and "&quot;" not in raw:
            json.loads(raw)
            continue
        text = _html.unescape(raw)
        json.loads(text)
        path.write_text(text, encoding="utf-8")
        fixed += 1
    if fixed:
        print(f"Fixed HTML-escaped offline search indexes: {fixed}")


def normalize_sitemap_locs(root: Path):
    """Rewrite sitemap locs that end with /index/ to the canonical trailing-slash URL."""
    changed = 0
    for path in root.rglob("sitemap*.xml"):
        text = path.read_text(encoding="utf-8")
        new, n = re.subn(r"(<loc>https://xworktech\.com/[^<]*?)/index/</loc>", r"\1/</loc>", text)
        if n:
            path.write_text(new, encoding="utf-8")
            changed += n
    if changed:
        print(f"Normalized sitemap /index/ locs: {changed}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("bundle", type=Path)
    parser.add_argument("report", type=Path)
    parser.add_argument("template", choices=("journal", "topics", "reading"))
    parser.add_argument("--baseline-docs-routes", type=Path, default=None)
    parser.add_argument("--require-full-parity", action="store_true")
    parser.add_argument("--write-meta", action="store_true")
    args = parser.parse_args()

    data = json.loads(args.report.read_text(encoding="utf-8"))
    if data.get("blogs"):
        verify_blogs(args.bundle, data["blogs"], args.template)
        if args.require_full_parity:
            zh_b = data["blogs"].get("articles", {}).get("zh", 0)
            en_b = data["blogs"].get("articles", {}).get("en", 0)
            if zh_b != en_b:
                raise SystemExit(f"Blogs bilingual parity required: {zh_b} zh vs {en_b} en")
    if data.get("docs"):
        verify_docs(args.bundle, data["docs"], args.baseline_docs_routes, args.require_full_parity)
    if data.get("ebooks"):
        verify_ebooks(args.bundle, data["ebooks"], args.require_full_parity)
        verify_ebook_pdfs(args.bundle, data["ebooks"])
    verify_no_ad_leakage(args.bundle, data.get("ebooks"))
    verify_no_double_prefix(args.bundle)
    verify_cf_quotas(args.bundle)
    fix_offline_search_indexes(args.bundle)
    normalize_sitemap_locs(args.bundle)
    if args.write_meta:
        write_metadata(args.bundle, data)
