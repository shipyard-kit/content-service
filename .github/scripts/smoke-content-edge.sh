#!/usr/bin/env bash
set -euo pipefail

worker=https://content-service-edge.manbuzhe2008.workers.dev
history=/blogs/00-global/essays/2025-Living-With-AI-Daily/
bilingual=/blogs/00-global/essays/2026-07-30-Why-I-Keep-Building-Xworkmate.zh/
edge_headers() {
  local headers
  headers="$(curl --fail --silent --show-error --head --retry 8 --retry-delay 3 --retry-all-errors --max-time 15 "$1")"
  grep -iq '^X-Content-Edge: cf-worker-pages' <<<"$headers" || { echo "Missing content edge header: $1" >&2; return 1; }
  if [[ "$1" != "$worker/"* ]]; then
    grep -iq '^X-Fluxgate-Upstream: cf_content_edge' <<<"$headers" || { echo "Missing Fluxgate upstream header: $1" >&2; return 1; }
  fi
}
check_redirect() {
  local url="$1" expected_location="$2" headers
  headers="$(curl -fsSI --retry 8 --retry-delay 3 --retry-all-errors --max-time 15 "$url")"
  grep -qE '^HTTP/[^ ]* (301|308)' <<<"$headers" || { echo "Expected 301/308 for $url" >&2; return 1; }
  tr -d '\r' <<<"$headers" | grep -ixq "location: ${expected_location}" || { echo "Unexpected location for $url (expected ${expected_location})" >&2; return 1; }
}
check_not_found() {
  local url="$1" code
  code="$(curl -sS -o /dev/null -w '%{http_code}' --retry 5 --retry-delay 2 --max-time 15 "$url")"
  [[ "$code" == "404" ]] || { echo "Expected 404 for removed route $url, got HTTP $code" >&2; return 1; }
}
assert_negotiated_headers() {
  local url="$1" accept_header="$2" expected_mime="$3" headers
  headers="$(curl --fail --silent --show-error -D - -o /dev/null --retry 8 --retry-delay 3 --retry-all-errors --max-time 15 -H "Accept: ${accept_header}" "$url" | tr -d '\r')"
  grep -iq '^X-Content-Edge: cf-worker-pages' <<<"$headers" || { echo "Missing content edge header (${accept_header}): $url" >&2; return 1; }
  if [[ "$url" != "$worker/"* ]]; then
    grep -iq '^X-Fluxgate-Upstream: cf_content_edge' <<<"$headers" || { echo "Missing Fluxgate upstream header (${accept_header}): $url" >&2; return 1; }
  fi
  grep -iqE "^content-type:[[:space:]]*${expected_mime}(;|[[:space:]]|$)" <<<"$headers" || {
    echo "Unexpected Content-Type for $url with Accept: ${accept_header} (expected ${expected_mime})" >&2
    return 1
  }
  grep -iqE '^vary:([^,]*,)*[[:space:]]*accept([[:space:]]*,|$)' <<<"$headers" || {
    echo "Missing Vary: Accept for $url with Accept: ${accept_header}" >&2
    return 1
  }
  grep -iq '^link:.*rel="api-catalog"' <<<"$headers" || {
    echo "Missing RFC 8288 Link header for $url with Accept: ${accept_header}" >&2
    return 1
  }
  grep -iq '^content-signal:.*search=yes.*ai-train=no.*ai-input=yes' <<<"$headers" || {
    echo "Missing Content-Signal header for $url with Accept: ${accept_header}" >&2
    return 1
  }
  if [[ "$expected_mime" == "text/markdown" ]]; then
    grep -iqE '^x-markdown-tokens:[[:space:]]*[1-9][0-9]*$' <<<"$headers" || {
      echo "Missing positive x-markdown-tokens header for $url with Accept: ${accept_header}" >&2
      return 1
    }
  elif grep -iq '^x-markdown-tokens:' <<<"$headers"; then
    echo "Unexpected x-markdown-tokens header on HTML response for $url" >&2
    return 1
  fi
}
check_markdown_negotiation() {
  local url="$1"
  # Alternate MD -> HTML -> MD via GET to exercise Worker Cache API and prove zero cache pollution.
  assert_negotiated_headers "$url" "text/markdown" "text/markdown"
  assert_negotiated_headers "$url" "text/html" "text/html"
  assert_negotiated_headers "$url" "text/markdown" "text/markdown"
}

health="$(curl -fsS --retry 8 --retry-delay 3 --retry-all-errors --max-time 15 "$worker/healthz")"
grep -q '"runtime":"cloudflare-worker"' <<<"$health"
for origin in "$worker" https://xworktech.com; do
  for route in /docs/ /docs/index.md /docs/llms.txt /docs/sitemap.xml /docs/navigation.json /docs/en/ /docs/en/index.md /docs/en/llms.txt /docs/en/navigation.json /blogs/ /blogs/sitemap.xml /blogs/en/ /blogs/llms.txt /ebooks/ /ebooks/index.md /ebooks/llms.txt /ebooks/sitemap.xml /ebooks/en/ /ebooks/en/index.md /ebooks/en/llms.txt /ebooks/en/navigation.json /ebooks/it-history/ /ebooks/it-history/index.md "$history" "$bilingual" "${bilingual}index.md"; do
    edge_headers "$origin$route"
  done
  for route in /docs/ /blogs/ /ebooks/ "$bilingual"; do
    check_markdown_negotiation "$origin$route"
  done
  check_redirect "$origin/blog" "/blogs/"
  check_not_found "$origin/docs/ebooks"
  # The filenames come from the validated production bundle, including the hashes.
  for section in docs blogs ebooks; do
    for pattern in 'css/*.css' 'js/*.js' 'offline-search-index.*.json'; do
      while IFS= read -r file; do
        edge_headers "$origin/${file#dist-pages/}"
      done < <(compgen -G "dist-pages/$section/$pattern")
    done
  done
  printf '%s passed content edge checks\n' "$origin"
done

# console.svc.plus permanently redirects public content paths to primary host xworktech.com (gitops#1265).
for route in /docs/ /blogs/ /ebooks/; do
  check_redirect "https://console.svc.plus${route}" "https://xworktech.com${route}"
done
printf 'https://console.svc.plus passed canonical redirect checks\n'
