package site

import (
	"slices"
	"strings"
	"sync"

	"github.com/MohamedElashri/nida/internal/content"
)

// NavEntry is one item in a section's navigation: a page, or a child
// section with its own entries.
type NavEntry struct {
	Title   string
	URL     string
	Weight  int
	Page    *content.Page
	Section *content.Section
	// Children holds a section's entries; it is empty for pages.
	Children []NavEntry
}

// IsSection reports whether the entry is a section.
func (e NavEntry) IsSection() bool { return e.Section != nil }

type navigation struct {
	entries   []NavEntry
	neighbors func() map[string]Neighbors
}

// Nav returns a section's pages and child sections ordered by weight, then
// title, recursively. Use "" for the root section.
func (index SiteIndex) Nav(sectionPath string) []NavEntry {
	if nav := index.navigation(strings.Trim(sectionPath, "/")); nav != nil {
		return nav.entries
	}
	return nil
}

func (index SiteIndex) navigation(path string) *navigation {
	section, ok := index.SectionLookup[path]
	if !ok {
		return nil
	}
	if index.queries == nil {
		return index.buildNavigation(section)
	}
	if load, found := index.queries.nav.Load(path); found {
		return load.(func() *navigation)()
	}
	load := sync.OnceValue(func() *navigation { return index.buildNavigation(section) })
	actual, _ := index.queries.nav.LoadOrStore(path, load)
	return actual.(func() *navigation)()
}

func (index SiteIndex) buildNavigation(section content.Section) *navigation {
	entries := index.navEntries(section)
	return &navigation{
		entries:   entries,
		neighbors: sync.OnceValue(func() map[string]Neighbors { return indexNeighbors(entries) }),
	}
}

func (index SiteIndex) navEntries(section content.Section) []NavEntry {
	count := len(section.Pages) + len(section.Sections)
	if count == 0 {
		return nil
	}
	entries := make([]NavEntry, 0, count)
	for i := range section.Pages {
		page := &section.Pages[i]
		entries = append(entries, NavEntry{Title: page.Title, URL: page.URL, Weight: page.Weight, Page: page})
	}
	for _, child := range section.Sections {
		// Use the lookup entry: it has the child's URL and sorted pages.
		full, ok := index.SectionLookup[child.SectionPath]
		var children []NavEntry
		if ok {
			children = index.navigation(child.SectionPath).entries
		} else {
			full = child
			children = index.navEntries(full)
		}
		entries = append(entries, NavEntry{
			Title:    full.Title,
			URL:      full.URL,
			Weight:   full.Weight,
			Section:  &full,
			Children: children,
		})
	}
	slices.SortStableFunc(entries, func(a, b NavEntry) int {
		if a.Weight != b.Weight {
			return a.Weight - b.Weight
		}
		return strings.Compare(a.Title, b.Title)
	})
	return entries
}

// Neighbors returns the entries around currentURL in the flattened Nav tree,
// with each section before its children.
func (index SiteIndex) Neighbors(sectionPath, currentURL string) Neighbors {
	if nav := index.navigation(strings.Trim(sectionPath, "/")); nav != nil {
		return nav.neighbors()[currentURL]
	}
	return Neighbors{}
}

func indexNeighbors(entries []NavEntry) map[string]Neighbors {
	neighbors := make(map[string]Neighbors)
	var previous, current *NavEntry
	visit := func(next *NavEntry) {
		if current != nil {
			if _, found := neighbors[current.URL]; !found {
				neighbors[current.URL] = Neighbors{Prev: previous, Next: next}
			}
		}
		previous, current = current, next
	}
	var walk func([]NavEntry)
	walk = func(entries []NavEntry) {
		for i := range entries {
			entry := &entries[i]
			visit(entry)
			walk(entry.Children)
		}
	}
	walk(entries)
	visit(nil)
	return neighbors
}

// Neighbors holds the previous and next entries for a page.
type Neighbors struct {
	Prev *NavEntry
	Next *NavEntry
}
