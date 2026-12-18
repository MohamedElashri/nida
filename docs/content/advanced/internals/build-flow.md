+++
title = "Build Flow"
description = "The command path from CLI flags to generated files."
weight = 10
template = "page"
+++

The build flow starts in `internal/cli`. Builds, checks, and preview rebuilds share the same rendering and output producers.

```mermaid
flowchart LR
  CLI[cli: flags and overrides] --> CFG[config.Load]
  CFG --> SITE[site.LoadForBuild]
  SITE --> MD[markdown: shortcodes, images, TOC]
  MD --> IDX[site index and routes]
  IDX --> REN[render.RenderSiteWithImages]
  REN --> PLAN[plan pages, assets, bundles, and artifacts]
  PLAN --> OUT[build: stage and publish]
  PLAN --> CHECK[check: validate destinations in memory]
```

## Entry points

`cmd/nida/main.go` delegates to `internal/cli.Run`, which dispatches the public commands:

| Command | Does |
| --- | --- |
| `init` | Writes the example site from `internal/scaffold`. |
| `new` | Creates content from an archetype with `internal/archetype`. |
| `build` | Runs the full build and writes output. |
| `keygen` (experimental) | Creates an Ed25519 signing key and prints its public key. |
| `verify` (experimental) | Checks a signed local or deployed site release against a supplied public key. |
| `check` | Runs the build up to the write plan, with diagnostics forced on, and writes nothing. |
| `serve` | Builds, serves, watches, and rebuilds. |
| `migrate` | Converts a supported source site and can validate the result with the same plan as `check`. |
| `version` | Prints build metadata from `internal/buildinfo`. |

Flags shared by commands are registered by `addSiteFlags` (`--site`, `--config`) and `addContentFlags` (`--drafts`, `--future`, `--base-url`, `--output`). Parsed values are stored in `commandOptions`.

## Full build

`runBuild` calls `buildSite`:

1. `loadCommandConfig` loads config, collects unknown-key warnings, and applies command-line overrides.
2. `publishSite` opens a staging tree and starts a shared output plan. `site.LoadForBuild` discovers and filters content, applies optional Git dates and diagnostics, renders Markdown in parallel, and builds the site index.
3. `render.RenderSiteWithImages` loads templates and data files, then renders sections, content pages (in parallel), taxonomy pages, and the 404 page. Shortcodes and layouts send generated image derivatives to the plan as they render.
4. `emitSite` claims rendered page paths, then stages static assets and builds the fingerprint manifest. It rewrites matching references in static HTML in staging and in rendered pages before writing them.
5. Generated artifacts and bundle resources claim paths in the same plan. Image diagnostics, when enabled, check the completed plan.
6. With the experimental `--sign-key` flag, the build stages the release information page, then hashes the final staged files. The information page, manifest, and signature claim their output paths through the same plan.
7. A successful build replaces the output directory. A publication lock serializes writers, and the sibling journal lets the next build recover from an interruption.

`runBuild` prints the page and route counts and the elapsed time. The returned `buildResult` holds the config, config path, `site.State`, and rendered pages; serve mode keeps it as the baseline for rebuilds.

## Check

Check forces content diagnostics on and uses the same output producers to detect duplicate destinations and file/directory conflicts. Its output plan records paths in memory. With `--external`, it also requests links found in rendered page bodies.

## Command overrides

Command-line options are applied after config loading:

| Flag | Effect |
| --- | --- |
| `--drafts`, `-d` | `cfg.Drafts = true` |
| `--future`, `-f` | `cfg.Future = true` |
| `--base-url` | Replaces `base_url` |
| `--output`, `-o` | Replaces `output_dir` |
| `--port`, `-p` | Replaces `server.port` |

After `--base-url` or `--output` overrides, Nida reruns `config.Validate` and `config.ValidateOutputConfig` on the effective config.

## Where to change things

Add public CLI flags in `internal/cli/cli.go`, then update CLI tests and the [CLI reference](@/reference/cli.md).

Add a generated artifact to `generatedFiles` so it participates in destination ownership checks.

Add a build phase only after deciding whether it needs rendered HTML. Output rewriting needs generated HTML; content discovery must happen before routing.

## Tests

Use `internal/cli/cli_test.go` for command behavior and end-to-end expectations, such as `nida check` failing on a broken link without writing output. Use package tests for subsystem behavior whenever a change can be checked without the CLI.
