+++
title = "CLI Reference"
description = "Commands and flags exposed by the Nida command line."
weight = 10
template = "page"
+++

Nida intentionally keeps the command surface small.

`build`, `serve`, and `check` work on the current directory unless you name a
site. Pass the site root as an argument or with `--site`; `nida serve ./my-site`
and `nida serve --site ./my-site` are the same. Giving both is an error. Flags
can come before or after the path.

Build, serve, and check require `--compile-sass` when the site has enabled SCSS entry points. Pass it for trusted input.

## Init

```bash
nida init ./my-site
```

Creates a buildable example site in a new or empty directory. The example
includes sample posts, tags, feeds, search settings, a page bundle, and editable
templates. If no path is provided, Nida initializes the current directory.

`nida init` refuses to write into a non-empty directory.

## New

```bash
nida new posts/my-first-post.md
nida new posts/trip-report
```

Creates a content file from an archetype. A path ending in `.md` creates that file. A path without `.md` creates a page bundle, `posts/trip-report/index.md`. The path is relative to the content directory, and Nida refuses to overwrite existing files.

Nida tries `archetypes/<section>.md` for the top-level section, then `archetypes/default.md`. For each name it checks the site, the active theme, and its parents in that order. The built-in fallback produces front matter like this.

```toml
+++
title = "My First Post"
date = 2026-10-17T09:30:00Z
draft = true
+++
```

Archetypes are Go `text/template` files and receive `.Title` (from the file name), `.Date` (RFC 3339), `.Slug`, `.Section`, and `.Path`.

Flags:

- `--site`, `-s`: site root directory
- `--config`, `-c`: config file path

## Build

```bash
nida build ./my-site
nida build --site ./my-site
```

Nida stages output next to the destination and replaces it after generation succeeds. A completed publication removes its staging journal and releases and removes its lock files. If a build is interrupted, Nida can use the `.nida-build-<output-name>` journal to recover on the next build for that output. Keep site inputs, nested sites, and the selected config outside the staging and lock paths.

When upgrading, stop builds and previews on the site before switching versions. A successful build also cleans up the previous version's journal and locks for that output.

Sites with root-level source directories can build into a new or empty destination or replace output that Nida already marked as a publication.

Flags:

- `--site`, `-s`: site root directory, also accepted as the first argument
- `--config`, `-c`: config file path relative to the site root or absolute
- `--drafts`, `-d`: include draft content
- `--future`, `-f`: include pages dated in the future
- `--base-url`: override `base_url`, for example for preview deployments
- `--output`, `-o`: override `output_dir` (relative to the site root)
- `--compile-sass` runs the local Sass compiler for enabled entry points on trusted sites.
- `--sign-key FINGERPRINT` (experimental) signs the final file manifest after asset processing and HTML rewriting. Use the full primary fingerprint of a signing-capable OpenPGP key in your GnuPG keyring and an HTTPS `base_url`. A signed build reserves `trust.html`, `nida-release.json`, and `nida-release.sig`.
- `--source-revision COMMIT` (experimental) records a full lowercase Git commit ID declared by the signer. Use `--source-revision "$(git rev-parse HEAD)"` from a clean checkout. It requires `--sign-key`.

## Verify

**Experimental.** The command and release file formats may change.

```bash
gpg --import publisher.pub.asc
nida verify --key FINGERPRINT https://example.com/nida/
nida verify --key FINGERPRINT --base-url https://example.com/nida/ ./my-site/public
```

Pass the full primary fingerprint of a trusted OpenPGP key through `--key`. Nida uses `gpg` to verify the detached signature, checks the signed HTTPS base URL, then compares each listed file's digest and size. From the output directory, `gpg --verify nida-release.sig nida-release.json` can check the manifest signature directly. Use `nida verify` to check the site files and pin the publisher's fingerprint.

| Target | What Nida checks |
| --- | --- |
| Local directory | Checks all listed files and rejects extra files. Supply the expected site URL with `--base-url`. |
| HTTPS URL | The response body Nida receives for each listed file. Nida requests public URLs directly, maps `index.html` to its directory URL, and rejects redirects. |

Live verification covers the responses fetched by Nida. HTTP headers, unlisted URLs, external resources, and responses served to browsers or other clients fall outside that coverage. Browser visits use the browser's regular HTTPS checks.

Pass `--release SHA256` to require a specific release. To detect a rollback, obtain the expected current release ID independently of the deployment. Without a pinned ID, an older release can pass if it has a valid signature for the site.

The build prints the release ID. On success, `nida verify` prints the same ID alongside the site URL, file count, and any declared source revision. Verification errors exit with status 1.

Signed builds also print the URL of the signed information page. It shows the publisher's OpenPGP fingerprint and explains how to verify the site with a trusted key.

