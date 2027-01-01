#!/usr/bin/env bash
set -euo pipefail

sites_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$sites_dir/.." && pwd)"
knowledge="$(cd "${1:?usage: build-pages.sh KNOWLEDGE OUTPUT [journal|topics|reading|all] [EBOOKS_REPO]}" && pwd)"
output="${2:?output directory is required}"
selection="${3:-topics}"
ebooks_repo="${4:-}"
if [[ -n "$ebooks_repo" ]]; then
  ebooks_repo="$(cd "$ebooks_repo" && pwd)"
fi

case "$selection" in
  journal|topics|reading|all) ;;
  *) echo "Unknown blog template: $selection" >&2; exit 2 ;;
esac
if [[ -e "$output" || -L "$output" ]]; then
  echo "Build output must be a new directory: $output" >&2
  exit 2
fi
output="$(cd "$(dirname "$output")" && pwd)/$(basename "$output")"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

mkdir -p "$staging/generated" "$staging/pages" "$staging/site-docs" "$staging/site-blogs" "$staging/site-ebooks"

# Stage shared OINK v1.9.1 theme assets, partials, and footers into all 3 sub-sites.
stage_shared() {
  local target="$1"
  cp -R "$sites_dir/oink-shared"/{assets,data,layouts} "$target/"
  cp "$sites_dir/oink-shared/go.mod" "$target/go.mod"
  if [[ -f "$sites_dir/oink-shared/go.sum" ]]; then
    cp "$sites_dir/oink-shared/go.sum" "$target/go.sum"
  fi
  # i18n overrides (e.g. tags title) are not inside assets/data/layouts.
  if [[ -d "$sites_dir/oink-shared/i18n" ]]; then
    mkdir -p "$target/i18n"
    cp -R "$sites_dir/oink-shared/i18n/." "$target/i18n/"
  fi
}

stage_shared "$staging/site-docs"
cp "$sites_dir/docs-oink/hugo.yaml" "$staging/site-docs/hugo.yaml"

stage_shared "$staging/site-blogs"
cp -R "$sites_dir/blogs-oink"/{hugo.yaml,assets,data,layouts} "$staging/site-blogs/"
# Ensure unified v1.9.1 shared hooks/nav/css/page-stats win over legacy blogs copies.
mkdir -p "$staging/site-blogs/assets/js" "$staging/site-blogs/layouts/_partials/hooks" "$staging/site-blogs/layouts/_partials/shell"
cp "$sites_dir/oink-shared/assets/css/project.css" "$staging/site-blogs/assets/css/project.css"
cp "$sites_dir/oink-shared/assets/js/page-stats.js" "$staging/site-blogs/assets/js/page-stats.js"
cp "$sites_dir/oink-shared/assets/js/account-tier-nav.js" "$staging/site-blogs/assets/js/account-tier-nav.js"
cp "$sites_dir/oink-shared/assets/js/sidebar-ads.js" "$staging/site-blogs/assets/js/sidebar-ads.js"
cp "$sites_dir/oink-shared/layouts/_partials/page-end.html" "$staging/site-blogs/layouts/_partials/page-end.html"
cp "$sites_dir/oink-shared/layouts/_partials/page-stats.html" "$staging/site-blogs/layouts/_partials/page-stats.html"
cp "$sites_dir/oink-shared/layouts/_partials/shell/popular-posts.html" "$staging/site-blogs/layouts/_partials/shell/popular-posts.html"
cp "$sites_dir/oink-shared/layouts/_partials/shell/toc-aside.html" "$staging/site-blogs/layouts/_partials/shell/toc-aside.html"
cp "$sites_dir/oink-shared/layouts/_partials/hooks/head-end.html" "$staging/site-blogs/layouts/_partials/hooks/head-end.html"
cp "$sites_dir/oink-shared/layouts/_partials/hooks/body-end.html" "$staging/site-blogs/layouts/_partials/hooks/body-end.html"
cp "$sites_dir/oink-shared/layouts/_partials/navbar-entry-link.html" "$staging/site-blogs/layouts/_partials/navbar-entry-link.html"
cp -R "$sites_dir/oink-shared/data/footer" "$staging/site-blogs/data/"
if [[ -d "$sites_dir/blogs-oink/i18n" ]]; then
  mkdir -p "$staging/site-blogs/i18n"
  cp -R "$sites_dir/blogs-oink/i18n/." "$staging/site-blogs/i18n/"
fi

