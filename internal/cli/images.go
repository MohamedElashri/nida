package cli

import (
	"context"
	"net/url"
	"strings"

	"github.com/MohamedElashri/nida/internal/htmlrefs"
	"github.com/MohamedElashri/nida/internal/route"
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
