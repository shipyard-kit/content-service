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
  [[ -f "$sites_dir/oink-shared/go.sum" ]] && cp "$sites_dir/oink-shared/go.sum" "$target/go.sum"
}

stage_shared "$staging/site-docs"
cp "$sites_dir/docs-oink/hugo.yaml" "$staging/site-docs/hugo.yaml"

stage_shared "$staging/site-blogs"
cp -R "$sites_dir/blogs-oink"/{hugo.yaml,assets,data,layouts} "$staging/site-blogs/"
[[ -f "$sites_dir/blogs-oink/go.sum" ]] && cp "$sites_dir/blogs-oink/go.sum" "$staging/site-blogs/go.sum"
# Ensure unified v1.9.1 shared hooks/nav/css win over legacy blogs copies.
cp "$sites_dir/oink-shared/assets/css/project.css" "$staging/site-blogs/assets/css/project.css"
cp "$sites_dir/oink-shared/layouts/_partials/hooks/head-end.html" "$staging/site-blogs/layouts/_partials/hooks/head-end.html"
cp "$sites_dir/oink-shared/layouts/_partials/navbar-entry-link.html" "$staging/site-blogs/layouts/_partials/navbar-entry-link.html"
cp -R "$sites_dir/oink-shared/data/footer" "$staging/site-blogs/data/"

stage_shared "$staging/site-ebooks"
cp "$sites_dir/ebooks-oink/hugo.yaml" "$staging/site-ebooks/hugo.yaml"
cp -R "$sites_dir/ebooks-oink/layouts"/* "$staging/site-ebooks/layouts/"

cd "$repo"
export GOWORK=off HUGO_MODULE_WORKSPACE=off
unset HUGO_MODULE_REPLACEMENTS

# Pass analytics config from GitOps (empty when ANALYTICS_DISABLED=true or unset).
analytics_disabled="$(printf '%s' "${ANALYTICS_DISABLED:-false}" | tr '[:upper:]' '[:lower:]')"
if [[ "$analytics_disabled" != "1" && "$analytics_disabled" != "true" && "$analytics_disabled" != "yes" && "$analytics_disabled" != "on" ]]; then
  [[ -n "${ANALYTICS_BRAND_GOOGLE_ID:-}" ]] && export HUGO_PARAMS_ANALYTICSGA4ID="${ANALYTICS_BRAND_GOOGLE_ID}"
  [[ -n "${ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG:-}" ]] && export HUGO_PARAMS_ANALYTICSCFSITETAG="${ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG}"
fi

sync_args=(-mode all -repo "$knowledge" -out "$staging/generated" -base-url https://xworktech.com)
if [[ -n "$ebooks_repo" ]]; then
  sync_args+=(-ebooks-repo "$ebooks_repo")
fi
go run ./cmd/content-sync "${sync_args[@]}"

for pair in "docs:$staging/site-docs" "blogs:$staging/site-blogs" "ebooks:$staging/site-ebooks"; do
  name="${pair%%:*}"
  sdir="${pair#*:}"
  [[ -d "$staging/generated/$name/content" ]] && cp -R "$staging/generated/$name/content" "$sdir/generated-content"
  mkdir -p "$sdir/generated"
  [[ -d "$staging/generated/$name/content" ]] && cp -R "$staging/generated/$name/content" "$sdir/generated/content"
  [[ -d "$staging/generated/$name/static" ]] && cp -R "$staging/generated/$name/static" "$sdir/generated/static"
  if [[ -d "$staging/generated/$name/data" ]]; then
    mkdir -p "$sdir/data"
    cp -R "$staging/generated/$name/data"/* "$sdir/data/"
  fi
  rm -rf "$sdir/generated-content"
done

check_oink_version() {
  local sdir="$1"
  local graph
  graph="$(cd "$sdir" && hugo mod graph)"
  if [[ "$graph" != *'github.com/pgsty/oink@v1.9.1'* ]]; then
    echo "Unexpected Hugo module graph in $sdir: $graph" >&2
    exit 1
  fi
}

check_oink_version "$staging/site-blogs"

build_hugo() {
  local sdir="$1" destination="$2" extra_env="${3:-}"
  (
    cd "$sdir"
    if [[ -n "$extra_env" ]]; then
      env $extra_env hugo --cleanDestinationDir --gc --minify --environment production --printPathWarnings --panicOnWarning --destination "$destination"
    else
      hugo --cleanDestinationDir --gc --minify --environment production --printPathWarnings --panicOnWarning --destination "$destination"
    fi
  )
}

# Build /docs/ and /ebooks/
build_hugo "$staging/site-docs" "$staging/pages/docs"
build_hugo "$staging/site-ebooks" "$staging/pages/ebooks"

# Build /blogs/ (validating all 3 homepage templates when selection=all)
if [[ "$selection" == all ]]; then
  build_hugo "$staging/site-blogs" "$staging/journal/blogs" "HUGO_PARAMS_BLOGINDEXTEMPLATE=journal"
  build_hugo "$staging/site-blogs" "$staging/reading/blogs" "HUGO_PARAMS_BLOGINDEXTEMPLATE=reading"
  selection=topics
fi
build_hugo "$staging/site-blogs" "$staging/pages/blogs" "HUGO_PARAMS_BLOGINDEXTEMPLATE=$selection"

# Generate root CF Pages _headers, _redirects, redirects.nginx.conf, and manifest.json
python3 "$sites_dir/verify.py" "$staging/pages" "$staging/generated/report.json" "$selection" --write-meta

mv "$staging/pages" "$output"
