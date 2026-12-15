+++
title = "Site Index And Routing"
description = "How pages, sections, routes, taxonomies, and navigation data are assembled."
weight = 40
template = "page"
+++

`internal/site` builds the canonical in-memory model used by rendering, feeds, sitemap generation, search, and serve-mode diffs.

## State

`site.State` contains:

- `Pages`: sorted rendered content pages
- `Sections`: rendered content sections
- `Index`: lookup and navigation data

`site.LoadForBuild` discovers content, renders Markdown, and builds the site index. `site.Load` is its wrapper for callers without a preview Markdown cache or image emitter.

## SiteIndex

`SiteIndex` stores:

- ordered sections
- section lookup by section path
- root section pointer
- all routable pages
- taxonomy collections
- taxonomy map
- route registry

The route registry is used to detect duplicate page routes. It maps generated route to source relative path.

## Page Sorting, Drafts, And Future Pages

Pages are sorted by date descending and then slug. Draft pages are removed unless `cfg.Drafts` is true, and pages dated after the build time are removed unless `cfg.Future` is true.

Draft and future filtering happens before building the path lookup and rendering Markdown, so excluded pages contribute neither routes nor shortcode assets.

## Page Routes

`routePage` uses the page's explicit `path` when set. Otherwise it chooses a permalink pattern by section path.

- matching entry in `[permalinks]`
- otherwise `/{section}/{slug}/`

Supported placeholders include:

- `{section}`
- `{slug}`
- `{year}`
- `{month}`
- `{day}`
- configured taxonomy names, such as `{tags}`

After placeholder expansion, Nida validates and normalizes the route. Routes end with `/` by default. A route ending in a recognized page or feed extension, such as `.html` or `.xml`, names that file directly. Unsupported placeholders fail the build.

## Section Routes

Sections always render at `/{section}/`, and the root section at `/`. `[permalinks]` patterns apply to the pages in a section, not the section itself; `ResolveSectionURL` returns the same route the renderer writes, which `@/section/_index.md` links and `.Section.URL` both use.

## Section Tree

`BuildIndex` assigns section URLs, builds section relationships, and attaches pages to their sections. Child sections are ordered by `weight`, then title. It also computes previous and next page links within each section after section pages are ordered.

The root section has an empty section path. If it has no `_index.md` and there are pages directly in the content directory, the index adds a home section.

## Taxonomies

`internal/taxonomies` builds collections from configured `[[taxonomies]]` entries.

For each page, taxonomy values are read from `page.Extra`. Values can be a string or a list of strings. Each configured taxonomy receives a collection with terms, term URLs, canonical URLs, pagination settings, feed flag, render flag, and sorted items.

Taxonomy term slugs use `content.DeriveSlug`. Empty term slugs and distinct terms that produce the same slug fail the build.

## Index Helpers

`SiteIndex` has methods that templates call directly:

| Method | Returns |
| --- | --- |
| `GetPage(path)`, `GetSection(path)` | A page or section by content path, or nil. |
| `Ancestors(sectionPath)` | Sections from the root down to a section, for breadcrumbs. |
| `Nav(sectionPath)` | Pages and child sections interleaved by weight, recursively (`nav.go`). |
| `Neighbors(sectionPath, url)` | Previous and next entries when reading `Nav` top to bottom. |
| `Related(page, limit)` | Pages ranked by shared taxonomy terms (`related.go`). |
| `Series(page)` | The page's series, ordered by weight then date, with position, previous, and next (`series.go`). |

The first template call builds the required lookup for that build. Page paths, series, and navigation are shared across page renders. Related posts use an index from taxonomy terms to matching pages, so the helper only scores pages with a matching term. Preview rebuilds get fresh lookups from the updated site index.

Run `go test ./internal/cli -run '^$' -bench BenchmarkBuildTemplateQueries -benchmem` to benchmark these helpers through a full build.

## Images

`site.NewImages` returns the `markdown.Images` implementation (`images.go`). It finds the file behind a Markdown image (static roots in override order, or the page bundle), reads its dimensions once, and, when the image pipeline is enabled, builds a `srcset` from the variant widths that the pipeline actually writes.

## Route Conflicts

Page route conflicts fail during index building. The shared output plan catches page and artifact path conflicts during staging.

Keep both checks. Route conflicts explain source content collisions. Output conflicts catch cases where different URLs still map to the same output file.

## Adding Routing Features

When adding a route placeholder or route rule:

1. update route expansion in `internal/site`
2. normalize and validate the resulting route
3. add conflict tests
4. update permalink docs
5. check feeds, sitemap, aliases, and search output for assumptions about canonical URLs