stage_shared "$staging/site-ebooks"
cp "$sites_dir/ebooks-oink/hugo.yaml" "$staging/site-ebooks/hugo.yaml"
cp -R "$sites_dir/ebooks-oink/layouts"/* "$staging/site-ebooks/layouts/"

cd "$repo"
export GOWORK=off HUGO_MODULE_WORKSPACE=off
unset HUGO_MODULE_REPLACEMENTS

# Pass analytics config from GitOps (empty when ANALYTICS_DISABLED=true or unset).
analytics_disabled="$(printf '%s' "${ANALYTICS_DISABLED:-false}" | tr '[:upper:]' '[:lower:]')"
if [[ "$analytics_disabled" != "1" && "$analytics_disabled" != "true" && "$analytics_disabled" != "yes" && "$analytics_disabled" != "on" ]]; then
  if [[ -n "${ANALYTICS_BRAND_GOOGLE_ID:-}" ]]; then
    export HUGO_PARAMS_ANALYTICSGA4ID="${ANALYTICS_BRAND_GOOGLE_ID}"
  fi
  if [[ -n "${ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG:-}" ]]; then
    export HUGO_PARAMS_ANALYTICSCFSITETAG="${ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG}"
  fi
fi

sync_args=(-mode all -repo "$knowledge" -out "$staging/generated" -base-url https://xworktech.com)
if [[ -n "$ebooks_repo" ]]; then
  sync_args+=(-ebooks-repo "$ebooks_repo")
fi
go run ./cmd/content-sync "${sync_args[@]}"

for pair in "docs:$staging/site-docs" "blogs:$staging/site-blogs" "ebooks:$staging/site-ebooks"; do
  name="${pair%%:*}"
  sdir="${pair#*:}"
  mkdir -p "$sdir/generated"
  if [[ -d "$staging/generated/$name/content" ]]; then
    cp -R "$staging/generated/$name/content" "$sdir/generated/content"
  fi
  if [[ -d "$staging/generated/$name/static" ]]; then
    cp -R "$staging/generated/$name/static" "$sdir/generated/static"
  fi
  if [[ -d "$staging/generated/$name/data" ]]; then
    mkdir -p "$sdir/data"
    cp -R "$staging/generated/$name/data"/* "$sdir/data/"
  fi
done

ensure_oink_version() {
  local sdir="$1"
  local graph
  graph="$(cd "$sdir" && hugo mod get github.com/pgsty/oink@v1.9.1 >/dev/null && hugo mod graph)"
  if [[ "$graph" != *'github.com/pgsty/oink@v1.9.1'* ]]; then
    echo "Unexpected Hugo module graph in $sdir: $graph" >&2
    exit 1
  fi
}

ensure_oink_version "$staging/site-docs"
ensure_oink_version "$staging/site-blogs"
ensure_oink_version "$staging/site-ebooks"

build_hugo() {
  local sdir="$1" destination="$2" extra_env="${3:-}" strict="${4:-strict}"
  local warn_flags=(--printPathWarnings)
  if [[ "$strict" == "strict" ]]; then
    warn_flags+=(--panicOnWarning)
  fi
  (
    cd "$sdir"
    if [[ -n "$extra_env" ]]; then
      env $extra_env hugo --cleanDestinationDir --gc --minify --environment production "${warn_flags[@]}" --destination "$destination"
    else
      hugo --cleanDestinationDir --gc --minify --environment production "${warn_flags[@]}" --destination "$destination"
    fi
  )
}

# Build /docs/ and /ebooks/ (historical markdown may contain harmless unresolved repo notes)
build_hugo "$staging/site-docs" "$staging/pages/docs" "" "warn"
build_hugo "$staging/site-ebooks" "$staging/pages/ebooks" "" "warn"

# Build /blogs/ (validating all 3 homepage templates when selection=all)
if [[ "$selection" == all ]]; then
  build_hugo "$staging/site-blogs" "$staging/journal/blogs" "HUGO_PARAMS_BLOGINDEXTEMPLATE=journal"
  build_hugo "$staging/site-blogs" "$staging/reading/blogs" "HUGO_PARAMS_BLOGINDEXTEMPLATE=reading"
  selection=topics
fi
build_hugo "$staging/site-blogs" "$staging/pages/blogs" "HUGO_PARAMS_BLOGINDEXTEMPLATE=$selection"

# Publish e-book PDFs (/ebooks/pdf/<slug>.pdf + manifest.json), the immersive PDF reader
# (/ebooks/reader/, /ebooks/en/reader/) and vendored pdf.js (/ebooks/assets/pdfjs/).
python3 "$sites_dir/ebooks_pdf.py" "$knowledge" "$staging/pages"

# Generate root CF Pages _headers, _redirects, redirects.nginx.conf, and manifest.json
python3 "$sites_dir/verify.py" "$staging/pages" "$staging/generated/report.json" "$selection" --write-meta

mv "$staging/pages" "$output"
