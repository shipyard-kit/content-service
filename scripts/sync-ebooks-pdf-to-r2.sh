#!/usr/bin/env bash
# Upload every e-book PDF (including the 94.9 MB it-history) to a Cloudflare R2 bucket so the
# content-edge Worker can serve /ebooks/pdf/<slug>.pdf from R2 with byte-range (206) support.
#
# Usage:
#   scripts/sync-ebooks-pdf-to-r2.sh <bucket> [pdf-dir]
#
#   <bucket>   R2 bucket name, e.g. xworktech-ebooks-pdf
#   [pdf-dir]  Optional directory that already contains <slug>.pdf files (for example a Pages
#              bundle's ebooks/pdf directory plus it-history.pdf). When omitted, the script
#              downloads the Release ZIPs listed in the knowledge ebooks/catalog.json and
#              extracts each PDF.
#
# Environment:
#   EBOOKS_CATALOG        catalog.json path (default: ../knowledge/ebooks/catalog.json)
#   EBOOKS_RELEASE_DIR    local directory with cached Release ZIPs (optional)
#   R2_PREFIX             key prefix (default: ebooks/pdf)
#   WRANGLER              wrangler command (default: npx --prefix workers/content-edge wrangler)
#   DRY_RUN=1             print the upload commands without running them
#
# After uploading, bind the bucket to the Worker (workers/content-edge/wrangler.toml):
#   [[r2_buckets]]
#   binding = "EBOOKS_PDF_BUCKET"
#   bucket_name = "<bucket>"
# or set EBOOKS_PDF_R2_BASE_URL to a public bucket URL. Without either, the Worker keeps serving
# the 13 static PDFs from Pages and streams it-history from its Release ZIP.
set -euo pipefail

bucket="${1:?usage: sync-ebooks-pdf-to-r2.sh <bucket> [pdf-dir]}"
pdf_dir="${2:-}"
repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
catalog="${EBOOKS_CATALOG:-$repo/../knowledge/ebooks/catalog.json}"
prefix="${R2_PREFIX:-ebooks/pdf}"
wrangler="${WRANGLER:-npx --prefix $repo/workers/content-edge wrangler}"

work=""
cleanup() { [[ -n "$work" ]] && rm -rf "$work"; }
trap cleanup EXIT

if [[ -z "$pdf_dir" ]]; then
  work="$(mktemp -d)"
  pdf_dir="$work/pdf"
  mkdir -p "$pdf_dir"
  python3 - "$catalog" "$pdf_dir" <<'PY'
import json, os, sys, urllib.request, zipfile
from pathlib import Path
catalog = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
out = Path(sys.argv[2])
cache = os.environ.get("EBOOKS_RELEASE_DIR", "")
for book in catalog["books"]:
    slug, url = book["slug"], book["download"]
    asset = url.rsplit("/", 1)[1]
    local = Path(cache) / asset if cache else None
    if local and local.is_file():
        zpath = local
    else:
        zpath = out.parent / asset
        print(f"downloading {url}", file=sys.stderr)
        req = urllib.request.Request(url, headers={"User-Agent": "content-service-ebooks-r2-sync"})
        with urllib.request.urlopen(req, timeout=600) as resp:
            zpath.write_bytes(resp.read())
    with zipfile.ZipFile(zpath) as zf:
        pdfs = [i for i in zf.infolist() if i.filename.lower().endswith(".pdf")]
        if not pdfs:
            raise SystemExit(f"no PDF in {asset}")
        info = max(pdfs, key=lambda i: i.file_size) if len(pdfs) > 1 else pdfs[0]
        with zf.open(info) as src, (out / f"{slug}.pdf").open("wb") as dst:
            while chunk := src.read(1 << 20):
                dst.write(chunk)
    print(f"extracted {slug}.pdf <- {info.filename}", file=sys.stderr)
PY
fi

shopt -s nullglob
files=("$pdf_dir"/*.pdf)
if [[ ${#files[@]} -eq 0 ]]; then
  echo "No PDF files found in $pdf_dir" >&2
  exit 1
fi

for file in "${files[@]}"; do
  key="$prefix/$(basename "$file")"
  echo "-> r2://$bucket/$key ($(du -h "$file" | cut -f1))"
  if [[ "${DRY_RUN:-}" == "1" ]]; then
    continue
  fi
  # wrangler r2 object put uses multipart upload automatically for large objects.
  $wrangler r2 object put "$bucket/$key" \
    --file "$file" \
    --content-type application/pdf \
    --cache-control "public, max-age=86400" \
    --content-disposition "inline; filename=$(basename "$file")" \
    --remote
done

echo "Uploaded ${#files[@]} PDF(s) to R2 bucket $bucket under $prefix/."
