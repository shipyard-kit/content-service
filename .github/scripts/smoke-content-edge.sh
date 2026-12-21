#!/usr/bin/env bash
set -euo pipefail

worker=https://content-service-edge.manbuzhe2008.workers.dev
history=/blogs/00-global/essays/2025-Living-With-AI-Daily/
bilingual=/blogs/00-global/essays/2026-07-30-Why-I-Keep-Building-Xworkmate.zh/
edge_headers() {
  local headers
  headers="$(curl --fail --silent --show-error --head --retry 5 --retry-delay 2 --max-time 15 "$1")"
  grep -iq '^X-Content-Edge: cf-worker-pages' <<<"$headers" || { echo "Missing content edge header: $1" >&2; return 1; }
  if [[ "$1" != "$worker/"* ]]; then
    grep -iq '^X-Fluxgate-Upstream: cf_content_edge' <<<"$headers" || { echo "Missing Fluxgate upstream header: $1" >&2; return 1; }
  fi
}
portal_docs_root() {
  local headers
  headers="$(curl --fail --silent --show-error --head --retry 5 --retry-delay 2 --max-time 15 https://xworktech.com/docs)"
  grep -q '^HTTP/[^ ]* 200' <<<"$headers" || { echo 'Portal docs root did not return 200' >&2; return 1; }
  grep -iq '^content-type: text/html' <<<"$headers" || { echo 'Portal docs root is not HTML' >&2; return 1; }
  headers="$(curl --fail --silent --show-error --head --retry 5 --retry-delay 2 --max-time 15 https://xworktech.com/docs/)"
  grep -q '^HTTP/[^ ]* 308' <<<"$headers" || { echo 'Portal docs slash did not return 308' >&2; return 1; }
  tr -d '\r' <<<"$headers" | grep -ixq 'location: /docs' || { echo 'Portal docs slash has unexpected location' >&2; return 1; }
}
health="$(curl -fsS --retry 8 --retry-delay 3 --retry-all-errors --max-time 15 "$worker/healthz")"
grep -q '"runtime":"cloudflare-worker"' <<<"$health"
for origin in "$worker" https://console.svc.plus https://xworktech.com; do
  if [[ "$origin" == https://xworktech.com ]]; then
    portal_docs_root
    edge_headers "$origin/docs/02-accounts/Runbook"
  else
    edge_headers "$origin/docs/"
  fi
  for route in /docs/index.md /docs/llms.txt /docs/sitemap.xml /blogs/ /blogs/sitemap.xml /blogs/en/ /blogs/llms.txt "$history" "$bilingual" "${bilingual}index.md"; do
    edge_headers "$origin$route"
  done
  headers="$(curl -fsSI --max-time 15 "$origin/blog")"
  grep -q '^HTTP/[^ ]* 301' <<<"$headers"
  tr -d '\r' <<<"$headers" | grep -ixq 'location: /blogs/'
  # The filenames come from the validated production bundle, including the hashes.
  for pattern in 'css/*.css' 'js/*.js' 'offline-search-index.*.json'; do
    while IFS= read -r file; do
      edge_headers "$origin/${file#dist-pages/}"
    done < <(compgen -G "dist-pages/blogs/$pattern")
  done
  printf '%s passed content edge checks\n' "$origin"
done
