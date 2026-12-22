package diagnostics

import (
	"net/url"
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/markdown"
)

func TestCheckReportsBrokenInternalLink(t *testing.T) {
	page := diagnosticPage("posts/hello.md", `[Missing](@/posts/missing.md)`)

	_, err := Check(testConfig(), []content.Page{page}, nil, markdown.PathLookup{})
	if err == nil {
		t.Fatal("expected diagnostics error")
	}
	if !strings.Contains(err.Error(), `broken internal link "@/posts/missing.md"`) {
		t.Fatalf("expected broken internal link diagnostic, got %v", err)
	}
}

func TestCheckIncludesDraftMarkedSection(t *testing.T) {
	section := content.Section{
		RelativePath: "posts/_index.md",
		BodyMarkdown: `[Missing](@/posts/missing.md)`,
		Draft:        true,
	}
	_, err := Check(testConfig(), nil, []content.Section{section}, markdown.PathLookup{})
	if err == nil || !strings.Contains(err.Error(), `posts/_index.md: broken internal link "@/posts/missing.md"`) {
		t.Fatalf("expected broken internal link on the published section, got %v", err)
	}
}

func TestCheckIgnoresInternalLinkInsideCodeBlock(t *testing.T) {
	page := diagnosticPage("posts/hello.md", "```md\n[Missing](@/posts/missing.md)\n```\n")

	_, err := Check(testConfig(), []content.Page{page}, nil, markdown.PathLookup{})
	if err != nil {
		t.Fatalf("expected no diagnostics error, got %v", err)
	}
}

func TestCheckValidatesInternalLinkFragments(t *testing.T) {
	page := diagnosticPage("posts/hello.md", `
[About](@/pages/about.md?q=1#t%C3%A9am)
[Named](@/pages/about.md#old)
[Top](@/pages/about.md#Top)
[Text](@/pages/about.md#:~:text=About)
[Missing](@/pages/about.md#hidden)
`)
	lookup := markdown.PathLookup{"pages/about.md": "/pages/about/"}
	links, err := Check(testConfig(), []content.Page{page}, nil, lookup)
	if err != nil {
		t.Fatalf("expected no diagnostics error, got %v", err)
	}
	rendered := map[string]string{"/pages/about/": `<h2 id="t&#233;am">About</h2><a name="old"></a><template><p id="hidden">Hidden</p></template>`}
	err = CheckFragments(links, rendered)
	report, ok := err.(Error)
	if !ok || len(report.Issues) != 1 || !strings.Contains(report.Issues[0].Message, `fragment "hidden" not found`) {
		t.Fatalf("expected only the inactive anchor to fail, got %v", err)
	}
}

func TestCheckReportsBrokenReferenceStyleImage(t *testing.T) {
	page := diagnosticPage("posts/hello.md", "![Missing][photo]\n\n[photo]: <@/posts/missing.md>\n")
	_, err := Check(testConfig(), []content.Page{page}, nil, markdown.PathLookup{})
	if err == nil || !strings.Contains(err.Error(), `broken internal link "@/posts/missing.md"`) {
		t.Fatalf("expected broken internal image diagnostic, got %v", err)
	}
}

func testConfig() config.SiteConfig {
	cfg := config.DefaultSiteConfig()
	cfg.ContentDir = "content"
	cfg.StaticDir = "static"
	return cfg
}

func diagnosticPage(rel, body string) content.Page {
	return content.Page{RelativePath: rel, BodyMarkdown: body}
}

func TestCheckImagesResolvesPublishedPaths(t *testing.T) {
	site, err := url.Parse("https://example.com/blog/")
	if err != nil {
		t.Fatal(err)
	}
	document := site.ResolveReference(&url.URL{Path: "posts/first/"})
	source := `<base href="../../shared/"><img src="local%20photo.png"><img src="/blog/theme/logo.svg"><img src="missing.png?v=2"><img src="https://cdn.example.net/image.png">`
	files := map[string]bool{"shared/local photo.png": true, "theme/logo.svg": true}
	issues := CheckImages(site, document, source, func(path string) bool { return files[path] }, false)
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "shared/missing.png") {
		t.Fatalf("unexpected image issues: %+v", issues)
	}
}

func TestCheckImagesChecksResponsiveAssetsAndErrorPageURLs(t *testing.T) {
	site := &url.URL{Scheme: "https", Host: "example.com"}
	page := site.ResolveReference(&url.URL{Path: "/404.html"})
	source := "<picture><source srcset=\"/missing.png 2x\"><img src=\"okay.png\" srcset=\"/okay.png 1x, data:image/png;base64,abc 2x\"></picture>"
	issues := CheckImages(site, page, source, func(path string) bool { return path == "okay.png" }, true)
	if len(issues) != 2 || !strings.Contains(issues[0].Message, "missing.png") ||
		!strings.Contains(issues[1].Message, "root-relative") {
		t.Fatalf("unexpected diagnostics: %+v", issues)
	}
}
