#!/usr/bin/env bash
set -euo pipefail

site="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$site/../.." && pwd)"
knowledge="$(cd "${1:?usage: build-pages.sh KNOWLEDGE OUTPUT [journal|topics|reading|all]}" && pwd)"
output="${2:?output directory is required}"
selection="${3:-topics}"
case "$selection" in journal|topics|reading|all) ;; *) echo "Unknown blog template: $selection" >&2; exit 2 ;; esac
if [[ -e "$output" || -L "$output" ]]; then
  echo "Build output must be a new directory: $output" >&2
  exit 2
fi
output="$(cd "$(dirname "$output")" && pwd)/$(basename "$output")"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT
mkdir "$staging/site" "$staging/pages"
cp -R "$site"/{hugo.yaml,go.mod,go.sum,assets,data,layouts} "$staging/site/"

cd "$repo"
export GOWORK=off HUGO_MODULE_WORKSPACE=off
unset HUGO_MODULE_REPLACEMENTS
# Preserve the Go export's docs, manifest, headers and redirects. Replace only
# its blog directory, in this temporary bundle before anything is published.
go run ./cmd/static-export -repo "$knowledge" -out "$staging/pages" -base-url https://xworktech.com
go run ./cmd/oink-sync -repo "$knowledge" -out "$staging/site/generated"
rm -r "$staging/pages/blogs"
for file in docs/index.html docs/index.md docs/llms.txt docs/sitemap.xml ebooks/index.html ebooks/index.md ebooks/llms.txt _redirects _headers manifest.json; do
  test -s "$staging/pages/$file"
done

cd "$staging/site"
graph="$(hugo mod graph)"
if [[ "$graph" != *'github.com/pgsty/oink@v1.8.0'* ]]; then
  echo "Unexpected Hugo module graph: $graph" >&2
  exit 1
fi

analytics_disabled="$(printf '%s' "${ANALYTICS_DISABLED:-false}" | tr '[:upper:]' '[:lower:]')"
if [[ "$analytics_disabled" != "1" && "$analytics_disabled" != "true" && "$analytics_disabled" != "yes" && "$analytics_disabled" != "on" ]]; then
  [[ -n "${ANALYTICS_BRAND_GOOGLE_ID:-}" ]] && export HUGO_PARAMS_ANALYTICS_GA4_ID="${ANALYTICS_BRAND_GOOGLE_ID}"
  [[ -n "${ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG:-}" ]] && export HUGO_PARAMS_ANALYTICS_CF_SITE_TAG="${ANALYTICS_BRAND_CLOUDFLARE_SITE_TAG}"
fi

build() {
  local template="$1" destination="$2"
  HUGO_PARAMS_BLOGINDEXTEMPLATE="$template" hugo \
    --cleanDestinationDir --gc --minify --environment production --printPathWarnings --panicOnWarning \
    --destination "$destination/blogs"
  python3 "$site/verify.py" "$destination" "$staging/site/generated/report.json" "$template" "${@:3}"
}

if [[ "$selection" == all ]]; then
  build journal "$staging/journal"
  build reading "$staging/reading"
  selection=topics
fi
build "$selection" "$staging/pages" --write-redirects
mv "$staging/pages" "$output"
