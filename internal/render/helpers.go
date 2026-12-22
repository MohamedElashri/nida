package render

import (
	"html"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/site"
	"github.com/MohamedElashri/nida/internal/templates"
)

func redirectHTML(target string) string {
	jsTarget := strconv.Quote(target)
	escapedTarget := html.EscapeString(target)
	return `<!doctype html>
<meta charset="utf-8">
<title>Redirect</title>
<script>
  const target = ` + jsTarget + `;
  const hash = window.location.hash || "";
  window.location.replace(target + hash);
</script>
<noscript>
  <meta http-equiv="refresh" content="0; url=` + escapedTarget + `">
</noscript>
<p><a href="` + escapedTarget + `">Click here</a> to be redirected.</p>
`
}

func buildPaginator(baseURL, paginatePath string, current, total int, pages []content.Page) *Paginator {
	if total <= 1 {
		return nil
	}
	pageLinks := make([]PageLink, 0, total)
	for i := 1; i <= total; i++ {
		pageLinks = append(pageLinks, PageLink{
			Number:  i,
			URL:     listingPageURL(baseURL, paginatePath, i),
			Current: i == current,
		})
	}
	paginator := &Paginator{
		CurrentIndex: current,
		NumberPagers: total,
		PageLinks:    pageLinks,
		Pages:        pages,
	}
	if current > 1 {
		paginator.Previous = listingPageURL(baseURL, paginatePath, current-1)
	}
	if current < total {
		paginator.Next = listingPageURL(baseURL, paginatePath, current+1)
	}
	return paginator
}

func listingPageURL(baseURL, paginatePath string, pageNum int) string {
	if pageNum <= 1 {
		return baseURL
	}
	return numberedPageURL(baseURL, paginatePath, pageNum)
}

func numberedPageURL(baseURL, paginatePath string, pageNum int) string {
	if paginatePath == "" {
		paginatePath = "page"
	}
	return strings.TrimSuffix(baseURL, "/") + "/" + paginatePath + "/" + strconv.Itoa(pageNum) + "/"
}

func pageCount(count, perPage int) int {
	if count == 0 || perPage <= 0 {
		return 1
	}
	return 1 + (count-1)/perPage
}

func sectionPagination(cfg config.SiteConfig, index site.SiteIndex, section content.Section) (base string, perPage int, items []content.Page) {
	perPage = section.PaginateBy
	if perPage <= 0 {
		perPage = cfg.Sections.PaginateBy
	}
	if perPage <= 0 {
		perPage = cfg.Paginate
	}
	if section.SectionPath == "" {
		return "/", perPage, latestItems(index.AllPages, cfg.Home.Sections, cfg.Home.Limit)
	}
	return "/" + section.SectionPath + "/", perPage, section.Pages
}

// VisitListingRoutes visits the routes for sections and configured taxonomy
// lists and terms. Taxonomy routes assume their templates are available.
func VisitListingRoutes(cfg config.SiteConfig, index site.SiteIndex, visit func(url, owner string)) {
	visitListing := func(base, path, owner string, count, perPage int) {
		for i, total := 1, pageCount(count, perPage); i <= total; i++ {
			visit(listingPageURL(base, path, i), owner)
		}
		if perPage > 0 {
			visit(numberedPageURL(base, path, 1), owner)
		}
	}
	for _, sectionPath := range slices.Sorted(maps.Keys(index.SectionLookup)) {
		section := index.SectionLookup[sectionPath]
		base, perPage, items := sectionPagination(cfg, index, section)
		visitListing(base, section.PaginatePath, "the section `"+base+"`", len(items), perPage)
	}
	for _, collection := range index.Taxonomies {
		if !collection.Render {
			continue
		}
		visit(collection.URL, "the `"+collection.Name+"` taxonomy page")
		for _, term := range collection.Terms {
			visitListing(term.URL, collection.PaginatePath, "the `"+collection.Name+"` term page", len(term.Items), collection.PaginateBy)
		}
	}
}

func latestItems(items []content.Page, sections []string, limit int) []content.Page {
	filtered := slices.Clone(content.FilterByRootSections(items, sections))
	slices.SortStableFunc(filtered, content.CompareByDateDesc)
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[:limit]
	}
	return filtered
}

// joinRobots combines a required robots directive with the site-wide
// robots_meta value, skipping whichever is empty.
func joinRobots(required, configured string) string {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return required
	}
	return required + ", " + configured
}

func pickExistingTemplate(set templates.Set, names ...string) string {
	for _, name := range names {
		if name != "" && set.Has(name) {
			return name
		}
	}
	return ""
}

func normalizeTemplateName(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimSuffix(value, filepath.Ext(value))
	value = filepath.Base(value)
	return strings.TrimSpace(value)
}

func defaultLanguage(value string) string {
	if strings.TrimSpace(value) == "" {
		return "en"
	}
	return value
}

func joinEditURL(prefix, relativePath string) string {
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix + strings.TrimPrefix(relativePath, "/")
}