See the [signed releases walkthrough](@/guide/deployment.md#signed-site-releases).

## Serve

```bash
nida serve ./my-site --port 1702
nida serve --site ./my-site --port 1702
```

Source changes and edits to a selected `--config` file build a fresh output tree, even when the config is outside the site. If a rebuild fails, the server continues serving the last successful output. Restart serve to change the output directory, the base URL path, or server settings.

Flags:

- `--site`, `-s`: site root directory, also accepted as the first argument
- `--config`, `-c`: config file path relative to the site root or absolute
- `--drafts`, `-d`: include draft content
- `--future`, `-f`: include pages dated in the future
- `--base-url`: override `base_url`, for example for preview deployments
- `--output`, `-o`: override `output_dir` (relative to the site root)
- `--port`, `-p`: override the configured server port
- `--compile-sass` runs the local Sass compiler for enabled entry points on trusted sites.

Preview can serve existing output during the initial refresh when its publication marker matches the site root, selected base URL, and draft and future settings. Output from an older marker is refreshed before preview starts. Rebuilds reuse unchanged Markdown within the preview session and responsive image variants from the publication cache. Ctrl+C cancels the build and closes preview.

Preview opens each requested file from a complete build during publication. With live reload enabled, HTML response lengths, byte ranges, and cache validation include the injected script. Other assets stream with caching disabled. A browser that connects after a rebuild refreshes if it is still displaying an earlier version. Visiting a base URL path such as `/blog` redirects to `/blog/` so relative links resolve correctly.

On Linux, preview uses a shorter wait for completed writes and atomic saves. Files that stay open after a write still trigger a refresh. If the site root moves or disappears, preview switches to polling for a replacement at the original path.

## Check

```bash
nida check ./my-site
nida check --site ./my-site --external
```

Plans the full site without writing output. It checks asset output paths, broken `@/` links and their anchor targets, missing local images and responsive image candidates in rendered pages, template errors, unknown shortcodes, and output conflicts, including files whose names differ only by case or Unicode normalization. Validation errors exit with status 1. Unrecognized config keys produce warnings and allow validation to continue. Content [diagnostics](@/reference/config.md#diagnostics) run regardless of `diagnostics.enabled`.

Use root-relative or absolute image URLs in custom 404 pages so assets resolve from nested missing URLs.

`--external` requests HTTP and HTTPS links in published page and section bodies and fails on network errors or HTTP 4xx/5xx. A link such as `//example.com/docs` uses the scheme from `base_url`. Nida tries HEAD first and falls back to GET when needed. The checker connects directly to public addresses, including on redirects. Use `--allow-private-links` with `--external` to check trusted private links or use the environment's HTTP proxy.

The checker rejects links and redirects that include URL credentials. Query strings are sent to the linked URL and omitted from diagnostics and redirect referrers.

Check accepts `--site`/`-s`, `--config`/`-c`, `--drafts`/`-d`, `--future`/`-f`, `--external`, `--allow-private-links`, and `--compile-sass`.

## Migrate

```bash
nida migrate ./old-site ./new-site
nida migrate --from jekyll --dry-run ./old-site ./new-site
```

Converts a Hugo, Jekyll, Zola, Eleventy, or Pelican site into a new Nida site in `DEST`. Nida reads the source and writes a separate site. `DEST` must be a new path or an empty directory for a real migration. The result includes a `config.toml`, converted content, copied static files, templates, and a `MIGRATION.md` report with the validation result and work that remains. See [Migrating to Nida](@/guide/migrating.md) for what each generator converts.

Flags:

- `--from`: the source generator, one of `hugo`, `jekyll`, `zola`, `eleventy`, or `pelican`. The default, `auto`, detects it from files such as `hugo.toml`, `_config.yml`, or `pelicanconf.py`, and asks you to choose when it cannot tell.
- `--urls`: how to handle pages whose Nida URL would differ from the old one. `keep`, the default, sets `path` in the page's front matter so it stays at its old URL. `redirect` lets the page move and adds the old URL to `aliases`, which writes a redirect page.
- `--dry-run`, `-n`: migrate into a temporary directory, print the report, and delete it. Nothing is written to `DEST`.
- `--no-check` skips in-memory validation of the converted site.
- `--compile-sass` runs the local Sass compiler during migration validation. Use it with trusted input. By default the check defers Sass and records any incomplete validation in the report.

A completed migration or dry run exits with status 0. Review the report and summary for validation failures or incomplete checks. Invalid arguments, source errors, and migration or publication failures exit with status 1.

## Version

```bash
nida version
```

Prints the Nida version summary. `nida --version` does the same, and `nida help`, `-h`, or `--help` prints the command list.
