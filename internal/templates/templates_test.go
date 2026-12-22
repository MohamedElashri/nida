package templates

import (
	"encoding/base64"
	"html/template"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/i18n"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func TestLoadFixtureTemplates(t *testing.T) {
	siteRoot := filepath.Join("..", "..", "example-site")
	cfg, _, err := config.Load(config.Options{SiteRoot: siteRoot})
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	set, err := Load(siteRoot, cfg)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if !set.Has("index") || !set.Has("post") || !set.Has("page") {
		t.Fatalf("expected core templates to load, got %v", availableNames(set))
	}
}

func TestLoadMissingBaseTemplate(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.TemplateDir = "templates"

	if err := osMkdirAll(filepath.Join(dir, cfg.TemplateDir), 0o755); err != nil {
		t.Fatalf("mkdir templates: %v", err)
	}

	_, err := Load(dir, cfg)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadUsesHTMLTemplateFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.TemplateDir = "templates"
	templateDir := filepath.Join(dir, cfg.TemplateDir)

	if err := os.MkdirAll(templateDir, 0o755); err != nil {
		t.Fatalf("mkdir templates: %v", err)
	}
	if err := os.WriteFile(filepath.Join(templateDir, "base.html"), []byte(`{{ define "base" }}{{ template "content" . }}{{ end }}`), 0o644); err != nil {
		t.Fatalf("write base: %v", err)
	}
	if err := os.WriteFile(filepath.Join(templateDir, "index.html"), []byte(`{{ define "index" }}home{{ end }}`), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(templateDir, "ignored.txt"), []byte(`{{ define "ignored" }}old{{ end }}`), 0o644); err != nil {
		t.Fatalf("write ignored: %v", err)
	}

	set, err := Load(dir, cfg)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if !set.Has("index") {
		t.Fatalf("expected index.html to load, got %v", availableNames(set))
	}
	if set.Has("ignored") {
		t.Fatalf("expected non-HTML files to be ignored, got %v", availableNames(set))
	}
}

