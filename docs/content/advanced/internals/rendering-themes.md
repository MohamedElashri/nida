+++
title = "Rendering, Templates, And Themes"
description = "How Nida loads templates, chooses template names, and exposes theme data."
weight = 50
template = "page"
+++

Rendering is split between `internal/templates` and `internal/render`. Theme resolution lives in `internal/themes`, which every package that reads theme files uses: templates, shortcodes, static assets, SCSS, data files, translations, and archetypes.

`internal/templates` loads Go HTML templates and helper functions. `internal/render` chooses what to render, builds template context, handles theme-facing data, and returns rendered pages.

## Template Loading

Templates are loaded from, in order:

1. built-in partials embedded in `internal/templates/builtin`: `nida-seo` and `nida-scripts`
2. templates of each parent theme the selected theme `extends`, root ancestor first
3. selected theme templates, when `theme` is set
4. site templates

`base.html` and templates in nested directories are treated as shared templates. Top-level `.html` files become renderable templates by filename stem.

For example, `post.html` registers the template name `post` and should contain:

```go-html-template
{{ define "post" }}...{{ end }}
```

At least one template root must contain `base.html`, so a site can rely entirely on its theme; see [required templates](@/guide/templates.md#required-templates). Files under `templates/shortcodes/` are not page templates; `internal/shortcodes` loads them.

## Override Behavior

Template roots are walked in order, and later roots replace earlier entries with the same top-level name. This gives site templates precedence over theme templates, and a child theme precedence over its parent.

Shared templates are parsed into every renderable template, so common definitions can live in `base.html` or nested partial files. They are parsed root by root in the same order, so a site `templates/partials/footer.html` that defines `footer` replaces the theme's `footer` definition.

With `template_dir = "."`, the site template walk skips the dedicated content, static, data, and theme directories. With both `template_dir` and `themes_dir` set to `"."`, it skips the directories of the selected theme and its ancestors. Theme templates enter the render set in their own layers through `internal/themes`.

## Template Helpers

`funcMapWith` in `internal/templates` builds the function map once per template load, and `FuncMap` exposes the same map, including translations, to `internal/shortcodes`. The [template function reference](@/guide/templates.md#template-functions) lists every function.

`resizeImage` sends each distinct derivative from page and shortcode templates to the shared output plan as it is rendered. The build retains the URL for repeat requests.

## Rendering Order

`render.RenderSiteWithImages` loads templates and data, builds theme data, and renders the following pages.

1. section pages
2. content pages
3. taxonomy pages
4. 404 page

Aliases render as redirect pages during page rendering. Paginated page-one aliases also render redirects to canonical first pages.

If `minify_html` is enabled, all rendered pages are minified after rendering and before writing.

## Page Template Selection

Page template selection follows this order:

1. page front matter `template`, if it exists and is loaded
2. section `page_template`, if it exists and is loaded
3. `sections.default_page_template` from config, if it exists and is loaded
4. `post`, if loaded
5. `page`

This means `post` is the normal fallback for content pages, while `page` is the final fallback.

## Section Template Selection

Section template selection follows this order:

1. section front matter `template`, if it exists and is loaded
2. `index` for the root section
3. `section`, if loaded
4. `list`

If none of these exist, rendering fails with a message asking for `section.html`.

All section lists, including the homepage, use the section's `paginate_by` or fall back to the config. The first page uses the section URL. Later pages use the configured pagination path. `.Paginator` is available only when there is more than one page.

## Theme Chain

Theme metadata is loaded from `themes/<name>/config.toml`. A theme can extend another theme with:

```toml
extends = "base"
```

`themes.Chain` returns the chain parent first and rejects circular inheritance. A theme can omit `config.toml` if it extends nothing. `themes.Dirs` returns a requested subdirectory, such as `templates` or `static`, from each theme that has it. `themes.StaticDirs` returns static directories in lookup order, starting with the site and ending with the oldest ancestor.

Theme `[extra]` values are merged with site `[extra]` as a shallow map merge: parent theme values first, then child theme values, then site values, so the most specific value wins. If you need nested merge behavior, add tests because theme-facing fields depend on this map.

## Theme Data

`internal/render/theme.go` merges theme and site `[extra]` with `themes.MergeExtra` and exposes it as `.Theme.Extra`. For older themes it also fills named fields: main menu, social links, footer text, date format, author name, favicon paths, and Umami settings. New themes should read `.Theme.Extra` instead of adding more named fields.

`.Theme.InlineCSS` is the first file found among `templates/style.css.html` in the site, `style.css.html` in each theme root (child first), and `static/site.css`. Template includes resolve relative to the file that contains them. Nida rejects symlinked paths and circular includes. An expansion can read up to 16 MiB of CSS input across up to 1024 include directives.

## Template Context

Render context includes site config, theme data, current URL, canonical URL, page or section data, site index, taxonomy data, paginator data, and robots metadata. Templates read generated HTML through `.Page.BodyHTML` or `.Section.BodyHTML` and mark it trusted with `unsafeHTML`.

Besides `.Page`, `.Section`, `.Pages`, `.Paginator`, and the taxonomy fields, every render receives:

- `.Index`, with the helper methods described in [Site Index And Routing](@/advanced/internals/site-index-routing.md#index-helpers)
- `.Data`, loaded once per build by `internal/datafiles` and carried on `templates.Set`
- `.EditURL`, built in `renderTemplate` from `edit_url` and the source path
- `.Robots`, from `robots_meta`, with `noindex` added on the 404 page

Pages are rendered concurrently with `internal/parallel.Map`, which keeps output order and reports the first error by index. Templates must therefore not rely on side effects between pages.

## Adding Render Behavior

When adding a new template context field, update render types and tests. When adding a template helper, keep it deterministic unless it is intentionally dynamic like `now`.

Rendering changes are often visible across many outputs, so update golden tests in `internal/render/testdata` when the changed HTML is expected.
