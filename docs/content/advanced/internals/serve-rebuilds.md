+++
title = "Serve Mode And Rebuilds"
description = "How local serving, watching, livereload, and incremental rebuilds work."
weight = 70
template = "page"
+++

`nida serve` is a full build plus a local server and watcher. It uses the same initial build as `nida build`, then keeps the previous `buildResult` in memory for rebuild decisions.

## Server

`internal/server.Start` serves the configured output directory over HTTP. It:

- uses a no-symlink filesystem wrapper
- supports custom `404.html`
- supports sites whose `base_url` contains a path prefix
- injects a livereload script into HTML responses when enabled
- exposes a server-sent-events endpoint for reload messages

The server shuts down when the command context is canceled by `SIGINT` or `SIGTERM`.

## Base Path

The base path comes from `config.BasePath(cfg.BaseURL)`. If the site is configured for `https://example.com/blog/`, serve mode can serve routes under `/blog`.

The base-path wrapper maps requests for the configured prefix back to files in the output directory.

## Watcher

`internal/watcher.Run` prefers native filesystem events on platforms with support and falls back to polling. Polling snapshots file size and modification time.

On macOS, the native watcher monitors both files and directories: directory events alone do not report edits to existing files. Watches are refreshed when files or directories are replaced, including atomic saves by editors.

The watcher skips output directories and VCS directories so generated files do not trigger rebuild loops.

Changed paths are passed back to `internal/cli` as site-relative paths.

## Rebuild Modes

Static-only changes use `assets-only` when the asset pipeline is disabled. Other changes, including Markdown edits, reload the full site. A content edit can change the routes and links used by pages that were never edited.

Asset-only rebuilds sync changed static files. Full rebuilds rediscover content, regenerate sections and route lookups, and rerender the site. Serve retains pending file changes until a rebuild succeeds so a later edit can recover a failed batch.

## Output Updates

After a full rebuild, `writeIncrementalOutputs`:

1. writes changed rendered pages
2. removes stale rendered routes
3. removes generated artifacts that are no longer produced, such as a feed for a section that turned off `generate_feeds`
4. reruns the optional asset pipeline
5. rewrites feeds, sitemap, robots, and search
6. syncs changed static assets
7. recopies page bundle resources

After a successful rebuild, the server sends a livereload event.
