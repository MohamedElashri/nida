package markdown

import (
	"strings"
	"testing"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
)

type cacheImage struct{ width int }

func (i cacheImage) Image(string, *content.Page) (ImageInfo, bool) {
	return ImageInfo{Width: i.width, Height: 20}, true
}

func TestPageCacheReusesAndRevalidatesMarkdown(t *testing.T) {
	cfg := config.DefaultSiteConfig()
	cache := &PageCache{}
	env := Env{Lookup: PathLookup{"target.md": "/first/"}, Images: cacheImage{width: 80}}
	pages := []content.Page{{
		RelativePath: "test.md",
		BodyMarkdown: "## Heading\n\n[Target](@/target.md)\n\n![Photo](/photo.png)",
	}}
	render := func(want ...string) content.Page {
		t.Helper()
		got, err := cache.RenderPages(pages, cfg, env, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range want {
			if !strings.Contains(got[0].BodyHTML, value) {
				t.Fatalf("cached page lacks %q in %s", value, got[0].BodyHTML)
			}
		}
		return got[0]
	}
	first := render("/first/", `width="80"`)
	pages[0].Title = "Changed front matter"
	same := render("/first/", `width="80"`)
	if &first.TOC[0] != &same.TOC[0] || same.Title != pages[0].Title {
		t.Fatal("expected reusable Markdown with current front matter")
	}
	env.Lookup = PathLookup{"target.md": "/other/"}
	render("/other/")
	env.Images = cacheImage{width: 40}
	render(`width="40"`)
	cfg.Markdown.HeadingAnchors = true
	render(`href="#heading"`)
	if _, err := cache.RenderPages(nil, cfg, env, nil); err != nil || len(cache.pages) != 0 {
		t.Fatalf("cache retains deleted pages: %v", err)
	}
}

func TestPageCacheSkipsShortcodeSyntax(t *testing.T) {
	cache := &PageCache{}
	page := content.Page{RelativePath: "test.md", BodyMarkdown: "Inline example: `{{< sample />}}`"}
	got, err := cache.RenderPages([]content.Page{page}, config.DefaultSiteConfig(), Env{}, nil)
	if err != nil || len(cache.pages) != 0 || len(got) != 1 || got[0].BodyHTML == "" {
		t.Fatalf("shortcode page was not rendered uncached: %v", err)
	}
}
