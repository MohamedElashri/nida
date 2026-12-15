package site

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/MohamedElashri/nida/internal/content"
	"github.com/MohamedElashri/nida/internal/frontmatter"
	"github.com/MohamedElashri/nida/internal/taxonomies"
)

type relatedTerm struct {
	taxonomy string
	name     string
}

type relatedIndex struct {
	order    []int
	postings map[relatedTerm]termPostings
	scores   sync.Pool
}

type termPostings struct {
	ranks    []int
	repeated bool
}

func indexRelatedPages(pages []content.Page, collections []taxonomies.Collection) *relatedIndex {
	order := make([]int, len(pages))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return pages[b].Date.Compare(pages[a].Date)
	})

	postings := make(map[relatedTerm]termPostings)
	for rank, i := range order {
		for _, collection := range collections {
			for _, term := range frontmatter.StringList(pages[i].Extra[collection.Name]) {
				key := relatedTerm{collection.Name, strings.ToLower(term)}
				posting := postings[key]
				if n := len(posting.ranks); n > 0 && posting.ranks[n-1] == rank {
					posting.repeated = true
				}
				posting.ranks = append(posting.ranks, rank)
				postings[key] = posting
			}
		}
	}
	return &relatedIndex{
		order:    order,
		postings: postings,
		scores:   sync.Pool{New: func() any { return make([]int, len(order)) }},
	}
}

type relatedCandidate struct{ rank, score int }

func compareRelated(a, b relatedCandidate) int {
	if diff := cmp.Compare(b.score, a.score); diff != 0 {
		return diff
	}
	return cmp.Compare(a.rank, b.rank)
}

// Related returns up to limit pages ranked by shared taxonomy terms, then
// by date.
func (index SiteIndex) Related(page content.Page, limit int) []content.Page {
	own := make(map[relatedTerm]bool)
	for _, collection := range index.Taxonomies {
		for _, term := range frontmatter.StringList(page.Extra[collection.Name]) {
			own[relatedTerm{collection.Name, strings.ToLower(term)}] = true
		}
	}
	if len(own) == 0 {
		return nil
	}

	var related *relatedIndex
	if index.queries != nil {
		related = index.queries.related()
	} else {
		related = indexRelatedPages(index.AllPages, index.Taxonomies)
	}
	lists := make([][]int, 0, len(own))
	hits := 0
	hasCommonTerm := false
	for term := range own {
		posting := related.postings[term]
		// A term present once on every page adds the same score to all
		// candidates. Count its matches without scanning the whole list.
		if len(posting.ranks) == len(related.order) && !posting.repeated {
			hasCommonTerm = true
			continue
		}
		if len(posting.ranks) > 0 {
			lists = append(lists, posting.ranks)
			hits += len(posting.ranks)
		}
	}
	// A rank-indexed score buffer pays off when the posting lists are
	// large enough to approach the cost of scanning all page ranks.
	if limit > 0 && limit < len(related.order) && hits >= len(related.order)/4 {
		return related.topMatches(index.AllPages, lists, page.RelativePath, limit, hasCommonTerm)
	}

	scores := make(map[int]int)
	for _, ranks := range lists {
		for _, rank := range ranks {
			scores[rank]++
		}
	}
	candidates := make([]relatedCandidate, 0, len(scores))
	for rank, score := range scores {
		if index.AllPages[related.order[rank]].RelativePath != page.RelativePath {
			candidates = append(candidates, relatedCandidate{rank, score})
		}
	}
	slices.SortFunc(candidates, compareRelated)

	count := len(candidates)
	if hasCommonTerm {
		count = len(related.order)
	}
	if limit > 0 {
		count = min(count, limit)
	}
	out := make([]content.Page, 0, count)
	for _, candidate := range candidates[:min(len(candidates), count)] {
		out = append(out, index.AllPages[related.order[candidate.rank]])
	}
	if hasCommonTerm {
		for rank, i := range related.order {
			if len(out) == count {
				break
			}
			if scores[rank] == 0 && index.AllPages[i].RelativePath != page.RelativePath {
				out = append(out, index.AllPages[i])
			}
		}
	}
	return out
}

// For broad matches and a bounded result, score by rank and retain only the
// best candidates. Trimming in batches keeps temporary storage proportional
// to the requested result size, even for a tag shared by thousands of pages.
func (index *relatedIndex) topMatches(pages []content.Page, lists [][]int, exclude string, limit int, hasCommonTerm bool) []content.Page {
	scores := index.scores.Get().([]int)
	defer func() {
		clear(scores)
		index.scores.Put(scores)
	}()
	for _, ranks := range lists {
		for _, rank := range ranks {
			scores[rank]++
		}
	}

	cutoff := 0
	if hasCommonTerm {
		cutoff = -1
	}
	batchSize := 2 * limit
	candidates := make([]relatedCandidate, 0, batchSize)
	for rank, score := range scores {
		// Earlier ranks win ties, so a later candidate must beat the cutoff.
		if score <= cutoff || pages[index.order[rank]].RelativePath == exclude {
			continue
		}
		candidates = append(candidates, relatedCandidate{rank, score})
		if len(candidates) == batchSize {
			slices.SortFunc(candidates, compareRelated)
			candidates = candidates[:limit]
			cutoff = candidates[limit-1].score
		}
	}

	slices.SortFunc(candidates, compareRelated)
	candidates = candidates[:min(limit, len(candidates))]
	out := make([]content.Page, len(candidates))
	for i, candidate := range candidates {
		out[i] = pages[index.order[candidate.rank]]
	}
	return out
}
