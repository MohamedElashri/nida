package cli

import (
	"context"
	"net/url"
	"strings"

	"github.com/MohamedElashri/nida/internal/htmlrefs"
	"github.com/MohamedElashri/nida/internal/route"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// referencedImages finds image output paths before asset fingerprinting rewrites
// the rendered URLs. A non-nil empty set intentionally selects no variants.
func referencedImages(ctx context.Context, result buildResult) (map[string]bool, error) {
	origin, err := url.Parse(result.cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool)
	add := func(pageRoute, html string, checkBase bool) error {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		document, err := url.Parse(route.CanonicalURL(result.cfg.BaseURL, pageRoute))
		if err != nil {
			return err
		}
		base := document
		if checkBase {
			base = htmlrefs.DocumentBase(html, document)
		}
		for value := range htmlrefs.ImageURLs(html) {
			ref, err := url.Parse(strings.TrimSpace(value))
			if err != nil || ref.Path == "" {
				continue
			}
			if path, ok := htmlrefs.OutputPath(origin, base.ResolveReference(ref)); ok {
				paths[path] = true
			}
		}
		return nil
	}
	for _, page := range result.pages {
		if err := add(page.URL, page.Content, true); err != nil {
			return nil, err
		}
	}
	// Feeds can embed page bodies even if the corresponding layout omits
	// them. Retain their variants relative to the article URL as well.
	if result.cfg.Feed.Enabled || result.cfg.RSS.Enabled {
		for _, page := range result.state.Index.AllPages {
			if err := add(page.OutputRoute(), page.BodyHTML, false); err != nil {
				return nil, err
			}
		}
	}
	return paths, nil
}

type skippedVariantFilter struct {
	site  *url.URL
	paths map[string]bool
}

func (f skippedVariantFilter) rewrite(pageRoute, source string, useDocumentBase bool) string {
	if len(f.paths) == 0 {
		return source
	}
	page, err := url.Parse(route.CanonicalURL(f.site.String(), pageRoute))
	if err != nil {
		return source
	}
	if useDocumentBase {
		page = htmlrefs.DocumentBase(source, page)
	}
	keep := func(value string) bool {
		ref, err := url.Parse(value)
		if err != nil || ref.Path == "" {
			return true
		}
		path, local := htmlrefs.OutputPath(f.site, page.ResolveReference(ref))
		return !local || !f.paths[path]
	}
	return htmlrefs.RewriteStartTags(source, func(tag atom.Atom) bool {
		return tag == atom.Img || tag == atom.Source
	}, func(tag *html.Token) bool {
		changed := false
		for i := range tag.Attr {
			if tag.Attr[i].Key == "srcset" {
				if filtered, ok := htmlrefs.FilterSrcset(tag.Attr[i].Val, keep); ok {
					tag.Attr[i].Val = filtered
					changed = true
				}
			}
		}
		return changed
	})
}

func rewriteFeedBodies(result buildResult, rewrite func(route, source string) string) {
	if !result.cfg.Feed.Enabled && !result.cfg.RSS.Enabled {
		return
	}
	bodies := map[string]string{}
	for i := range result.state.Index.AllPages {
		page := &result.state.Index.AllPages[i]
		if filtered := rewrite(page.OutputRoute(), page.BodyHTML); filtered != page.BodyHTML {
			page.BodyHTML = filtered
			bodies[page.RelativePath] = filtered
		}
	}
	for _, collection := range result.state.Index.Taxonomies {
		if !collection.Feed {
			continue
		}
		for _, term := range collection.Terms {
			for i := range term.Items {
				page := &term.Items[i]
				if filtered, ok := bodies[page.RelativePath]; ok {
					page.BodyHTML = filtered
				}
			}
		}
	}
}
