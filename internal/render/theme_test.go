package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/themes"
)

func TestLoadInlineCSSReturnsFallbackReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir templates dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "static", "site.css"), 0o755); err != nil {
		t.Fatalf("mkdir site.css directory: %v", err)
	}

	cfg := config.DefaultSiteConfig()
	cfg.TemplateDir = "templates"
	cfg.StaticDir = "static"

	_, err := loadInlineCSS(dir, cfg, nil)
	if err == nil {
		t.Fatal("expected fallback read error")
	}
	if strings.Contains(err.Error(), "style.css.html") {
		t.Fatalf("expected fallback read error, got stale template error %q", err)
	}
}

func TestInlineCSSUsesChildThemeAndExpandsRelativeIncludes(t *testing.T) {
	root := t.TempDir()
	writeInlineCSS(t, root, "themes/parent/style.css.html", "parent")
	writeInlineCSS(t, root, "themes/child/style.css.html", `a{% include "parts/nested.css" %}{% include "absent.css" ignore missing %}z`)
	writeInlineCSS(t, root, "themes/child/parts/nested.css", `b{% include "rules.css" %}`)
	writeInlineCSS(t, root, "themes/child/parts/rules.css", "c")
	chain := []themes.Theme{{Dir: filepath.Join(root, "themes", "parent")}, {Dir: filepath.Join(root, "themes", "child")}}
	cfg := config.DefaultSiteConfig()
	if got, err := loadInlineCSS(root, cfg, chain); err != nil || got != "abcz" {
		t.Fatalf("inline CSS = %q, %v; want abcz", got, err)
	}
	writeInlineCSS(t, root, "templates/style.css.html", "site")
	if got, err := loadInlineCSS(root, cfg, chain); err != nil || got != "site" {
		t.Fatalf("inline CSS = %q, %v; want site", got, err)
	}
}

func TestInlineCSSRejectsCircularAndExcessiveIncludes(t *testing.T) {
	root := t.TempDir()
	file := "templates/style.css.html"
	cfg := config.DefaultSiteConfig()
	writeInlineCSS(t, root, file, `{% include "style.css.html" %}`)
	if _, err := loadInlineCSS(root, cfg, nil); err == nil || !strings.Contains(err.Error(), "circular inline css include") {
		t.Fatalf("circular include error = %v", err)
	}
	writeInlineCSS(t, root, file, strings.Repeat(`{% include "rules.css" %}`, maxCSSIncludes+1))
	writeInlineCSS(t, root, "templates/rules.css", "html { color: red }")
	if _, err := loadInlineCSS(root, cfg, nil); err == nil || !strings.Contains(err.Error(), "limit of 1024 includes") {
		t.Fatalf("include limit error = %v", err)
	}
}

func TestInlineCSSRejectsSymlinkedIncludeDirectory(t *testing.T) {
	root := t.TempDir()
	writeInlineCSS(t, root, "templates/style.css.html", `{% include "partials/shared/rules.css" %}`)
	writeInlineCSS(t, root, "templates/parts/rules.css", "html { color: red }")
	if err := os.Mkdir(filepath.Join(root, "templates", "partials"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "templates", "parts"), filepath.Join(root, "templates", "partials", "shared")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := loadInlineCSS(root, config.DefaultSiteConfig(), nil); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked include error = %v", err)
	}
}

func writeInlineCSS(t *testing.T, root, rel, css string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(css), 0o644); err != nil {
		t.Fatal(err)
	}
}
