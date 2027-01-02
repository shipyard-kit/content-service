"""Check rendered assets and canonical articles before publishing the Pages bundle."""

import argparse
import json
import re
from xml.etree import ElementTree
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urljoin, urlsplit

CANONICAL_HOST = "xworktech.com"
COLUMNS = (
    "00-global", "01-id-security", "02-iac-devops", "03-observability",
    "04-infra-platform", "05-data-ai", "06-workshops", "07-product-updates",
)


class Page(HTMLParser):
    def __init__(self, source):
        super().__init__(convert_charrefs=True)
        self.links = []
        self.assets = []
        self.canonical = None
        self.translations = set()
        self.template = None
        self.template_options = set()
        self.feed(source)

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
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


def verify(root, report, template):
    def path_for(route):
        return root / unquote(route.lstrip("/"))

    def require(file):
        if not file.is_file() or not file.stat().st_size:
            raise SystemExit(f"Missing or empty: {file}")
        return file

    blogs = root / "blogs"
    for prefix in ("", "en/"):
        for name in ("index.html", "index.md", "index.xml", "llms.txt", "navigation.json"):
            require(blogs / prefix / name)
        for column in COLUMNS:
            require(blogs / prefix / column / "index.html")
        home = Page((blogs / prefix / "index.html").read_text())
        if home.template != template:
            raise SystemExit(f"{prefix or 'zh'} rendered {home.template}, expected {template}")
        if home.template_options != {"journal", "topics", "reading"} - {template}:
            raise SystemExit(f"{prefix or 'zh'} is missing alternative blog templates")

    for asset in ("css/*.css", "js/*.js", "offline-search-index.*.json", "webfonts/*.woff2"):
        if not list(blogs.glob(asset)):
            raise SystemExit(f"No generated asset matches {asset}")

    if sum(report["articles"].values()) != len(set(report["pages"].values())):
        raise SystemExit("Two knowledge files have the same public URL")
    translations = 0
    for route in report["pages"].values():
        file = require(path_for(route) / "index.html")
        require(path_for(route) / "index.md")
        page = Page(file.read_text())
        if not page.canonical or unquote(page.canonical) != unquote(f"https://{CANONICAL_HOST}{route}"):
            raise SystemExit(f"Unexpected canonical for {route}: {page.canonical}")
        if any(item != page.canonical for item in page.translations):
            translations += 1
    if translations != report["pairs"] * 2:
        raise SystemExit(f"Expected {report['pairs'] * 2} translated pages, found {translations}")

    missing = set()
    for file in blogs.rglob("*.html"):
        relative = "/" + file.relative_to(root).as_posix()
        if relative.endswith("/index.html"):
            relative = relative.removesuffix("index.html")
        page = Page(file.read_text())
        for link, is_asset in [(x, False) for x in page.links] + [(x, True) for x in page.assets]:
            parsed = urlsplit(link)
            if parsed.scheme not in {"", "https", "http"} or (parsed.netloc and parsed.netloc != CANONICAL_HOST):
                continue
            path = urlsplit(urljoin(relative, parsed.path)).path
            if not path.startswith("/blogs/"):
                if is_asset:
                    missing.add((relative, link))
                continue
            target = path_for(path)
            if not target.is_file() and not (target / "index.html").is_file() and path not in report["legacy"]:
                missing.add((relative, link))
    if missing:
        sample = "\n".join(f"{page} -> {link}" for page, link in sorted(missing)[:30])
        raise SystemExit(f"{len(missing)} unresolved mounted URLs:\n{sample}")

    for file in blogs.rglob("*.css"):
        for value in re.findall(r"url\(\s*['\"]?([^'\")]+)", file.read_text()):
            if value.startswith(("/css/", "/js/", "/webfonts/", "/fonts/")):
                raise SystemExit(f"Root asset in {file}: {value}")
    print(f"Verified {len(report['pages'])} articles, {report['pairs']} translation pairs, {template} template")


def verify_docs(root):
    manifest = json.loads((root / "manifest.json").read_text())
    for document in (root / "docs").rglob("*.html"):
        try:
            document.read_text(encoding="utf-8")
        except UnicodeDecodeError as error:
            raise SystemExit(f"Invalid UTF-8 in {document}: {error}") from error
    routes = re.findall(r"\]\((https?://[^)]+)\)", (root / "docs/llms.txt").read_text())
    sitemap = ElementTree.parse(root / "docs/sitemap.xml")
    locations = {unquote(element.text) for element in sitemap.findall(".//{*}loc")}
    if len(routes) != manifest["docCount"] or len(locations) != len(routes) + 1:
        raise SystemExit("The docs Markdown index or sitemap is incomplete")
    for route in routes:
        parsed = urlsplit(route)
        if not parsed.path.startswith("/docs/") or not parsed.path.endswith("/index.md"):
            raise SystemExit(f"Invalid docs Markdown URL: {route}")
        target = root / unquote(parsed.path.lstrip("/"))
        if not target.is_file() or unquote(route.removesuffix("/index.md")) not in locations:
            raise SystemExit(f"Missing docs Markdown representation: {route}")
    print(f"Verified {len(routes)} canonical Markdown documents and the docs sitemap")


def verify_ebooks(root):
    for rel in ("ebooks/index.html", "ebooks/index.md", "ebooks/llms.txt"):
        file = root / rel
        if not file.is_file() or not file.stat().st_size:
            raise SystemExit(f"Missing or empty: {file}")
        try:
            file.read_text(encoding="utf-8")
        except UnicodeDecodeError as error:
            raise SystemExit(f"Invalid UTF-8 in {file}: {error}") from error
    print("Verified ebooks index.html, index.md, and llms.txt")


def extend_redirects(root, report):
    file = root / "_redirects"
    existing = file.read_text().replace("/blog /blogs 301\n", "/blog /blogs/ 301\n")
    aliases = report["legacy"]
    if set(aliases) & set(report["pages"].values()):
        raise SystemExit("A legacy redirect shadows a canonical article")
    lines = []
    for source, target in sorted(aliases.items()):
        for form in (source.rstrip("/"), source):
            line = f"{form} {target} 301"
            if len(line) > 1000:
                raise SystemExit(f"Pages redirect exceeds its size limit: {source}")
            lines.append(line)
    if len(lines) + len(existing.splitlines()) > 2000:
        raise SystemExit("Blog aliases exceed the Pages redirect limit")
    file.write_text("\n".join(lines) + "\n" + existing)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("bundle", type=Path)
    parser.add_argument("report", type=Path)
    parser.add_argument("template", choices=("journal", "topics", "reading"))
    parser.add_argument("--write-redirects", action="store_true")
    args = parser.parse_args()
    data = json.loads(args.report.read_text())
    verify(args.bundle, data, args.template)
    if args.write_redirects:
        verify_docs(args.bundle)
        verify_ebooks(args.bundle)
        extend_redirects(args.bundle, data)
