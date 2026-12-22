package markdown

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
)

func TestRenderGolden(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Markdown.UnsafeHTML = true

	got, err := Render(`# Heading

Here is a [link](https://example.com).

<div>raw html</div>
`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	assertGolden(t, "basic.golden.html", got)
}

func TestRenderHighlightedCodeGolden(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render("```go\npackage main\n```\n", cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	assertGolden(t, "highlight.golden.html", got)
}

func TestRenderPreservesRawImageHTML(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Markdown.UnsafeHTML = true

	got, err := Render(`<div><img src="/images/example.png" alt="Example"></div>`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, `<img src="/images/example.png" alt="Example">`) {
		t.Fatalf("expected raw img HTML to be preserved, got %q", got)
	}
}

func TestRenderRawHTMLShortcode(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Markdown.UnsafeHTML = true

	got, err := Render(`Before

{{< rawhtml >}}
<video controls></video>
{{< /rawhtml >}}
`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, `<video controls></video>`) || strings.Contains(got, "rawhtml") {
		t.Fatalf("expected rawhtml shortcode markers to be stripped, got %q", got)
	}
}

func TestRenderOmitsRawHTMLByDefault(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render(`<script>alert(1)</script>`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if strings.Contains(got, `<script>`) || strings.Contains(got, `alert(1)`) {
		t.Fatalf("expected raw HTML to be omitted by default, got %q", got)
	}
}

func TestRenderDetailsShortcode(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render(`{% details(summary="Original post") %}

**Hello** from inside.

{% end %}
`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	for _, want := range []string{
		`<details class="collapsible-details">`,
		`<span class="collapsible-details-label">Original post</span>`,
		`<strong>Hello</strong> from inside.`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in rendered details shortcode, got %q", want, got)
		}
	}
}

func TestRenderUnknownLanguageFallsBackGracefully(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render("```unknownlang\nhello\n```\n", cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, `class="language-unknownlang"`) {
		t.Fatalf("expected plain fallback output, got %q", got)
	}
}

func TestRenderExternalLinkAttributes(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cfg.Markdown.ExternalLinksTargetBlank = true
	cfg.Markdown.ExternalLinksNoFollow = true
	cfg.Markdown.ExternalLinksNoReferrer = true

	got, err := Render(`[external](https://example.com) and [local](/about/)`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if !strings.Contains(got, `<a href="https://example.com" target="_blank" rel="nofollow noreferrer noopener">external</a>`) {
		t.Fatalf("expected external link attributes, got %q", got)
	}
	if !strings.Contains(got, `<a href="/about/">local</a>`) {
		t.Fatalf("expected local link without external attributes, got %q", got)
	}
}

func TestRenderRejectsDangerousLinkSchemes(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render(`[bad](javascript:alert(1)) ![bad](javascript:alert(1))`, cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if strings.Contains(got, `javascript:`) {
		t.Fatalf("expected dangerous URL scheme to be removed, got %q", got)
	}
	if !strings.Contains(got, `<a href="#">bad</a>`) {
		t.Fatalf("expected dangerous link to resolve to #, got %q", got)
	}
	if !strings.Contains(got, `<img src=""`) {
		t.Fatalf("expected dangerous image URL to be blanked, got %q", got)
	}
}

func TestRenderFootnotes(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render("Footnote ref[^1].\n\n[^1]: Footnote text.\n", cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	for _, want := range []string{
		`class="footnote-ref"`,
		`class="footnotes"`,
		`Footnote text.`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in rendered footnotes, got %q", want, got)
		}
	}
}

func TestRenderPagesStoresBodyHTML(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	pages := []content.Page{{
		RelativePath: "posts/example.md",
		BodyMarkdown: "# Hello\n",
	}}

	rendered, err := RenderPages(pages, cfg, Env{})
	if err != nil {
		t.Fatalf("RenderPages returned error: %v", err)
	}

	if len(rendered) != 1 || !strings.Contains(rendered[0].BodyHTML, "<h1") {
		t.Fatalf("expected rendered HTML body, got %+v", rendered)
	}
}

func TestRenderInternalLinkResolution(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	lookup := PathLookup{
		"posts/hello.md": "/posts/hello/",
		"posts/hello":    "/posts/hello/",
		"about.md":       "/about/",
		"about":          "/about/",
	}

	got, err := Render(`Check out [Hello](@/posts/hello.md) and [About](@/about).`, cfg, lookup)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, `<a href="/posts/hello/">Hello</a>`) {
		t.Fatalf("expected resolved internal link, got %q", got)
	}
	if !strings.Contains(got, `<a href="/about/">About</a>`) {
		t.Fatalf("expected resolved internal link without .md, got %q", got)
	}
}

func TestRenderInternalLinkUnresolved(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	lookup := PathLookup{}

	got, err := Render(`[Missing](@/nonexistent.md)`, cfg, lookup)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, `<a href="@/nonexistent.md">Missing</a>`) {
		t.Fatalf("expected unresolved link to pass through, got %q", got)
	}
}

func TestRenderInternalImageResolution(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	lookup := PathLookup{
		"images/logo.png": "/assets/logo.png",
	}

	got, err := Render(`![Logo](@/images/logo.png)`, cfg, lookup)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, `<img src="/assets/logo.png"`) {
		t.Fatalf("expected resolved internal image, got %q", got)
	}
}

func TestResolveInternalPath(t *testing.T) {
	lookup := PathLookup{
		"posts/hello.md":    "/posts/hello/",
		"posts/hello":       "/posts/hello/",
		"Travel Notes.md":   "/travel-notes/",
		"Travel%20Notes.md": "/literal-percent/",
		"FAQ?#.md":          "/faq/",
	}

	tests := []struct {
		path string
		want string
	}{
		{"@/posts/hello.md", "/posts/hello/"},
		{"@/posts/hello.md#intro", "/posts/hello/#intro"},
		{"@/posts/hello", "/posts/hello/"},
		{"/about/", "/about/"},
		{"https://example.com", "https://example.com"},
		{"@/missing.md", "@/missing.md"},
		{"@/Travel%20Notes.md?source=docs#intro", "/travel-notes/?source=docs#intro"},
		{"@/Travel Notes.md", "/travel-notes/"},
		{"@/Travel%2520Notes.md", "/literal-percent/"},
		{"@/FAQ%3F%23.md#intro", "/faq/#intro"},
	}

	for _, tt := range tests {
		got := resolveInternalPath(tt.path, lookup)
		if got != tt.want {
			t.Errorf("resolveInternalPath(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

func assertGolden(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join("testdata", name)
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden file %q: %v", path, err)
	}

	if got != string(want) {
		t.Fatalf("golden mismatch for %s\nwant:\n%s\ngot:\n%s", name, string(want), got)
	}
}

func TestRenderSoftLineBreaksByDefault(t *testing.T) {
	cfg := config.DefaultSiteConfig()

	got, err := Render("line one\nline two\n", cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if strings.Contains(got, "<br>") {
		t.Fatalf("expected soft line break, got %q", got)
	}

	cfg.Markdown.HardWraps = true
	got, err = Render("line one\nline two\n", cfg, nil)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if !strings.Contains(got, "<br>") {
		t.Fatalf("expected hard wrap with markdown.hard_wraps, got %q", got)
	}
}