func TestRootTemplatesSkipGeneratedPublicationDirectories(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.TemplateDir = "."
	cfg.OutputDir = "build/current"
	const generated = "Example: {{ missingExampleFunction }}"
	for rel, body := range map[string]string{
		"base.html":                                `{{ define "base" }}Base{{ end }}`,
		"index.html":                               `{{ define "index" }}{{ template "ordinary" }}{{ end }}`,
		".nida-build-handmade/partial.html":        `{{ define "ordinary" }}site partial{{ end }}`,
		"build/current/page.html":                  generated,
		"build/.nida-build-current/next/page.html": generated,
		"old/" + safepath.PublicationOutputMarker:  safepath.PublicationMarker,
		"old/page.html":                            generated,
		".nida-build-old/owner":                    safepath.PublicationMarker,
		".nida-build-old/previous/page.html":       generated,
	} {
		file := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set, err := Load(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := set.Execute("index", nil); err != nil || got != "site partial" {
		t.Fatalf("index rendered %q, %v; want site partial", got, err)
	}
}

func TestRootTemplatesKeepThemeLayersSeparate(t *testing.T) {
	for _, themesDir := range []string{"themes", "."} {
		t.Run(themesDir, func(t *testing.T) {
			root := t.TempDir()
			cfg := config.DefaultSiteConfig()
			cfg.TemplateDir, cfg.ThemesDir, cfg.Theme = ".", themesDir, "child"
			files := map[string]string{
				"base.html":           `{{ define "base" }}site {{ template "parent" . }} {{ template "local" . }}{{ end }}`,
				"index.html":          `{{ define "index" }}{{ template "base" . }}{{ end }}`,
				"partials/local.html": `{{ define "local" }}partial{{ end }}`,
				"static/demo.html":    `<template>{{#if ready}}Ready{{/if}}</template>`,
				"content/demo.html":   `<template>{{#if ready}}Ready{{/if}}</template>`,
				"data/demo.html":      `<template>{{#if ready}}Ready{{/if}}</template>`,
				filepath.Join(themesDir, "parent", "templates", "partials", "parent.html"): `{{ define "parent" }}inherited{{ end }}`,
				filepath.Join(themesDir, "child", "config.toml"):                           `extends = "parent"`,
				filepath.Join(themesDir, "child", "templates", "base.html"):                `{{ define "base" }}child base{{ end }}`,
			}
			if themesDir != "." {
				files[filepath.Join(themesDir, "unused", "templates", "base.html")] = `{{ define "base" }}unused base{{ end }}`
			}
			for rel, body := range files {
				file := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			set, err := Load(root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := set.Execute("index", nil); err != nil || got != "site inherited partial" {
				t.Fatalf("index rendered %q, %v; want site inherited partial", got, err)
			}
		})
	}
}

func TestDocumentDirectionTemplateHelper(t *testing.T) {
	got, err := executeTemplateText(`{{ documentDirection . }}`, "ar")
	if err != nil {
		t.Fatalf("execute template helper: %v", err)
	}
	if got != "rtl" {
		t.Fatalf("expected rtl, got %q", got)
	}
}

func TestAssetTemplateHelperUsesBasePath(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/docs/"

	got, err := executeTemplateTextWithConfig(`{{ asset "css/site.css" }}`, nil, cfg)
	if err != nil {
		t.Fatalf("execute asset helper: %v", err)
	}
	if got != "/docs/css/site.css" {
		t.Fatalf("expected base-path asset URL, got %q", got)
	}
}

func TestAssetTemplateHelperRejectsTraversal(t *testing.T) {
	_, err := executeTemplateText(`{{ asset "../secret.css" }}`, nil)
	if err == nil {
		t.Fatal("expected traversal asset path to fail")
	}
}

func TestImagePresetTemplateHelpers(t *testing.T) {
	root := t.TempDir()
	writeTemplatePNG(t, root, "images/photo map.png", 700)
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/blog/"
	cfg.Pipeline.Images.Enabled = true

	got, err := executeTemplateTextWithSiteRoot(`{{ imagePresetSrcset "thumb" "images/photo%20map.png" }}|{{ imagePresetSizes "thumb" }}`, nil, root, cfg)
	if err != nil {
		t.Fatalf("execute image preset helpers: %v", err)
	}

	want := "/blog/images/photo%20map.320w.png 320w, /blog/images/photo%20map.640w.png 640w, /blog/images/photo%20map.png 700w|(max-width: 700px) 50vw, 320px"
	if got != want {
		t.Fatalf("unexpected preset output\nwant: %q\n got: %q", want, got)
	}
}

func TestReadFileRejectsAbsolutePath(t *testing.T) {
	got, err := executeTemplateText(`{{ readFile "/etc/passwd" }}`, nil)
	if err == nil {
		t.Fatalf("expected absolute readFile path to fail, got %q", got)
	}
}

func TestReadFileRejectsTraversal(t *testing.T) {
	got, err := executeTemplateText(`{{ readFile "../secret.txt" }}`, nil)
	if err == nil {
		t.Fatalf("expected traversal readFile path to fail, got %q", got)
	}
}

func TestReadFileAllowsContentBundleResource(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultSiteConfig()
	path := filepath.Join(dir, cfg.ContentDir, "publications", "example-paper")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir content bundle: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "cite.bib"), []byte("@article{example}"), 0o644); err != nil {
		t.Fatalf("write bundle resource: %v", err)
	}

	got, err := executeTemplateTextWithSiteRoot(`{{ readFile "content/publications/example-paper/cite.bib" }}`, nil, dir, cfg)
	if err != nil {
		t.Fatalf("expected content bundle resource to be readable: %v", err)
	}
	if got != "@article{example}" {
		t.Fatalf("unexpected content bundle resource\nwant: %q\n got: %q", "@article{example}", got)
	}
}

func TestRootReadFileRejectsGeneratedPublications(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.ContentDir, cfg.OutputDir = ".", "build/current"
	for rel, body := range map[string]string{
		"articles/cite.txt":                            "source",
		"reused/fragment.txt":                          "source",
		"reused/" + safepath.PublicationOutputMarker:   safepath.PublicationMarker,
		"build/current/articles/cite.txt":              "generated",
		"previous/articles/cite.txt":                   "generated",
		"previous/" + safepath.PublicationOutputMarker: safepath.PublicationMarker,
		".nida-build-previous/owner":                   safepath.PublicationMarker,
		".nida-build-previous/next/cite.txt":           "generated",
	} {
		file := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := readFileFunc(root, cfg)
	for _, name := range []string{"articles/cite.txt", "reused/fragment.txt"} {
		if got, err := read(name); err != nil || got != "source" {
			t.Errorf("read %s: got %q, %v; want source", name, got, err)
		}
	}
	for _, name := range []string{"build/current/articles/cite.txt", "previous/articles/cite.txt"} {
		if got, err := read(name); err == nil || !strings.Contains(err.Error(), "generated publication output") {
			t.Errorf("read %s: got %q, %v; want generated publication rejection", name, got, err)
		}
	}
	if got, err := read(".nida-build-previous/next/cite.txt"); err == nil {
		t.Errorf("read generated staging content %q", got)
	}
}

func osMkdirAll(path string, mode uint32) error {
	return os.MkdirAll(path, os.FileMode(mode))
}

func executeTemplateText(text string, data any) (string, error) {
	return executeTemplateTextWithConfig(text, data, config.DefaultSiteConfig())
}

func executeTemplateTextWithConfig(text string, data any, cfg config.SiteConfig) (string, error) {
	return executeTemplateTextWithSiteRoot(text, data, ".", cfg)
}

func executeTemplateTextWithSiteRoot(text string, data any, siteRoot string, cfg config.SiteConfig) (string, error) {
	tmpl, err := template.New("test").Funcs(funcMap(siteRoot, cfg)).Parse(text)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	if err := tmpl.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

func TestLoadAppliesThemeChainThenSiteOverrides(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("themes/base/config.toml", "")
	write("themes/base/templates/base.html", `{{ define "footer" }}base-footer{{ end }}{{ define "brand" }}base-brand{{ end }}`)
	write("themes/base/templates/page.html", `{{ define "page" }}base-page {{ template "brand" }} {{ template "footer" }}{{ end }}`)
	write("themes/base/templates/post.html", `{{ define "post" }}base-post{{ end }}`)
	write("themes/ink/config.toml", `extends = "base"`)
	write("themes/ink/templates/partials/brand.html", `{{ define "brand" }}ink-brand{{ end }}`)
	write("themes/ink/templates/post.html", `{{ define "post" }}ink-post {{ template "footer" }}{{ end }}`)
	write("templates/partials/footer.html", `{{ define "footer" }}site-footer{{ end }}`)

	cfg := config.DefaultSiteConfig()
	cfg.Theme = "ink"
	set, err := Load(root, cfg)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	page, err := set.Execute("page", nil)
	if err != nil {
		t.Fatalf("execute page: %v", err)
	}
	if page != "base-page ink-brand site-footer" {
		t.Fatalf("unexpected page output %q", page)
	}
	post, err := set.Execute("post", nil)
	if err != nil {
		t.Fatalf("execute post: %v", err)
	}
	if post != "ink-post site-footer" {
		t.Fatalf("unexpected post output %q", post)
	}
}

func availableNames(set Set) []string {
	names := make([]string, 0, len(set.templates))
	for name := range set.templates {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func funcMap(siteRoot string, cfgs ...config.SiteConfig) template.FuncMap {
	cfg := config.DefaultSiteConfig()
	if len(cfgs) > 0 {
		cfg = cfgs[0]
	}
	return funcMapWith(siteRoot, cfg, i18n.Translations{}, nil)
}

func TestImageSrcsetSkipsWidthsWiderThanTheOriginal(t *testing.T) {
	dir := t.TempDir()
	writeTemplatePNG(t, dir, "images/small.png", 300)
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.com/blog/"
	cfg.Pipeline.Images.Enabled = true
	cfg.Pipeline.Images.Widths = []int{100, 400, 800}
	got, err := executeTemplateTextWithSiteRoot(`{{ imageSrcset "images/small.png" }}|{{ imageSrcset "images/missing.png" }}|{{ resizeImage "images/small.png" 50 40 "" }}`, nil, dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(got, "|")
	if len(parts) != 3 {
		t.Fatalf("expected three helper results, got %q", got)
	}
	if parts[0] != "/blog/images/small.100w.png 100w, /blog/images/small.png 300w" {
		t.Errorf("srcset = %q", parts[0])
	}
	if parts[1] != "" {
		t.Errorf("srcset for a missing image = %q", parts[1])
	}
	if !strings.HasPrefix(parts[2], "/blog/processed_images/small.") {
		t.Errorf("resizeImage = %q, want the base path", parts[2])
	}

	cfg.Pipeline.Images.Enabled = false
	got, err = executeTemplateTextWithSiteRoot(`{{ imageSrcset "images/small.png" }}|{{ imageVariant "images/small.png" 100 }}`, nil, dir, cfg)
	if want := "/blog/images/small.png 300w|/blog/images/small.100w.png"; err != nil || got != want {
		t.Fatalf("disabled pipeline helpers returned %q, %v; want %q", got, err, want)
	}
}

func TestImageSrcsetUsesOnlyOriginalWebP(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "static"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A lossless 2x2 WebP, so the 1px width would otherwise qualify.
	data, err := base64.StdEncoding.DecodeString("UklGRiwAAABXRUJQVlA4TB8AAAAvAUAAAB8gEEjeHzqN+RcQFPwf3fxHZA/gBgwR/Q8BAA==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "static", "photo.webp"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultSiteConfig()
	cfg.Pipeline.Images.Enabled = true
	cfg.Pipeline.Images.Widths = []int{1}
	got, err := executeTemplateTextWithSiteRoot(`{{ imageSrcset "photo.webp" }}`, nil, root, cfg)
	if err != nil || got != "/photo.webp 2w" {
		t.Fatalf("WebP srcset = %q, %v; want the original only", got, err)
	}
}

func writeTemplatePNG(t *testing.T, root, name string, width int) {
	t.Helper()
	file := filepath.Join(root, "static", filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, width, 200))); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
