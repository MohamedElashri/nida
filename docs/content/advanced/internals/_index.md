+++
title = "Internals"
description = "How Nida is put together, for developers changing the codebase."
sort_by = "weight"
weight = 10
+++

Nida is built as a small set of packages around a predictable site-generation pipeline. These pages document the boundaries, data flow, and invariants a contributor needs before changing behavior.

Use this section as a map when you are debugging a build, adding a feature, or reviewing a change that crosses packages.

## System Shape

The CLI is intentionally thin. `internal/cli` parses command flags and orchestrates work; the rest of the behavior lives in packages that can be tested directly.

The full build flow is:

1. load and validate config, collecting warnings
2. discover content, then render Markdown with shortcodes, images, and translations
3. build routes, sections, taxonomies, and site index data
4. load templates and data files, then render HTML pages
5. validate and write output files
6. process assets: SCSS, minification, images, fingerprinting
7. write generated artifacts
8. copy static files and page bundle resources

Markdown rendering, page rendering, and page writes run in parallel.

Serve mode uses the same build and publish pipeline each time the site tree changes. It keeps a bounded cache of page Markdown results within the preview session. Nida rechecks image information on a cache hit and clears the cache when content routes, translations, or Markdown settings change. Pages with shortcode syntax render on every build so their templates can read current inputs and emit assets.

## Working Rules

When changing internals, keep these rules in mind:

- prefer package-level tests over only CLI tests
- keep filesystem access behind path validation
- reject symlink surprises before reading or writing
- validate routes and output conflicts before writes
- keep public config and front matter changes documented
- preserve deterministic ordering for pages, sections, taxonomies, and generated files, even when work runs in parallel
- resolve theme files through `internal/themes` so inheritance applies everywhere

The pages below describe where those rules are enforced.
