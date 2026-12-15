+++
title = "Config And Path Safety"
description = "How configuration is loaded, normalized, validated, and kept inside the site root."
weight = 20
template = "page"
+++

`internal/config` owns the public configuration contract. Most other packages receive a `config.SiteConfig` and should not reinterpret raw TOML.

## Load Sequence

`config.Load` follows this sequence:

1. resolve the site root
2. choose `config.toml` or the explicit config path
3. read TOML
4. start from `DefaultSiteConfig`
5. decode TOML into the default config
6. decode again with unknown fields disallowed, turning each unknown key into an entry in `cfg.Warnings`
7. normalize values
8. validate values and check that output paths are separate from protected inputs and the selected config

Starting from defaults means new optional fields should usually be added to `DefaultSiteConfig`, not patched after loading.

## Warnings

`SiteConfig.Warnings` (tagged `toml:"-"`) stores unknown-key warnings such as `unknown config key "markdown.hardwraps" is ignored`. The CLI prints them to stderr for `build`, `serve`, and `check`. Names under `extra`, `permalinks`, and `pipeline.images.presets` are open-ended. Each preset still has defined fields, so a misspelled field under a preset can warn.

## Normalization

`normalize` trims text values and cleans path-like values:

- content, template, static, output, themes, and data directories
- feed, RSS, sitemap, robots, and search filenames
- SCSS entry directory
- theme name and syntax theme
- server host, `robots_meta`, and `edit_url`
- image filter and compression names, preset names, and preset `sizes`

When adding a config field, decide whether it is display text, a URL, a relative path, or an open-ended value. Only path-like fields should go through path cleaning.

## Validation

`Validate` enforces:

- required `base_url`
- absolute `http` or `https` base URL
- required `title`
- positive pagination
- positive enabled feed limits, and different filenames for `[feed]` and `[rss]`
- non-negative `home.limit` and `search.body_limit`
- valid server port
- unique non-empty taxonomy names
- safe relative paths for configured directories and filenames
- separation between `output_dir` and each protected directory, including content, templates, static files, themes, data, translations, archetypes, and `.git`
- safe theme name
- safe SCSS entry path when SCSS is enabled

`Validate` collects independent settings errors. `ValidateOutputConfig` also checks for filesystem aliases of protected directories and rejects an output directory that contains the selected config file. Publication validates the journal path before creating a staging tree.

## Safepath Contract

Filesystem-facing packages should use `internal/safepath` when joining configured paths with the site root or output root.

Join configured paths with `safepath.Join` and handle its error before using the path. Use `safepath.OpenFile` or `OpenDirectory` for source reads. Discovery uses rooted reads for neighboring content files and checks each file before opening it. The output plan validates destination ownership and writes through a rooted handle to the staging directory.

## Adding Config

When adding a config key:

1. add the field to `SiteConfig` or a nested config type
2. add a default when the feature is optional
3. normalize if the value is path-like or whitespace-sensitive
4. validate if bad values can cause confusing output or unsafe IO
5. update `docs/content/reference/config.md`
6. add config tests, including one that the key does not produce an unknown-key warning

If the config changes public behavior, update example sites when useful.
