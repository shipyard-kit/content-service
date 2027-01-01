"""Unit tests for ad-slot leakage guards in sites/verify.py."""

import importlib.util
import tempfile
import unittest
from pathlib import Path

VERIFY_PATH = Path(__file__).resolve().parents[1] / "verify.py"
spec = importlib.util.spec_from_file_location("sites_verify", VERIFY_PATH)
assert spec and spec.loader
verify = importlib.util.module_from_spec(spec)
spec.loader.exec_module(verify)


def _write(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


class VerifyNoAdLeakageTests(unittest.TestCase):
    def _seed_clean_bundle(self, root: Path) -> None:
        clean_html = "<!doctype html><html><body><main>clean</main></body></html>"
        ad_html = (
            '<!doctype html><html><body>'
            '<aside class="xw-sidebar-ad-slot" data-xw-ad-slot hidden></aside>'
            '<script defer src="/blogs/js/sidebar-ads.deadbeef.js"></script>'
            '</body></html>'
        )
        # Disallowed pages (all clean)
        for rel in (
            "docs/index.html",
            "docs/en/index.html",
            "docs/guide/getting-started/index.html",
            "blogs/index.html",
            "blogs/en/index.html",
            "blogs/00-global/index.html",
            "blogs/05-data-ai/index.html",
            "blogs/en/05-data-ai/index.html",
            "blogs/tags/ai/index.html",
            "blogs/en/tags/ai/index.html",
            "ebooks/index.html",
            "ebooks/en/index.html",
            "ebooks/it-history/index.html",
            "ebooks/en/it-history/index.html",
            "ebooks/reader/index.html",
            "ebooks/en/reader/index.html",
        ):
            _write(root / rel, clean_html)

        # Allowed detail / chapter pages (with ad slot + sidebar-ads script)
        _write(root / "blogs/05-data-ai/sample-post/index.html", ad_html)
        _write(root / "ebooks/it-history/chapter-01/index.html", ad_html)

    def test_clean_bundle_passes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self._seed_clean_bundle(root)
            verify.verify_no_ad_leakage(root, {"books": {"it-history": 1}})

    def test_rejects_leak_in_docs_and_index_and_shelf_pages(self) -> None:
        forbidden_targets = [
            "docs/guide/getting-started/index.html",
            "blogs/index.html",
            "blogs/en/index.html",
            "blogs/05-data-ai/index.html",
            "blogs/en/05-data-ai/index.html",
            "blogs/tags/ai/index.html",
            "ebooks/index.html",
            "ebooks/en/index.html",
            "ebooks/it-history/index.html",
            "ebooks/reader/index.html",
        ]
        for marker in ("data-xw-ad-slot", "sidebar-ads"):
            for target in forbidden_targets:
                with self.subTest(target=target, marker=marker):
                    with tempfile.TemporaryDirectory() as tmp:
                        root = Path(tmp)
                        self._seed_clean_bundle(root)
                        _write(root / target, f"<html><body><!-- {marker} --></body></html>")
                        with self.assertRaises(SystemExit):
                            verify.verify_no_ad_leakage(root, {"books": {"it-history": 1}})


if __name__ == "__main__":
    unittest.main()
