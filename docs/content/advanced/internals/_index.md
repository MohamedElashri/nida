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

A full build follows these steps.

1. Load and validate config, collecting warnings.
2. Discover published content and render Markdown with shortcodes, images, and translations.
3. Build routes, sections, taxonomies, and the site index.
4. Load templates and data files, then render HTML pages.
5. Claim page destinations in the output plan. Process static assets and use the manifest to rewrite matching HTML references.
6. Stage pages, static assets, generated artifacts, and bundle resources through the same plan. Image derivatives requested by templates and shortcodes also claim their destinations in this plan.
7. Replace the published output after the build succeeds.

Content discovery reuses an open directory for neighboring source files. Markdown rendering, page rendering, and page writes run in parallel. The write plan creates each staging directory once before writing the pages it contains.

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
