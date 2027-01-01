package cli

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/buildinfo"
	"github.com/MohamedElashri/nida/internal/bundled"
	"github.com/MohamedElashri/nida/internal/markdown"
	"github.com/MohamedElashri/nida/internal/migrate"
	"github.com/MohamedElashri/nida/internal/pipeline"
	"github.com/MohamedElashri/nida/internal/safepath"
)

func TestBuildLoadsConfigFromSiteRoot(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := run(stdout, stderr, []string{
		"build",
		"--site", filepath.Join("..", "..", "example-site"),
	})
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "config=") {
		t.Fatalf("expected config path in output, got %q", stdout.String())
	}
}

func TestBuildLoadsArabicExampleSite(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := run(stdout, stderr, []string{
		"build",
		"--site", filepath.Join("..", "..", "example-site-ar"),
	})
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "rendered=") {
		t.Fatalf("expected build summary in output, got %q", stdout.String())
	}
}

func TestInitCreatesBuildableExampleSite(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	target := filepath.Join(t.TempDir(), "my-site")

	code := run(stdout, stderr, []string{"init", target})
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "nida init: created") {
		t.Fatalf("expected init summary in output, got %q", stdout.String())
	}

	for _, path := range []string{
		"config.toml",
		"content/_index.md",
		"content/pages/about.md",
		"content/pages/search.md",
		"content/posts/_index.md",
		"content/posts/welcome.md",
		"content/posts/markdown-tour.md",
		"content/posts/content-model/index.md",
		"content/posts/content-model/bundle-note.txt",
		"templates/base.html",
		"templates/index.html",
		"templates/post.html",
		"templates/page.html",
		"templates/search.html",
		"templates/list.html",
		"templates/taxonomy.html",
		"static/site.css",
	} {
		if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(path))); err != nil {
			t.Fatalf("expected scaffolded file %s: %v", path, err)
		}
	}

	buildOut := &bytes.Buffer{}
	buildErr := &bytes.Buffer{}
	code = run(buildOut, buildErr, []string{"build", "--site", target})
	if code != 0 {
		t.Fatalf("expected scaffolded site to build, got %d stderr=%s", code, buildErr.String())
	}
	if !strings.Contains(buildOut.String(), "rendered=") {
		t.Fatalf("expected build summary in output, got %q", buildOut.String())
	}
	if _, err := os.Stat(filepath.Join(target, "public", "index.html")); err != nil {
		t.Fatalf("expected generated homepage: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "public", "posts", "markdown-tour", "index.html")); err != nil {
		t.Fatalf("expected generated markdown tour: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "public", "tags", "workflow", "index.html")); err != nil {
		t.Fatalf("expected generated taxonomy page: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "public", "search", "index.html")); err != nil {
		t.Fatalf("expected generated search page: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "public", "search_index.en.js")); err != nil {
		t.Fatalf("expected generated search index: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "public", "posts", "content-model", "bundle-note.txt")); err != nil {
		t.Fatalf("expected copied bundle resource: %v", err)
	}
}

func TestInitRefusesNonEmptyDirectory(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "keep.txt"), []byte("existing"), 0o644); err != nil {
		t.Fatalf("write existing file: %v", err)
	}

	code := run(stdout, stderr, []string{"init", target})
	if code == 0 {
		t.Fatal("expected non-zero exit code")
	}
	if !strings.Contains(stderr.String(), "is not empty") {
		t.Fatalf("expected non-empty error, got %q", stderr.String())
	}
}

func TestLoadCommandConfigAppliesServeOverrides(t *testing.T) {
	cfg, _, err := loadCommandConfig(commandOptions{
		siteRoot: filepath.Join("..", "..", "example-site"),
		drafts:   true,
		port:     1313,
	})
	if err != nil {
		t.Fatalf("loadCommandConfig returned error: %v", err)
	}
	if !cfg.Drafts {
		t.Fatal("expected drafts override")
	}
	if cfg.Server.Port != 1313 {
		t.Fatalf("expected port override 1313, got %d", cfg.Server.Port)
	}
}

func TestLoadCommandConfigUsesUpdatedDefaultServePort(t *testing.T) {
	cfg, _, err := loadCommandConfig(commandOptions{
		siteRoot: filepath.Join("..", "..", "example-site"),
	})
	if err != nil {
		t.Fatalf("loadCommandConfig returned error: %v", err)
	}
	if cfg.Server.Port != 1702 {
		t.Fatalf("expected default port 1702, got %d", cfg.Server.Port)
	}
}

func TestBuildReportsConfigErrors(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := run(stdout, stderr, []string{
		"build",
		"--site", t.TempDir(),
	})
	if code == 0 {
		t.Fatal("expected non-zero exit code")
	}
	if !strings.Contains(stderr.String(), "error: load config") {
		t.Fatalf("expected config error, got %q", stderr.String())
	}
}

func TestVersionReportsReleaseVersionOnly(t *testing.T) {
	originalVersion := buildinfo.Version
	originalCommit := buildinfo.Commit
	originalDate := buildinfo.Date
	originalBuiltBy := buildinfo.BuiltBy
	t.Cleanup(func() {
		buildinfo.Version = originalVersion
		buildinfo.Commit = originalCommit
		buildinfo.Date = originalDate
		buildinfo.BuiltBy = originalBuiltBy
	})

	buildinfo.Version = "0.2.0"
	buildinfo.Commit = "abc1234"
	buildinfo.Date = "2026-04-23T10:00:00Z"
	buildinfo.BuiltBy = "goreleaser"

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := run(stdout, stderr, []string{"version"})
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d stderr=%s", code, stderr.String())
	}

	output := stdout.String()
	if output != "nida version 0.2.0\n" {
		t.Fatalf("expected release version only, got %q", output)
	}
}

func TestVersionReportsDevBuildMetadata(t *testing.T) {
	originalVersion := buildinfo.Version
	originalCommit := buildinfo.Commit
	originalDate := buildinfo.Date
	originalBuiltBy := buildinfo.BuiltBy
	t.Cleanup(func() {
		buildinfo.Version = originalVersion
		buildinfo.Commit = originalCommit
		buildinfo.Date = originalDate
		buildinfo.BuiltBy = originalBuiltBy
	})

	buildinfo.Version = "dev"
	buildinfo.Commit = "abc1234"
	buildinfo.Date = "2026-04-23T10:00:00Z"
	buildinfo.BuiltBy = "local"

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := run(stdout, stderr, []string{"version"})
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d stderr=%s", code, stderr.String())
	}

	output := stdout.String()
	if !strings.Contains(output, "nida version dev") {
		t.Fatalf("expected version in output, got %q", output)
	}
	if !strings.Contains(output, "commit=abc1234") {
		t.Fatalf("expected commit in output, got %q", output)
	}
	if !strings.Contains(output, "builtBy=local") {
		t.Fatalf("expected builtBy in output, got %q", output)
	}
}

