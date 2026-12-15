+++
title = "Serve Mode And Rebuilds"
description = "How local serving, file watching, live reload, and rebuild caching work."
weight = 70
template = "page"
+++

`nida serve` is a full build plus a local server and watcher. It uses the same output plan as `nida build` and can serve the previous publication during the initial refresh.

## Server

The preview server serves files from the published tree. With live reload enabled, it buffers successful HTML GET responses to insert the reload script.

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

If Linux reports that its event queue overflowed, Nida switches to polling and requests a rebuild after taking a fresh snapshot.

On macOS, the native watcher monitors both files and directories: directory events alone do not report edits to existing files. Watches are refreshed when files or directories are replaced, including atomic saves by editors.

Watching starts before the first build. Changes that happen during a build queue another rebuild. Events can coalesce because each rebuild reads the current source tree. The watcher skips output directories and VCS directories so generated files do not trigger rebuild loops.

Changes inside the site are reported as site-relative paths. If the selected config is outside the site, Nida watches that file separately and reports its full path. Rebuild callbacks run one at a time.

## Rebuilds

Builds and preview reuse unchanged responsive image variants across sessions. Cached bytes live in the publication journal beside the output directory so the watcher skips them. Interrupting preview cancels image work before publishing and closes open live reload connections.

A preview rebuild uses the same render and publish pipeline as `nida build`. It reuses Markdown results within the preview session when the source, route lookup, Markdown settings, translations, and referenced images still match. Pages with shortcode syntax render again so their templates can use current site data and emit assets.

Replacing the complete output tree removes deleted routes, old fingerprints, obsolete image variants, and files from themes that are no longer active. The watcher skips the output tree and the publication journal.

If generation fails, the server keeps serving the last successful build. The next source event reads the whole source tree again. A successful publication sends a livereload event.

Restart serve to change the output directory, the base URL path, or server settings.
