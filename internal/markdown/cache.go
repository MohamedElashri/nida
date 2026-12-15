package markdown

import (
	"crypto/sha256"
	"maps"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/parallel"
)

const pageCacheBudget = 32 << 20

// PageCache reuses Markdown results between builds in one preview session.
type PageCache struct {
	context pageCacheContext
	pages   map[string]cachedPage
}

type pageCacheContext struct {
	settings     config.MarkdownConfig
	syntaxTheme  string
	basePath     string
	lookup       PathLookup
	translations map[string]string
}

type cachedPage struct {
	source    [sha256.Size]byte
	bundleDir string
	bundle    bool
	body      string
	summary   string
	toc       []content.Heading
	words     int
	minutes   int
	images    map[string]imageDependency
}

type imageDependency struct {
	info ImageInfo
	ok   bool
}

type trackedImages struct {
	resolver Images
	seen     map[string]imageDependency
}

func (t trackedImages) Image(src string, page *content.Page) (ImageInfo, bool) {
	info, ok := t.resolver.Image(src, page)
	t.seen[src] = imageDependency{info, ok}
	return info, ok
}

// RenderPages reuses pure Markdown results. Shortcodes execute on every build
// because they may read site inputs or register additional output files.
func (c *PageCache) RenderPages(pages []content.Page, cfg config.SiteConfig, env Env, translations map[string]string) ([]content.Page, error) {
	if c == nil {
		return RenderPages(pages, cfg, env)
	}
	current := pageCacheContext{cfg.Markdown, cfg.SyntaxTheme, config.BasePath(cfg.BaseURL), env.Lookup, translations}
	previous := c.context
	if current.settings != previous.settings || current.syntaxTheme != previous.syntaxTheme ||
		current.basePath != previous.basePath || !maps.Equal(current.lookup, previous.lookup) ||
		!maps.Equal(current.translations, previous.translations) {
		c.pages = nil
	}
	type result struct {
		page  content.Page
		entry *cachedPage
	}
	renderer := newDocumentRenderer(cfg, env)
	results, err := parallel.Map(pages, func(page content.Page) (result, error) {
		if hasShortcodeSyntax(page.BodyMarkdown) {
			rendered, err := renderer.renderItem(page, env)
			return result{page: rendered}, err
		}
		digest := sha256.Sum256([]byte(page.BodyMarkdown))
		if entry, ok := c.pages[page.RelativePath]; ok && entry.matches(page, digest, env.Images) {
			page.BodyHTML, page.Summary, page.TOC = entry.body, entry.summary, entry.toc
			page.WordCount, page.ReadingTime = entry.words, entry.minutes
			return result{page, &entry}, nil
		}
		pageEnv := env
		var used map[string]imageDependency
		if env.Images != nil {
			used = make(map[string]imageDependency)
			pageEnv.Images = trackedImages{env.Images, used}
		}
		rendered, err := renderer.renderItem(page, pageEnv)
		entry := &cachedPage{
			source: digest, bundleDir: page.BundleDir, bundle: page.IsBundle,
			body: rendered.BodyHTML, summary: rendered.Summary, toc: rendered.TOC,
			words: rendered.WordCount, minutes: rendered.ReadingTime, images: used,
		}
		return result{rendered, entry}, err
	})
	if err != nil {
		return nil, err
	}
	rendered := make([]content.Page, len(results))
	c.context = current
	c.pages = make(map[string]cachedPage)
	remaining := pageCacheBudget
	for i, result := range results {
		rendered[i] = result.page
		if result.entry == nil {
			continue
		}
		// Budget the retained strings, headings, and per-page index entries.
		size := len(result.page.RelativePath) + result.entry.size()
		if size <= remaining {
			c.pages[result.page.RelativePath] = *result.entry
			remaining -= size
		}
	}
	return rendered, nil
}

func (entry cachedPage) matches(page content.Page, digest [sha256.Size]byte, resolver Images) bool {
	if entry.source != digest || entry.bundleDir != page.BundleDir || entry.bundle != page.IsBundle {
		return false
	}
	for src, previous := range entry.images {
		if resolver == nil {
			return false
		}
		info, ok := resolver.Image(src, &page)
		if previous != (imageDependency{info, ok}) {
			return false
		}
	}
	return true
}

func (entry cachedPage) size() int {
	size := 256 + len(entry.body) + len(entry.summary) + len(entry.bundleDir) + headingSize(entry.toc)
	for src, dep := range entry.images {
		size += 128 + len(src) + len(dep.info.Srcset) + len(dep.info.Sizes)
	}
	return size
}

func headingSize(headings []content.Heading) int {
	size := 64 * cap(headings)
	for _, heading := range headings {
		size += len(heading.Title) + len(heading.ID) + headingSize(heading.Children)
	}
	return size
}

func hasShortcodeSyntax(source string) bool {
	return strings.Contains(source, "{{<") || strings.Contains(source, "{%")
}