func TestHelpIncludesVersionCommand(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := run(stdout, stderr, []string{"help"})
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "nida version") {
		t.Fatalf("expected version command in help, got %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "nida init [PATH]") {
		t.Fatalf("expected init command in help, got %q", stdout.String())
	}
}

func TestColorsDoNotDecorateNonTerminalWriters(t *testing.T) {
	colors := colorsFor(&bytes.Buffer{})

	got := colors.command("nida build:")
	if got != "nida build:" {
		t.Fatalf("expected plain command for non-terminal writer, got %q", got)
	}
}

func TestColorsRespectNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")

	colors := terminalColors{enabled: writerSupportsColor(os.Stdout)}
	got := colors.error("error:")
	if got != "error:" {
		t.Fatalf("expected plain error with NO_COLOR, got %q", got)
	}
}

func TestCheckReportsBrokenLinksWithoutWritingOutput(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}

	stdout.Reset()
	if code := run(stdout, stderr, []string{"check", "--site", dir}); code != 0 {
		t.Fatalf("expected a clean check, got %d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "nida check: ok") {
		t.Fatalf("unexpected output %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "public")); !os.IsNotExist(err) {
		t.Fatalf("check must not write output, stat err=%v", err)
	}

	about := filepath.Join(dir, "content", "pages", "about.md")
	data, err := os.ReadFile(about)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(about, append(data, []byte("\n[gone](@/posts/missing.md)\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(stdout, stderr, []string{"check", "--site", dir}); code == 0 {
		t.Fatal("expected check to fail on a broken internal link")
	}
	if !strings.Contains(stderr.String(), "posts/missing.md") {
		t.Fatalf("expected the broken link in the error, got %q", stderr.String())
	}
}

func TestCheckExternalIncludesSectionAndProtocolRelativeLinks(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for name, suffix := range map[string]string{
		"config.toml":             "\n[markdown]\nunsafe_html = true\n",
		"content/pages/about.md":  "\n<a href=\"//127.0.0.1:1/article-link\">Article link</a>\n",
		"content/posts/_index.md": "\n[Section link](https://127.0.0.1:1/section-link)\n",
	} {
		file := filepath.Join(dir, name)
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(body, suffix...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := run(stdout, stderr, []string{"check", "--external", dir}); code == 0 {
		t.Fatal("expected the public-only checker to reject both local URLs")
	}
	for _, want := range []string{"http://127.0.0.1:1/article-link", "https://127.0.0.1:1/section-link", "2 of 2 external links failed"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("expected %q in %s", want, stderr)
		}
	}
}

func TestLoadCommandConfigAppliesBuildOverrides(t *testing.T) {
	cfg, _, err := loadCommandConfig(commandOptions{
		siteRoot:  filepath.Join("..", "..", "example-site"),
		baseURL:   "https://preview.example.org/pr-1/",
		outputDir: "./preview/",
	})
	if err != nil {
		t.Fatalf("loadCommandConfig returned error: %v", err)
	}
	if cfg.BaseURL != "https://preview.example.org/pr-1/" || cfg.OutputDir != "preview" {
		t.Fatalf("overrides not applied: base_url=%q output_dir=%q", cfg.BaseURL, cfg.OutputDir)
	}
	if _, _, err := loadCommandConfig(commandOptions{siteRoot: filepath.Join("..", "..", "example-site"), baseURL: "not a url"}); err == nil {
		t.Fatal("expected invalid base URL override to fail")
	}
}

func TestBuildRendersMathAndDiagramsAtBuildTime(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	if code := run(stdout, stderr, []string{"build", "--site", dir}); code != 0 {
		t.Fatalf("build failed: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "vendor")); !os.IsNotExist(err) {
		t.Fatalf("a site without math or diagrams must not get bundled files, stat err=%v", err)
	}

	post := filepath.Join(dir, "content", "posts", "diagram.md")
	if err := os.WriteFile(post, []byte("+++\ntitle = \"Diagram\"\ndate = 2025-01-01\n+++\n\n```mermaid\ngraph LR\n  A --> B\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run(stdout, stderr, []string{"build", "--site", dir}); code != 0 {
		t.Fatalf("build failed: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "vendor")); !os.IsNotExist(err) {
		t.Fatalf("diagrams render at build time and need no bundled files, stat err=%v", err)
	}
	html, err := os.ReadFile(filepath.Join(dir, "public", "posts", "diagram", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `class="pele pele-flowchart"`) || strings.Contains(string(html), "/vendor/") {
		t.Fatalf("expected an inline SVG diagram and no bundled scripts, got %s", html)
	}

	if err := os.WriteFile(post, []byte("+++\ntitle = \"Diagram\"\ndate = 2025-01-01\n+++\n\n```mermaid\ngraph LR\n  A --> B[[\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(stdout, stderr, []string{"build", "--site", dir}); code == 0 {
		t.Fatal("expected a broken diagram to fail the build")
	}
	if !strings.Contains(stderr.String(), "diagram.md") || !strings.Contains(stderr.String(), "mermaid diagram") {
		t.Fatalf("expected the error to name the page and the diagram, got %s", stderr.String())
	}
	if err := os.Remove(post); err != nil {
		t.Fatal(err)
	}

	mathPost := filepath.Join(dir, "content", "posts", "math.md")
	if err := os.WriteFile(mathPost, []byte("+++\ntitle = \"Math\"\ndate = 2025-01-01\n+++\n\nEuler: $e^{i\\pi} + 1 = 0$\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(stdout, stderr, []string{"build", "--site", dir}); code == 0 || !strings.Contains(stderr.String(), "markdown.math is off") {
		t.Fatalf("expected TeX to fail the build while math is off, got %s", stderr.String())
	}

	cfgPath := filepath.Join(dir, "config.toml")
	cfgData, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, append(cfgData, []byte("\n[markdown]\nmath = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(stdout, stderr, []string{"build", "--site", dir}); code != 0 {
		t.Fatalf("build failed: %s", stderr.String())
	}
	html, err = os.ReadFile(filepath.Join(dir, "public", "posts", "math", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	stylesheet := "/" + bundled.MathLatinModern.Dir() + "/latin-modern.css"
	head, _, hasHead := strings.Cut(string(html), "</head>")
	if !hasHead || !strings.Contains(head, stylesheet) || !strings.Contains(string(html), `<math xmlns="http://www.w3.org/1998/Math/MathML" display="inline">`) {
		t.Fatalf("expected the math stylesheet in <head> and MathML in the page, got %s", html)
	}
	about, err := os.ReadFile(filepath.Join(dir, "public", "about", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(about), stylesheet) {
		t.Fatal("expected the math stylesheet site-wide, on pages without math too")
	}
	var written []string
	_ = filepath.WalkDir(filepath.Join(dir, "public", "vendor"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			written = append(written, filepath.Base(path))
		}
		return nil
	})
	slices.Sort(written)
	if !slices.Equal(written, []string{"GUST-FONT-LICENSE.txt", "latin-modern.css", "latinmodernmath.woff2"}) {
		t.Fatalf("expected only the stylesheet, font, and license, got %v", written)
	}
}

func TestSiteCommandsAcceptPositionalSitePath(t *testing.T) {
	parsers := map[string]func([]string) (commandOptions, error){
		"build": parseBuildFlags,
		"serve": parseServeFlags,
		"check": parseCheckFlags,
	}
	cases := []struct {
		name   string
		args   []string
		site   string
		drafts bool
	}{
		{name: "default", args: nil, site: "."},
		{name: "positional", args: []string{"my-site"}, site: "my-site"},
		{name: "flags before path", args: []string{"--drafts", "my-site"}, site: "my-site", drafts: true},
		{name: "flags after path", args: []string{"my-site", "-d"}, site: "my-site", drafts: true},
		{name: "long site flag", args: []string{"--site", "my-site"}, site: "my-site"},
		{name: "short site flag", args: []string{"-s", "my-site", "--drafts"}, site: "my-site", drafts: true},
		{name: "after double dash", args: []string{"-d", "--", "-my-site"}, site: "-my-site", drafts: true},
	}
	for command, parse := range parsers {
		for _, tc := range cases {
			t.Run(command+"/"+tc.name, func(t *testing.T) {
				opts, err := parse(tc.args)
				if err != nil {
					t.Fatalf("parse %v: %v", tc.args, err)
				}
				if opts.siteRoot != tc.site {
					t.Fatalf("expected site root %q, got %q", tc.site, opts.siteRoot)
				}
				if opts.drafts != tc.drafts {
					t.Fatalf("expected drafts=%t, got %t", tc.drafts, opts.drafts)
				}
			})
		}
	}
}

func TestSiteCommandsRejectAmbiguousSitePaths(t *testing.T) {
	parsers := map[string]func([]string) (commandOptions, error){
		"build": parseBuildFlags,
		"serve": parseServeFlags,
		"check": parseCheckFlags,
	}
	for command, parse := range parsers {
		for _, args := range [][]string{
			{"one", "two"},
			{"one", "--site", "two"},
			{"-s", "two", "one"},
		} {
			if _, err := parse(args); err == nil {
				t.Fatalf("%s %v: expected an error, got none", command, args)
			}
		}
	}
}

func TestServeParsesPortAfterPositionalSitePath(t *testing.T) {
	opts, err := parseServeFlags([]string{"my-site", "--port", "4000"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if opts.siteRoot != "my-site" || opts.port != 4000 {
		t.Fatalf("expected site=my-site port=4000, got site=%q port=%d", opts.siteRoot, opts.port)
	}
}

func TestNewAcceptsFlagsAfterContentPath(t *testing.T) {
	opts, target, err := parseNewFlags([]string{"posts/hello.md", "--site", "my-site"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if target != "posts/hello.md" || opts.siteRoot != "my-site" {
		t.Fatalf("expected target=posts/hello.md site=my-site, got target=%q site=%q", target, opts.siteRoot)
	}
}

func TestSiteCommandsUsePositionalSitePath(t *testing.T) {
	target := filepath.Join(t.TempDir(), "my-site")
	if code := run(&bytes.Buffer{}, &bytes.Buffer{}, []string{"init", target}); code != 0 {
		t.Fatalf("init failed with code %d", code)
	}

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"check", target}); code != 0 {
		t.Fatalf("check %s: expected exit code 0, got %d stderr=%s", target, code, stderr.String())
	}
	if !strings.Contains(stdout.String(), filepath.Join(target, "config.toml")) {
		t.Fatalf("expected check to load the site's config, got %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(stdout, stderr, []string{"build", target, "--output", "out"}); code != 0 {
		t.Fatalf("build %s: expected exit code 0, got %d stderr=%s", target, code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(target, "out", "index.html")); err != nil {
		t.Fatalf("expected output written inside the site root: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(stdout, stderr, []string{"new", "posts/hello.md", "-s", target}); code != 0 {
		t.Fatalf("new: expected exit code 0, got %d stderr=%s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(target, "content", "posts", "hello.md")); err != nil {
		t.Fatalf("expected new content inside the site root: %v", err)
	}
}

func TestServeLoadsPositionalSitePath(t *testing.T) {
	// A missing site fails before the server starts, so the error shows
	// which root serve tried to load without blocking the test.
	missing := filepath.Join(t.TempDir(), "missing-site")
	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"serve", missing}); code == 0 {
		t.Fatalf("expected serve of a missing site to fail")
	}
	if !strings.Contains(stderr.String(), missing) {
		t.Fatalf("expected serve to load %s, got stderr=%q", missing, stderr.String())
	}
}

func TestBuildWritesFileRoutesForPathsPermalinksAndAliases(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"config.toml": `base_url = "https://example.com"
title = "Routes"

[permalinks]
notes = "/{year}/{month}/{slug}.html"
`,
		"content/_index.md":             "+++\ntitle = \"Home\"\n+++\n",
		"content/posts/_index.md":       "+++\ntitle = \"Posts\"\n+++\n",
		"content/posts/exact.md":        "+++\ntitle = \"Exact\"\npath = \"/legacy/exact.html\"\n+++\nbody\n",
		"content/posts/encoded.md":      "+++\ntitle = \"Encoded\"\npath = \"/legacy/guide%20notes.html\"\naliases = [\"/old/guide%20notes/\"]\n+++\n[Encoded](@/posts/encoded.md)\n",
		"content/posts/folder.md":       "+++\ntitle = \"Folder\"\npath = \"elsewhere/folder\"\naliases = [\"/old/folder.html\", \"/old/folder/\"]\n+++\nbody\n",
		"content/posts/bundle/index.md": "+++\ntitle = \"Bundle\"\npath = \"/2024/01/02/bundle.html\"\n+++\n![pic](pic.txt)\n",
		"content/posts/bundle/pic.txt":  "resource",
		"content/notes/_index.md":       "+++\ntitle = \"Notes\"\n+++\n",
		"content/notes/dated.md":        "+++\ntitle = \"Dated\"\ndate = 2023-07-09\n+++\nbody\n",
		"content/posts/dotted.md":       "+++\ntitle = \"Dotted\"\nslug = \"node.js\"\naliases = [\"/old/v2.0\"]\n+++\nbody\n",
		"templates/base.html":           `{{ define "base" }}{{ end }}`,
		"templates/index.html":          `{{ define "index" }}home{{ end }}`,
		"templates/list.html":           `{{ define "list" }}list{{ end }}`,
		"templates/page.html":           `{{ define "page" }}page {{ .Page.URL }}{{ end }}`,
		"templates/post.html":           `{{ define "post" }}post {{ .Page.URL }}{{ end }}`,
	}
	for name, body := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"build", root}); code != 0 {
		t.Fatalf("build failed: %s", stderr.String())
	}

	public := filepath.Join(root, "public")
	for path, want := range map[string]string{
		"legacy/guide notes.html":     "post /legacy/guide%20notes.html",
		"old/guide notes/index.html":  "https://example.com/legacy/guide%20notes.html",
		"legacy/exact.html":           "post /legacy/exact.html",
		"elsewhere/folder/index.html": "post /elsewhere/folder/",
		"2024/01/02/bundle.html":      "post /2024/01/02/bundle.html",
		"2024/01/02/pic.txt":          "resource",
		"2023/07/dated.html":          "post /2023/07/dated.html",
		"old/folder.html":             "https://example.com/elsewhere/folder/",
		"old/folder/index.html":       "https://example.com/elsewhere/folder/",
		"posts/node.js/index.html":    "post /posts/node.js/",
		"old/v2.0/index.html":         "https://example.com/posts/node.js/",
	} {
		data, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(path)))
		if err != nil {
			t.Errorf("expected %s: %v", path, err)
			continue
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s: expected %q in %q", path, want, data)
		}
	}
	sitemap, err := os.ReadFile(filepath.Join(public, "sitemap.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sitemap), "https://example.com/legacy/exact.html<") {
		t.Errorf("expected file route in sitemap, got %s", sitemap)
	}
}

func TestMigrateWritesBuildableSite(t *testing.T) {
	// A small Zola site of its own: the migrate fixtures use SCSS, and a
	// full build of those would need the external sass command.
	src := t.TempDir()
	for name, body := range map[string]string{
		"config.toml":                      "base_url = \"https://example.org\"\ntitle = \"Zola\"\ngenerate_feeds = true\ntaxonomies = [{ name = \"tags\" }]\n",
		"content/_index.md":                "+++\ntitle = \"Home\"\n+++\n",
		"content/blog/_index.md":           "+++\ntitle = \"Blog\"\nsort_by = \"date\"\n+++\n",
		"content/blog/2024-03-05-hello.md": "+++\ntitle = \"Hello\"\n[taxonomies]\ntags = [\"intro\"]\n+++\nSee {{ note(text=\"hi\") }} and <em>raw</em>.\n",
		"static/logo.txt":                  "logo",
		"templates/index.html":             "{% block content %}{% endblock %}",
	} {
		full := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(t.TempDir(), "migrated")
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"migrate", src, dest}); code != 0 {
		t.Fatalf("migrate failed: %s", stderr.String())
	}
	for _, want := range []string{"nida migrate: complete", "from=zola", "check=passed", "Report: "} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("expected %q in %q", want, stdout.String())
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "MIGRATION.md")); err != nil {
		t.Fatalf("expected report: %v", err)
	}
	stderr.Reset()
	if code := run(&bytes.Buffer{}, stderr, []string{"build", dest}); code != 0 {
		t.Fatalf("migrated site does not build: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dest, "public", "blog", "hello", "index.html")); err != nil {
		t.Errorf("expected the migrated post at its Zola URL: %v", err)
	}
}

func TestMigrateReportsStaticOutputConflict(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "hugo")
	for name, contents := range map[string]string{
		"config.toml":             "baseURL = \"https://example.com/\"\ntitle = \"Hugo site\"\n",
		"content/guide.md":        "+++\ntitle = \"Guide\"\nurl = \"/guide/\"\n+++\nA guide.\n",
		"static/guide/index.html": "<p>A separate static guide.</p>",
	} {
		file := filepath.Join(source, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(root, "nida")
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"migrate", "--from", "hugo", source, dest}); code != 0 {
		t.Fatalf("migration failed to write the converted site: %s", stderr)
	}
	if !strings.Contains(stdout.String(), "check=failed") || !strings.Contains(stderr.String(), "would overwrite") {
		t.Fatalf("expected a static output conflict, stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestMigrateDoesNotAssignURLsThatClashWithDeferredSass(t *testing.T) {
	source := t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"_config.yml":      "title: Site\nurl: https://example.com\n",
		"guide.md":         "---\ntitle: Guide\npermalink: /assets/site.css/guide/\n---\nGuide body.\n",
		"assets/site.scss": "---\n---\nbody { color: red; }\n",
	} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"keep", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "converted")
			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			if code := run(stdout, stderr, []string{"migrate", "--from", "jekyll", "--urls", mode, source, dest}); code != 0 || !strings.Contains(stdout.String(), "check=incomplete") {
				t.Fatalf("expected migration with Sass deferred, stdout=%q stderr=%q", stdout, stderr)
			}
			report, err := os.ReadFile(filepath.Join(dest, "MIGRATION.md"))
			if err != nil || !bytes.Contains(report, []byte("The old URL `/assets/site.css/guide/` conflicts with the site's output")) {
				t.Fatalf("expected a stylesheet route conflict, report=%s, err=%v", report, err)
			}
			page, err := os.ReadFile(filepath.Join(dest, "content", "guide.md"))
			if err != nil || bytes.Contains(page, []byte("/assets/site.css/guide/")) {
				t.Fatalf("expected the guide to keep its default route, page=%s, err=%v", page, err)
			}
		})
	}
}

func TestMigrationCheckNeedsSass(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	configPath := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, append(raw, []byte("\n[pipeline.scss]\nenabled = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	css := filepath.Join(dir, "static", "css")
	if err := os.Mkdir(css, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(css, "main.scss"), []byte("body { color: red; }"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := checkMigratedSite(dir, false); !errors.Is(err, migrate.ErrCheckIncomplete) || !strings.Contains(err.Error(), "--compile-sass") {
		t.Fatalf("expected the default check to defer Sass, got %v", err)
	}
	if err := checkMigratedSite(dir, true); !errors.Is(err, migrate.ErrCheckIncomplete) {
		t.Fatalf("expected a deferred check without Sass, got %v", err)
	}
}

func TestMigrateDryRunPrintsReport(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "migrated")
	stdout := &bytes.Buffer{}
	src := filepath.Join("..", "migrate", "testdata", "zola", "site")
	if code := run(stdout, &bytes.Buffer{}, []string{"migrate", "-n", src, dest}); code != 0 {
		t.Fatal("dry run failed")
	}
	if !strings.Contains(stdout.String(), "# Migration report") || !strings.Contains(stdout.String(), "dry run") {
		t.Errorf("expected the report on stdout, got %q", stdout.String())
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("dry run must not create the destination")
	}
}

func TestMigrateRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{
		{"migrate"},
		{"migrate", "only-one"},
		{"migrate", "a", "b", "c"},
		{"migrate", "--urls", "sideways", filepath.Join("..", "migrate", "testdata", "zola", "site"), filepath.Join(t.TempDir(), "y")},
		{"migrate", "--from", "wordpress", ".", filepath.Join(t.TempDir(), "x")},
	} {
		stderr := &bytes.Buffer{}
		if code := run(&bytes.Buffer{}, stderr, args); code == 0 {
			t.Errorf("%v: expected failure", args)
		}
	}
}

func TestBuildRefusesBundleResourceClash(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"config.toml":               "base_url = \"https://example.com\"\ntitle = \"T\"\n",
		"content/_index.md":         "+++\ntitle = \"Home\"\n+++\n",
		"content/posts/_index.md":   "+++\ntitle = \"Posts\"\n+++\n",
		"content/posts/a/index.md":  "+++\ntitle = \"A\"\npath = \"/posts/a.html\"\n+++\n",
		"content/posts/a/cover.png": "a",
		"content/posts/b/index.md":  "+++\ntitle = \"B\"\npath = \"/posts/b.html\"\n+++\n",
		"content/posts/b/cover.png": "b",
		"templates/base.html":       `{{ define "base" }}{{ end }}`,
		"templates/index.html":      `{{ define "index" }}home{{ end }}`,
		"templates/list.html":       `{{ define "list" }}list{{ end }}`,
		"templates/page.html":       `{{ define "page" }}page{{ end }}`,
		"templates/post.html":       `{{ define "post" }}post{{ end }}`,
	}
	for name, body := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"build", root}); code == 0 || !strings.Contains(stderr.String(), "would overwrite") {
		t.Fatalf("expected a resource clash error, got code=%d stderr=%s", code, stderr.String())
	}
}

func TestBuildRootContentDoesNotDiscoverPreviousOutput(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	configPath := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`content_dir = "content"`), []byte(`content_dir = "."`), 1)
	raw = bytes.Replace(raw, []byte("[diagnostics]\nenabled = true"), []byte("[diagnostics]\nenabled = false"), 1)
	if err := os.WriteFile(configPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "static", "reference.md"), []byte("+++\ntitle = \"Reference\"\n+++\nA static file.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := commandOptions{siteRoot: dir}
	first, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.pages) != len(first.pages) {
		t.Fatalf("the second build discovered its output: rendered %d pages, first build rendered %d", len(second.pages), len(first.pages))
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "reference.md")); err != nil {
		t.Fatalf("expected the Markdown file to be copied as static output: %v", err)
	}
	opts.outputDir = "build/preview"
	alternate, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(alternate.pages) != len(first.pages) {
		t.Fatalf("alternate build rendered %d pages, first build rendered %d", len(alternate.pages), len(first.pages))
	}
	opts.outputDir = "public"
	repeat, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(repeat.pages) != len(first.pages) {
		t.Fatalf("building back to public rendered %d pages, first build rendered %d", len(repeat.pages), len(first.pages))
	}
}

func TestOutputCollisionKeepsPreviousBuild(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	if code := run(stdout, stderr, []string{"build", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	home := filepath.Join(dir, "public", "index.html")
	before, err := os.ReadFile(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The root page owns index.html, so a feed cannot use it as a directory.
	raw = bytes.Replace(raw, []byte(`filename = "feed.xml"`), []byte(`filename = "index.html/feed.xml"`), 1)
	if err := os.WriteFile(cfg, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"check", "build"} {
		stderr.Reset()
		if code := run(stdout, stderr, []string{command, dir}); code == 0 || !strings.Contains(stderr.String(), "as a file") {
			t.Fatalf("%s must reject the collision, got %d: %s", command, code, stderr)
		}
	}
	after, err := os.ReadFile(home)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("previous output changed: %v", err)
	}
}

func TestRebuildUpdatesSectionAndLinksAfterRouteChange(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("content/posts/linker.md", "+++\ntitle = \"Linker\"\n+++\n[Target](@/posts/target.md)")
	write("content/posts/target.md", "+++\ntitle = \"Target\"\n+++\n")
	opts := commandOptions{siteRoot: dir, markdownCache: &markdown.PageCache{}}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	write("content/posts/_index.md", "+++\ntitle = \"Renamed section\"\n+++\n")
	write("content/posts/target.md", "+++\ntitle = \"Target\"\nslug = \"retargeted\"\n+++\n")
	if _, err := rebuildSite(opts, previous); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"public/posts/index.html":        "Renamed section",
		"public/posts/linker/index.html": "/posts/retargeted/",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Contains(got, []byte(want)) {
			t.Fatalf("%s is missing %q: %v", name, want, err)
		}
	}
}

func TestRebuildRefreshesTemplateQueries(t *testing.T) {
	dir := t.TempDir()
	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	write := func(name, source string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("templates/post.html", `{{ define "post" }}
		{{ range .Index.Related .Page 3 }}related:{{ .Title }}{{ end }}
		{{ with .Index.Series .Page }}{{ range .Pages }}series:{{ .Title }}{{ end }}{{ end }}
		{{ with .Index.GetPage "posts/query-target.md" }}lookup:{{ .Title }}{{ end }}
	{{ end }}`)
	const query = "content/posts/query.md"
	const target = "content/posts/query-target.md"
	write(query, "+++\ntitle = \"Query\"\ntags = [\"query-topic\"]\nseries = \"query series\"\n+++\n")
	write(target, "+++\ntitle = \"Before\"\ntags = [\"query-topic\"]\nseries = \"query series\"\n+++\n")

	opts := commandOptions{siteRoot: dir, markdownCache: &markdown.PageCache{}}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "public", "posts", "query", "index.html")
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := read()
	for _, want := range []string{"related:Before", "series:Before", "lookup:Before"} {
		if !strings.Contains(before, want) {
			t.Fatalf("initial page is missing %q: %s", want, before)
		}
	}
	write(target, "+++\ntitle = \"After\"\ntags = [\"other-topic\"]\n+++\n")
	if _, err := rebuildSite(opts, previous); err != nil {
		t.Fatal(err)
	}
	after := read()
	if strings.Contains(after, "related:") || strings.Contains(after, "series:Before") || !strings.Contains(after, "lookup:After") {
		t.Fatalf("rebuilt page contains stale lookup results: %s", after)
	}
}

func TestRebuildPublishesFreshAssetTree(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	cfg := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, append(raw, []byte("\n[pipeline]\nfingerprint = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := commandOptions{siteRoot: dir}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	public := filepath.Join(dir, "public")
	hashed, err := filepath.Glob(filepath.Join(public, "site.*.css"))
	if err != nil || len(hashed) != 1 {
		t.Fatalf("expected one fingerprinted stylesheet: %v, %v", hashed, err)
	}
	if err := os.Remove(filepath.Join(dir, "static", "site.css")); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildSite(opts, previous); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{hashed[0], filepath.Join(public, "manifest.json"), filepath.Join(public, "site.css")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("obsolete output %q survives: %v", file, err)
		}
	}
}

func TestFingerprintRewritesRenderedAndStaticHTMLOnRebuild(t *testing.T) {
	dir := t.TempDir()
	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	configPath := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	write("config.toml", string(raw)+"\n[pipeline]\nfingerprint = true\n")
	const staticHTML = `<link href="../site.css?rev=1#theme">`
	write("static/extra/help.HTM", staticHTML)
	write("static/extra/example.txt", staticHTML)

	opts := commandOptions{siteRoot: dir, baseURL: "https://example.com/blog/", markdownCache: &markdown.PageCache{}}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := func() string {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(dir, "public", "site.*.css"))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one fingerprinted stylesheet: %v, %v", files, err)
		}
		return filepath.Base(files[0])
	}
	assertOutput := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, "public", name))
		if err != nil || !bytes.Contains(got, []byte(want)) {
			t.Fatalf("%s is missing %q: %v", name, want, err)
		}
	}

	first := fingerprint()
	assertOutput("index.html", `href="/blog/`+first+`"`)
	assertOutput("extra/help.HTM", `href="../`+first+`?rev=1#theme"`)
	assertOutput("extra/example.txt", staticHTML)

	write("static/site.css", "body { color: red }")
	if _, err := rebuildSite(opts, previous); err != nil {
		t.Fatal(err)
	}
	second := fingerprint()
	if second == first {
		t.Fatal("expected updated stylesheet fingerprint")
	}
	assertOutput("index.html", `href="/blog/`+second+`"`)
	assertOutput("extra/help.HTM", `href="../`+second+`?rev=1#theme"`)
	assertOutput("extra/example.txt", staticHTML)
}

