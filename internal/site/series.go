package site

import (
	"slices"
	"strings"
	"unicode"

	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/frontmatter"
)

// Series describes a page's place in a series of posts that share the same
// series front matter value.
type Series struct {
	Name     string
	Pages    []content.Page
	Position int // 1-based position of the current page
	Prev     *content.Page
	Next     *content.Page
}

type seriesGroup struct {
	pages     []content.Page
	positions map[string]int
}

func indexSeries(pages []content.Page) map[string]seriesGroup {
	grouped := make(map[string][]content.Page)
	for i := range pages {
		if name := seriesName(pages[i]); name != "" {
			key := seriesKey(name)
			grouped[key] = append(grouped[key], pages[i])
		}
	}

	index := make(map[string]seriesGroup, len(grouped))
	for key, pages := range grouped {
		slices.SortStableFunc(pages, func(a, b content.Page) int {
			if a.Weight != b.Weight {
				return a.Weight - b.Weight
			}
			if c := a.Date.Compare(b.Date); c != 0 {
				return c
			}
			return strings.Compare(a.RelativePath, b.RelativePath)
		})
		positions := make(map[string]int, len(pages))
		for i := range pages {
			positions[pages[i].RelativePath] = i
		}
		index[key] = seriesGroup{pages: pages, positions: positions}
	}
	return index
}

// Series returns the series the page belongs to, ordered by weight and then
// date (oldest first), or nil if the page has no series value.
func (index SiteIndex) Series(page content.Page) *Series {
	name := seriesName(page)
	if name == "" {
		return nil
	}
	var groups map[string]seriesGroup
	if index.queries != nil {
		groups = index.queries.series()
	} else {
		groups = indexSeries(index.AllPages)
	}
	group := groups[seriesKey(name)]
	series := &Series{Name: name, Pages: group.pages}
	if i, ok := group.positions[page.RelativePath]; ok {
		series.Position = i + 1
		if i > 0 {
			series.Prev = &group.pages[i-1]
		}
		if i+1 < len(group.pages) {
			series.Next = &group.pages[i+1]
		}
	}
	return series
}

// seriesName reads series as a string or the first term of a list.
func seriesName(page content.Page) string {
	values := frontmatter.StringList(page.Extra["series"])
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// Use the smallest rune in each simple-fold cycle to match strings.EqualFold.
func seriesKey(name string) string {
	return strings.Map(func(r rune) rune {
		next := unicode.SimpleFold(r)
		for next > r {
			next = unicode.SimpleFold(next)
		}
		return next
	}, name)
}
