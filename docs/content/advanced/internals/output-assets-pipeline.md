+++
title = "Output, Assets, And Pipeline"
description = "How rendered pages, generated files, static assets, and processed assets reach public output."
weight = 60
template = "page"
+++

Nida separates rendered pages, generated artifacts, static asset copying, page-bundle resources, and optional asset processing. That separation keeps output writes easier to reason about.

## Output Paths

`internal/output` maps routes to files:

- `/` becomes `index.html`
- `/posts/hello/` becomes `posts/hello/index.html`
- `/404.html` becomes `404.html`

Routes must start with `/`. Cleaned output paths cannot escape the output directory.

## Planning and publishing

Builds and preview rebuilds stage their output. The write plan records the producer of each path and rejects duplicate destinations and file-versus-directory conflicts. Once staging completes, Nida replaces the output tree. Publication locks serialize writers and are removed while still held. A process that opened an old lock file must verify that the file still matches the path before using it. The previous tree is available for recovery if promotion is interrupted. After a successful publication, the output marker identifies the published directory and the journal can be removed.

`nida check` and migration validation run the same producers with a plan that records paths in memory. Preview rebuilds publish a fresh tree, so stale routes, fingerprints, and bundle resources disappear.

## Static Assets

`pipeline.EmitStatic` reads static files from layered static roots:

1. site static files
2. selected theme static files
3. parent theme static files, nearest first

The first static root that contains a path supplies that asset. The site overrides its theme, and a theme overrides its parent. The output plan rejects collisions between static assets and other producers, such as a rendered page at the same path.

Static symlinks are rejected. Missing static directories are allowed.

## Page Bundles

A page bundle is a directory with `index.md`. Non-Markdown files beside that index are copied next to the rendered page.

For example:

```text
content/posts/launching-nida/
├── index.md
└── screenshot.png
```

If the page route is `/posts/launching-nida/`, `screenshot.png` is copied into `public/posts/launching-nida/screenshot.png`.

With `pipeline.images.enabled`, the shared image batch also writes width variants next to each copied JPEG, PNG, or GIF resource, such as `screenshot.480w.png`. Files that cannot be decoded are copied without variants.

## Asset Pipeline

Static files always pass through the output plan. Optional transformations run when their corresponding setting is enabled:

- `pipeline.fingerprint`
- `pipeline.minify_css` or `pipeline.minify_js`
- `pipeline.images.enabled`
- `pipeline.scss.enabled`

The pipeline processes the layered roots in site, theme, then parent order:

1. compiles SCSS when enabled
2. processes static files from every root, skipping relative paths an earlier root already handled
3. writes `manifest.json` when fingerprinted assets exist

## Minification

`minifyAsset` minifies `.css`, `.js`, and `.mjs` files with `github.com/tdewolff/minify/v2` when the matching option is on. Files ending in `.min.css` or `.min.js` are left alone, and a file the minifier cannot parse is copied unchanged rather than failing the build. Minification happens before fingerprinting, so the hash matches the bytes that are served.

## Fingerprinting

Fingerprinting reads a file, hashes it with SHA-256, uses the first eight hex characters, and writes a sibling path like:

```text
style.css -> style.1a2b3c4d.css
```

The manifest maps original relative paths to fingerprinted relative paths. The write plan claims rendered page paths before static processing. Once the manifest is ready, Nida rewrites matching URLs in rendered pages in memory and writes each page to staging. Static HTML already in staging uses the same rewrite.
Relative references use the document URL or the first HTML `<base href>`. A base on another origin leaves its asset references unchanged. Same-origin absolute asset URLs can be fingerprinted.

Stylesheets are fingerprinted last. Static `.css` files and compiled SCSS are held back until every other asset has its hashed name. Their `url()` and `@import` references are then rewritten, whether they are relative to the stylesheet or site-relative under the `base_url` path, keeping any `?query` or `#fragment`. Only after that is each stylesheet hashed, so a font or image referenced from CSS is served under its fingerprinted name and the stylesheet's hash covers the bytes that are served. A stylesheet that imports another waits for it; an import cycle is written with the references that are already known. `data:` URIs and absolute URLs are left alone.

For example:

```json
{
  "style.css": "style.1a2b3c4d.css",
  "images/hero.768w.jpg": "images/hero.9f8e7d6c.jpg"
}
```

Manifest keys and values are relative to the output root and do not include `base_url` path prefixes. Template helpers such as `asset` emit base-path-aware URLs before rewriting; the HTML rewrite preserves that prefix when it swaps in fingerprinted filenames.

The HTML rewrite handles common `href`, `src`, and `srcset` attributes for CSS, JS, images, and SVG links. `srcset` candidates are rewritten one URL at a time. It tokenizes HTML so text examples are left intact.

## SCSS

SCSS compilation requires the external `sass` CLI.

With SCSS enabled and `--compile-sass` set, Nida compiles top-level entry points with `.scss` and `.sass` extensions. Filenames starting with `_` are partials. Nida looks for entry points in these directories.

- theme `scss/`
- site static SCSS entry directory, usually `static/css`

Compiled files go under the configured SCSS entry directory in staging. Sass uses compressed output and skips source maps. Validation reserves known stylesheet paths when Sass is deferred.

## Image Processing

Image processing supports PNG, JPEG, GIF, and WebP detection, with resized output currently encoded for JPEG, PNG, and GIF. Static images and bundle resources share a scaler and encoder.

The pipeline generates the union of `pipeline.images.widths` and all `pipeline.images.presets.<name>.widths`. Target widths greater than or equal to the original width are skipped. By default the CLI filters this width set against rendered image references before processing assets and rewriting fingerprints. Set `referenced_only = false` to generate the full width set.

For cold image work, Nida can process independent sources together in a batch sized according to estimated image memory. The default approximate filter allows whole sources to be processed in parallel. With the kernel filters, multiple widths from a single source can be processed in parallel. During `nida check`, decodes can run in parallel when the output filenames only depend on widths. Assets enter the output plan in a deterministic order. Image derivative cache keys include the resize filter and PNG compression settings so a settings change regenerates affected variants.

Templates can use the same presets:

```html
<img
  src="{{ asset "images/hero.jpg" }}"
  srcset="{{ imagePresetSrcset "hero" "images/hero.jpg" }}"
  sizes="{{ imagePresetSizes "hero" }}"
  alt="">
```

The pipeline guards image processing with maximum file size, maximum dimensions, and maximum pixel count.

Responsive variants are resized and encoded in parallel within a per-image memory budget. A per-output cache in the operating system's per-user cache directory stores up to 64 MiB of variants. It keys entries by the source bytes and image settings, discards corrupt or incompatible caches, and drops entries no longer used by a completed build.

When fingerprinting is enabled, both original and resized static image paths can be fingerprinted and added to the manifest. Bundle images are not fingerprinted. During `nida check`, variants with names independent of their bytes are validated and reserved without resizing or encoding.

Markdown images get `width`, `height`, and a matching `srcset` from the site image resolver; see [Site Index And Routing](@/advanced/internals/site-index-routing.md#images).

## Adding Pipeline Behavior

Add tests for:

- missing static directories
- symlink rejection
- output paths staying inside the output root
- manifest contents
- HTML rewrite behavior
- stale output cleanup during preview rebuilds

Pipeline behavior often touches filesystem and rendered HTML assumptions, so test package behavior directly before relying on CLI coverage.
