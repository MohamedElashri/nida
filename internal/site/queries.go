package site

import (
	"strings"
	"sync"

	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/taxonomies"
)

// A build shares these lazy indexes across template executions. A rebuild
// creates fresh indexes from its own published pages and sections.
type indexQueries struct {
	pagePaths func() map[string]int
	related   func() *relatedIndex
	series    func() map[string]seriesGroup
	nav       sync.Map // section path to func() *navigation
}

func newIndexQueries(pages []content.Page, taxonomies []taxonomies.Collection) *indexQueries {
	return &indexQueries{
		pagePaths: sync.OnceValue(func() map[string]int { return indexPagePaths(pages) }),
		related:   sync.OnceValue(func() *relatedIndex { return indexRelatedPages(pages, taxonomies) }),
		series:    sync.OnceValue(func() map[string]seriesGroup { return indexSeries(pages) }),
	}
}

func indexPagePaths(pages []content.Page) map[string]int {
	paths := make(map[string]int, 2*len(pages))
	for i := range pages {
		rel := pages[i].RelativePath
		for _, name := range [...]string{rel, strings.TrimSuffix(rel, ".md"), strings.TrimSuffix(rel, "/index.md")} {
			if _, found := paths[name]; !found {
				paths[name] = i
			}
		}
	}
	return paths
}
