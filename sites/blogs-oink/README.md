# XWorkTech engineering blog

The site builds OINK v1.8.0 into `/blogs/` for `console.svc.plus` and `xworktech.com`.
The canonical URLs use `console.svc.plus`. Both hosts serve the same relative
asset and navigation URLs.

## Build and preview

Use Hugo Extended 0.170.0, Python 3, and Go with toolchain auto-selection. The
content-service CI starts with Go 1.25. The pinned OINK module declares Go
1.27.4, which Go selects for the Hugo module separately.

```sh
git clone --no-tags https://github.com/shipyard-kit/knowledge.git /tmp/knowledge
sites/blogs-oink/build-pages.sh /tmp/knowledge /tmp/content-pages topics
python3 -m http.server 8765 --bind 127.0.0.1 --directory /tmp/content-pages
```

Open `http://127.0.0.1:8765/blogs/`. A full knowledge checkout supplies the
recorded commit dates for older articles. The build requires a new output
directory. It generates the content and assets in a temporary directory, checks
the HTML and mounted URLs, and promotes the output after validation.

## Homepage templates

| Design | Key | Layout |
| --- | --- | --- |
| 1 | `journal` | Topic sidebar and a single chronological article list |
| 2 | `topics` | Topic grid and a two-column article index |
| 3 | `reading` | Featured article, wrapping topic navigation and single-column archive |

The build command accepts any key as its third argument. GitHub Actions passes
`all` to validate all three templates against the same knowledge commit and
publishes the default `topics` bundle. On the homepage, the layout menu selects
one of the three templates and remembers the choice in the current browser. In a Hugo build with generated content,
set `HUGO_PARAMS_BLOGINDEXTEMPLATE` to select a template. The registry lives at
`data/blog_index/templates.yaml`. A template partial receives the homepage and
the shared paginator. Theme colors and the template styles live in
`assets/css/project.css`. The brand mark comes from the Portal's official XWork
mark.

## Edge behavior

Traefik routes `/blogs`, `/blog` and their descendants to Fluxgate. Fluxgate
uses the Worker first. The Worker serves the validated Pages bundle and
signals the Go fallback for HTML misses and upstream failures. Fluxgate also
uses its configured status and quota rules. OINK-specific assets depend on
Pages, while Go can continue serving its existing blog and docs routes.

The bundle keeps the Go docs export. All article URLs retain their
case-sensitive Go slugs, including `.zh` and `.en` where present. The English
index is at `/blogs/en/`, and paired articles link to their translations.
The suffix-free article aliases redirect to the preferred translation. Missing
source destinations are recorded during conversion. Machine-readable outputs
include RSS, Markdown, `llms.txt`, sitemaps, and the blog navigation tree.
The docs export adds Markdown for every exported document with an alternate
link in its HTML, plus `/docs/llms.txt` and `/docs/sitemap.xml`. The root
`robots.txt` and site-wide discovery remain owned by Portal.

Rollback is via the existing Pages deployment history and Worker version.
Both deployments come from content-service, and the validated build job
supplies the same Pages artifact to the release job.
