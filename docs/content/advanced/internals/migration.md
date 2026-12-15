+++
title = "Migration"
description = "How nida migrate converts other generators' sites, and how to add a new source."
weight = 90
template = "page"
+++

`nida migrate` lives in `internal/migrate`. It reads a site built for another generator and writes a new Nida site to an empty directory. The design rests on three rules:

1. Read the source into a plan. Apply the plan in a temporary directory, then publish to the destination after writing the report.
2. Use Nida's router and an optional validation callback to check URLs and translated layouts.
3. Record changes and items that need attention in `MIGRATION.md` with the source file and line when available.

```mermaid
flowchart LR
  DET[pickSource: Detect scores] --> PLAN[Source.Plan fills a Plan]
  PLAN --> FIN[finishPlan: sections, config.toml, raw HTML]
  FIN --> APPLY[Plan.apply writes staging files]
  APPLY --> URLS[fixURLs: route with Nida, add path or aliases]
  URLS --> TPL[chooseTemplates: translated or starter]
  TPL --> REP[MIGRATION.md]
  REP --> PUB[publish converted site]
```

## Sources

Each generator is a `Source` in its own file: `hugo.go`, `jekyll.go`, `zola.go`, `eleventy.go`, and `pelican.go`.

```go
type Source interface {
	Name() string           // the --from value
	Title() string          // display name
	Detect(root string) int // 0 for "not mine", higher for stronger evidence
	Plan(p *Plan) error     // read the site; must not write anything
}
```

`Detect` must be cheap and must never fail. The highest score wins, and a tie is an error that asks for `--from`. `Plan` describes the new site through these `Plan` methods:

| Method | Use |
| --- | --- |
| `Page(dest, doc, origin, oldURL)` | A content file. `oldURL` is the page's URL on the old site, or `""` if unknown. |
| `Copy(dest, origin)` | A file copied unchanged, such as a static asset or page bundle resource. |
| `Write(dest, data, origin)` | A generated file. |
| `Preserve(origin)` | A file with no Nida equivalent, such as a layout, copied to `_migration/original/` for reference. |
| `Template(name, data)` | A translated template candidate. Layout validation can select the starter set instead. |
| `Placeholder(name, file, line)` | A shortcode Nida has no template for. It renders a visible "needs a template" box instead of breaking the build. |
| `Config` | The `config.toml` builder: `Set`, `Table`, `Taxonomy`. Keys come out in the order they were set. |
| `Report.Add(severity, file, line, ...)` | A note for `MIGRATION.md`. |

If two files claim the same destination, the first is kept and the second is reported. The report also records destinations outside the new site and rejected source paths. `Run` writes to a temporary directory, then publishes it to DEST after writing the report. An interrupted or failed write leaves existing destination files in place.

`Walk` excludes version control directories, a destination nested within the source, and common tooling directories at the site root. It reports skipped nested dependency, cache, or hidden directories and any symlink entries.

## Editing content

`Document` (`document.go`) is a content file whose front matter can be edited without disturbing the rest of it:

- **Unedited documents** are written back byte for byte, except that a leading byte order mark is removed.
- **YAML** is edited through `yaml.v3` nodes, so comments and key order survive.
- **TOML** is edited line by line on top-level keys, including multi-line arrays. Only when a line edit would break the file is the front matter re-encoded from its values.
- **JSON** front matter (Hugo) becomes YAML, since Nida reads only TOML and YAML.
- **Files without front matter** get TOML front matter when a key is first set. Nida requires front matter on every content file.
- **Formatting:** CRLF line endings and trailing spaces after delimiters are handled. Output keeps the file's line endings.

`RewriteProse` (`body.go`) applies a rewrite to Markdown prose only. Fenced code blocks and inline code spans pass through untouched, so a shortcode shown as an example in a code block is never converted. The migration rewriter can still treat indented code as prose. Nida's build-time shortcode scanner separately protects indented code blocks and HTML comments.

`NormalizeDate` rewrites dates Nida can't read, such as Jekyll's `2024-05-01 10:00:00 -0500`, into RFC 3339 or a TOML date.

## After planning

`finishPlan` adds what every site needs:
- an `_index.md` for each content directory that has none;
- `markdown.unsafe_html = true` when any page uses raw HTML (with a note explaining the trust trade-off);
- placeholder `title` and `base_url` values, reported, when the old site set none;
- `config.toml` itself and the starter stylesheet.

`fixURLs` (`urls.go`) loads the written site with `content.Discover` and `site.BuildPathLookup`, which give each page's real Nida URL without rendering anything. It compares that URL with `oldURL`:
- **Match:** the page counts as unchanged.
- **Mismatch, default `--urls keep`:** the page gets a `path` set to its old URL.
- **Mismatch, `--urls redirect`:** the old URL is added to `aliases`.

A fix never takes a URL that something else serves: another page, a section, a taxonomy page, an alias, a feed, the sitemap, `robots.txt`, the search index, or a static file. A collision is reported instead. Pages that move back to their old URLs free the ones Nida gave them first, so two pages can trade URLs. The pass also reports page bundles whose resources would overwrite each other, which can happen when pages are written as files such as `/posts/a.html` and `/posts/b.html`. Old URLs are cleaned before comparison: the scheme and host are dropped, percent escapes are decoded, and a trailing `index.html` becomes its directory. Sources should still emit `[permalinks]` patterns that reproduce the old scheme, so only exceptions need a `path`.

`chooseTemplates` tries translated templates first. A layout rendering failure selects the starter templates and preserves the translations in `_migration/translated-templates/`. Incomplete Sass checks and validation failures outside the layouts are reported without discarding the translated templates. The CLI supplies the check callback.

## Testing a source

Each source has a fixture site in `internal/migrate/testdata/<name>/site/` and its expected output in `testdata/<name>/want/`. `runGolden` migrates the fixture, checks that the result builds, and compares every file:

```bash
go test ./internal/migrate -run Golden
go test ./internal/migrate -run ZolaGolden -update   # accept new output
```

Read the diff before accepting it. The golden files define correct behavior, not just current behavior. Add each new edge case to the fixture rather than to a separate test site, so every case is also checked to build.

## Adding a source

1. **Create the source.** Add `<name>.go` with a type implementing `Source`, and append it to `Sources` in `migrate.go`.
2. **Detect it.** Score marker files; two markers should outscore one.
3. **Map the config.** Every key you don't map should become an `Unsupported` note.
4. **Convert the content.** Walk it with `Plan.Walk`, parse each file with `ParseDocument`, call `MoveCustomPath` unless `path` already means a URL in that generator, rename and normalize keys, rewrite the body with `RewriteProse`, and pass the page's old URL to `Page`.
5. **Keep the rest.** Copy static files, and `Preserve` templates and anything else that has no equivalent.
6. **Test it.** Add a fixture and a `Test<Name>Golden` test, and document the source in [Migrating to Nida](@/guide/migrating.md).