func TestBuildPreservesBundleHTMLWithLocalAssets(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	configPath := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, append(raw, []byte("\n[pipeline]\nfingerprint = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join("posts", "content-model")
	body := `<link rel="stylesheet" href="site.css">`
	for name, content := range map[string]string{"detail.html": body, "site.css": "body { color: red }"} {
		if err := os.WriteFile(filepath.Join(dir, "content", bundle, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := run(stdout, stderr, []string{"build", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, "public", bundle, "detail.html"))
	if err != nil || string(got) != body {
		t.Fatalf("bundle HTML was changed: %q, %v", got, err)
	}
}

func TestBuildSkipsMarkdownForUnpublishedPages(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for name, frontMatter := range map[string]string{
		"draft":     "draft = true",
		"scheduled": `date = "9999-01-01"`,
	} {
		source := "+++\ntitle = \"Unpublished\"\n" + frontMatter + "\n+++\n{{< unknown />}}\n"
		if err := os.WriteFile(filepath.Join(dir, "content", "posts", name+".md"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := run(stdout, stderr, []string{"build", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for _, flag := range []string{"--drafts", "--future"} {
		stderr.Reset()
		if code := run(stdout, stderr, []string{"build", dir, flag}); code == 0 || !strings.Contains(stderr.String(), "unknown shortcode") {
			t.Fatalf("%s should render the selected content: exit %d, %s", flag, code, stderr)
		}
	}
}

func TestTemplateImagesArePublishedWithoutChangingSources(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	write := func(name string, data []byte) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeImage := func(red uint8) {
		t.Helper()
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		img.Set(0, 0, color.RGBA{R: red, A: 255})
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		write("static/fixture.png", out.Bytes())
	}
	writeImage(64)
	write("templates/index.html", []byte(`{{ define "index" }}<img src="{{ resizeImage "fixture.png" 2 2 "png" }}">{{ end }}`))
	write("templates/shortcodes/portrait.html", []byte(`<img src="{{ resizeImage "fixture.png" 3 3 "png" }}">`))
	write("content/posts/portrait.md", []byte("+++\ntitle = \"Portrait\"\n+++\n{{< portrait />}}\n"))

	if code := run(stdout, stderr, []string{"check", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for _, name := range []string{"static/processed_images", "public"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("check created %s: %v", name, err)
		}
	}
	opts := commandOptions{siteRoot: dir, markdownCache: &markdown.PageCache{}}
	previous, err := buildSite(opts)
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := filepath.Glob(filepath.Join(dir, "public", "processed_images", "*.png"))
	if err != nil || len(outputs) != 2 {
		t.Fatalf("expected page and shortcode derivatives, got %v (%v)", outputs, err)
	}
	writeImage(192)
	if _, err := rebuildSite(opts, previous); err != nil {
		t.Fatal(err)
	}
	for _, old := range outputs {
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Errorf("stale derivative still exists: %s (%v)", old, err)
		}
	}
	fresh, err := filepath.Glob(filepath.Join(dir, "public", "processed_images", "*.png"))
	if err != nil || len(fresh) != 2 {
		t.Fatalf("expected both derivatives after the source changed, got %v (%v)", fresh, err)
	}
}

func TestCheckRequiresImagesAtTheirPublishedURL(t *testing.T) {
	dir := t.TempDir()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for name, body := range map[string]string{
		"content/pages/chart.md": `+++
title = "Chart"
+++
![Chart](plot.png)
`,
		"content/pages/plot.png": "colocated resource",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := run(stdout, stderr, []string{"check", dir}); code == 0 || !strings.Contains(stderr.String(), "missing image asset") {
		t.Fatalf("expected the colocated image to be missing from the output, code=%d stderr=%s", code, stderr)
	}
	static := filepath.Join(dir, "static", "chart")
	if err := os.MkdirAll(static, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "plot.png"), []byte("published resource"), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run(stdout, stderr, []string{"check", dir}); code != 0 {
		t.Fatalf("check rejected the published image: %s", stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "public")); !os.IsNotExist(err) {
		t.Fatalf("check modified the output: %v", err)
	}
}

func TestMigrateKeepsTranslatedTemplatesOnPublicationConflict(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "hugo")
	fixture := os.DirFS(filepath.Join("..", "migrate", "testdata", "hugo-templates", "site"))
	if err := os.CopyFS(source, fixture); err != nil {
		t.Fatal(err)
	}
	static := filepath.Join(source, "static")
	if err := os.MkdirAll(static, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte("static home"), 0o644); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(root, "nida")
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"migrate", "--from", "hugo", source, dest}); code != 0 ||
		!strings.Contains(stdout.String(), "check=failed") || !strings.Contains(stderr.String(), "would overwrite") {
		t.Fatalf("expected a publication conflict, stdout=%q stderr=%q", stdout, stderr)
	}
	report, err := os.ReadFile(filepath.Join(dest, "MIGRATION.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "Templates: translated from Hugo") {
		t.Fatalf("expected translated templates to survive the conflict:\n%s", report)
	}
}

func TestMigrateKeepsTranslatedTemplatesOnContentDiagnostic(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "hugo")
	fixture := os.DirFS(filepath.Join("..", "migrate", "testdata", "hugo-templates", "site"))
	if err := os.CopyFS(source, fixture); err != nil {
		t.Fatal(err)
	}
	post := filepath.Join(source, "content", "about.md")
	body, err := os.ReadFile(post)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(post, append(body, []byte("\n[Missing](@/missing-example.md)\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "nida")
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"migrate", "--from", "hugo", source, dest}); code != 0 ||
		!strings.Contains(stdout.String(), "check=failed") || !strings.Contains(stderr.String(), "broken internal link") {
		t.Fatalf("expected a content diagnostic, stdout=%q stderr=%q", stdout, stderr)
	}
	report, err := os.ReadFile(filepath.Join(dest, "MIGRATION.md"))
	if err != nil || !strings.Contains(string(report), "Templates: translated from Hugo") {
		t.Fatalf("expected translated templates, report=%s, err=%v", report, err)
	}
}

func TestSiteCommandsRequireOptInForSass(t *testing.T) {
	dir := t.TempDir()
	if code := run(&bytes.Buffer{}, &bytes.Buffer{}, []string{"init", dir}); code != 0 {
		t.Fatalf("init returned %d", code)
	}
	file := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(raw, []byte("\n[pipeline.scss]\nenabled = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	css := filepath.Join(dir, "static", "css")
	if err := os.MkdirAll(css, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(css, "main.scss"), []byte("body { color: red; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	for _, command := range []string{"build", "check", "serve"} {
		stderr := &bytes.Buffer{}
		if code := run(&bytes.Buffer{}, stderr, []string{command, dir}); code == 0 || !strings.Contains(stderr.String(), "--compile-sass") {
			t.Errorf("%s without opt-in returned %d, %s", command, code, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "public")); !os.IsNotExist(err) {
		t.Fatalf("failed build published output: %v", err)
	}
	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"check", "--compile-sass", dir}); code == 0 || !strings.Contains(stderr.String(), "requires the 'sass' CLI") {
		t.Errorf("check with opt-in returned %d, %s", code, stderr)
	}
}

func TestBuildUsesEscapedPageURLInTemplatesAndSearch(t *testing.T) {
	dir := t.TempDir()
	stderr := &bytes.Buffer{}
	if code := run(&bytes.Buffer{}, stderr, []string{"init", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for name, body := range map[string]string{
		"content/posts/literal/index.md":  "+++\ntitle = \"Literal percent\"\npath = \"/labels%2520/\"\n+++\n[Literal](@/posts/literal/index.md)\n",
		"content/posts/literal/asset.txt": "bundle resource",
		"templates/index.html":            "{{ define \"index\" }}{{ range .Index.AllPages }}<a href=\"{{ .URL }}\">{{ .Title }}</a>{{ end }}{{ end }}",
	} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code := run(&bytes.Buffer{}, stderr, []string{"build", dir}); code != 0 {
		t.Fatal(stderr.String())
	}
	for name, want := range map[string]string{
		"index.html":           "href=\"/labels%2520/\"",
		"labels%20/index.html": "href=\"/labels%2520/\"",
		"labels%20/asset.txt":  "bundle resource",
		"search_index.en.js":   "\"/labels%2520/\"",
	} {
		raw, err := os.ReadFile(filepath.Join(dir, "public", filepath.FromSlash(name)))
		if err != nil || !bytes.Contains(raw, []byte(want)) {
			t.Errorf("%s needs %q: %v", name, want, err)
		}
	}
}

func TestBuildReusesImageVariantsAcrossRuns(t *testing.T) {
	root := t.TempDir()
	cacheBase := t.TempDir()
	switch runtime.GOOS {
	case "darwin":
		t.Setenv("HOME", cacheBase)
	case "windows":
		t.Setenv("LocalAppData", cacheBase)
	default:
		t.Setenv("XDG_CACHE_HOME", cacheBase)
	}
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	if code := run(stdout, stderr, []string{"init", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	configPath := filepath.Join(root, "config.toml")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, []byte("\n[pipeline.images]\nenabled = true\nwidths = [2]\n")...)
	if err := os.WriteFile(configPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "static", "preview.png"), pngData.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	template := filepath.Join(root, "templates", "index.html")
	if err := os.WriteFile(template, []byte(`{{ define "index" }}<img src="/preview.2w.png">{{ end }}`), 0o644); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(root, "public")
	assertClean := func() {
		t.Helper()
		for _, path := range []string{
			filepath.Join(root, safepath.PublicationLockPath),
			safepath.PublicationStatePath(target),
			safepath.PublicationTargetLock(target),
			safepath.PublicationPreviewLock(target),
		} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("unexpected publication state at %s: %v", path, err)
			}
		}
	}
	if code := run(stdout, stderr, []string{"check", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	assertClean()
	if entries, err := os.ReadDir(cacheBase); err != nil || len(entries) != 0 {
		t.Fatalf("check wrote into the user cache: %v, %v", entries, err)
	}

	if code := run(stdout, stderr, []string{"build", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	assertClean()
	cache, err := pipeline.OpenImageVariantCache(root, "public")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	original, err := cache.Stat("image-variants")
	if err != nil {
		t.Fatal(err)
	}
	published := filepath.Join(root, "public", "preview.2w.png")
	want, err := os.ReadFile(published)
	if err != nil {
		t.Fatal(err)
	}

	if code := run(stdout, stderr, []string{"build", root}); code != 0 {
		t.Fatal(stderr.String())
	}
	assertClean()
	restored, err := cache.Stat("image-variants")
	if err != nil || !os.SameFile(original, restored) {
		t.Fatalf("unchanged build rewrote its image cache: %v", err)
	}
	got, err := os.ReadFile(published)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("cached build changed the image bytes: %v", err)
	}
}
